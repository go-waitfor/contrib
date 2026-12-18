package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const releases = "repos/" + repository + "/releases"

type githubRelease struct {
	ID                int64
	Tag               string `json:"tag_name"`
	Target            string `json:"target_commitish"`
	Name, Body        string
	URL               string `json:"html_url"`
	Draft, Prerelease bool
}

type githubAsset struct {
	ID, Size            int64
	Name, State, Digest string
}

func gh(input []byte, args ...string) ([]byte, error) {
	cmd := exec.Command("gh", args...)
	cmd.Env = append(os.Environ(), "GH_HOST=github.com", "GH_PROMPT_DISABLED=1")
	cmd.Stdin = bytes.NewReader(input)
	cmd.Stderr = os.Stderr
	data, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("gh %s: %w", strings.Join(args, " "), err)
	}
	return data, nil
}

// Decode both joined and consecutive page arrays from gh api --paginate.
func list[T any](path string) ([]T, error) {
	data, err := gh(nil, "api", path, "--paginate")
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	var all []T
	for {
		var page []T
		err := dec.Decode(&page)
		if err == io.EOF && all != nil {
			return all, nil
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if page == nil {
			return nil, fmt.Errorf("%s: expected an array", path)
		}
		if all == nil {
			all = page
		} else {
			all = append(all, page...)
		}
	}
}

func (r githubRelease) path() string { return fmt.Sprintf("%s/%d", releases, r.ID) }

func getRelease(id int64) (githubRelease, error) {
	var r githubRelease
	data, err := gh(nil, "api", fmt.Sprintf("%s/%d", releases, id))
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return r, err
	}
	if r.ID != id {
		return r, fmt.Errorf("expected reviewed ID %d, got %d", id, r.ID)
	}
	return r, nil
}

func (b batch) find(id int64) (githubRelease, error) {
	records, err := list[githubRelease](releases)
	if err != nil {
		return githubRelease{}, err
	}
	var match githubRelease
	for _, r := range records {
		if r.Tag != b.tag {
			continue
		}
		if match.ID != 0 {
			return match, fmt.Errorf("multiple releases for %s (IDs %d and %d), inspect GitHub", b.tag, match.ID, r.ID)
		}
		if r.ID <= 0 {
			return match, errors.New("invalid GitHub release ID")
		}
		match = r
	}
	if id != 0 && match.ID != id {
		return match, fmt.Errorf("expected reviewed ID %d for %s, found %d, inspect GitHub", id, b.tag, match.ID)
	}
	if match.ID == 0 {
		return match, nil
	}
	r, err := getRelease(match.ID)
	if err != nil {
		return r, err
	}
	if r.Tag != b.tag || r.Draft != match.Draft {
		return r, fmt.Errorf("release %d identity or draft state changed, inspect GitHub", match.ID)
	}
	if r.Name != b.title || r.Target != b.sha || r.Prerelease || !strings.HasPrefix(r.URL, "https://github.com/"+repository+"/releases/") {
		return r, fmt.Errorf("review release %d metadata: title %q, target %q, prerelease %t, URL %q, expected %s at %s", r.ID, r.Name, r.Target, r.Prerelease, r.URL, b.title, b.sha)
	}
	if r.Body != b.body {
		return r, fmt.Errorf("release %d notes differ from the reviewed commit", r.ID)
	}
	return r, nil
}

// Accept only inventory names derived from the reviewed revision, including
// before using a remote asset name on disk. Only Prepare allows omissions.
func (b batch) inventory(r githubRelease) (map[string]githubAsset, error) {
	remote, err := list[githubAsset](r.path() + "/assets")
	if err != nil {
		return nil, err
	}
	allowed := map[string]bool{"checksums.txt": true}
	for _, name := range b.archives() {
		allowed[name] = true
	}
	assets := map[string]githubAsset{}
	ids := map[int64]bool{}
	for _, a := range remote {
		if !allowed[a.Name] || assets[a.Name].ID != 0 || a.ID <= 0 || ids[a.ID] {
			return nil, fmt.Errorf("unexpected or duplicate asset %q (ID %d)", a.Name, a.ID)
		}
		if a.State != "uploaded" || a.Size <= 0 {
			return nil, fmt.Errorf("%s: state %q, size %d, expected uploaded asset", a.Name, a.State, a.Size)
		}
		assets[a.Name], ids[a.ID] = a, true
	}
	return assets, nil
}

func (a githubAsset) download() ([]byte, error) {
	data, err := gh(nil, "api", fmt.Sprintf("%s/assets/%d", releases, a.ID), "-H", "Accept: application/octet-stream")
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", a.Name, err)
	}
	if int64(len(data)) != a.Size || (a.Digest != "" && a.Digest != "sha256:"+describe(a.Name, data).digest) {
		return nil, fmt.Errorf("%s: download size or digest differs from GitHub metadata", a.Name)
	}
	return data, nil
}

func (b *batch) recoverAssets(id int64) error {
	r, err := b.find(id)
	if err != nil {
		return err
	}
	assets, err := b.inventory(r)
	if err != nil {
		return err
	}
	if err := os.Mkdir(b.out, 0700); err != nil {
		return err
	}
	for _, name := range append([]string{"checksums.txt"}, b.archives()...) {
		a, ok := assets[name]
		if !ok {
			return fmt.Errorf("release %d missing %s", id, name)
		}
		data, err := a.download()
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(b.out, name), data, 0600); err != nil {
			return err
		}
	}
	// Recompute the canonical checksum file from every compressed archive.
	// The batch tag must independently bind this exact file before publication.
	return b.inspectAssets()
}

// Inspect the entire remote set before allowing even one upload.
func (b batch) missing(r githubRelease) ([]asset, error) {
	remote, err := b.inventory(r)
	if err != nil {
		return nil, err
	}
	var missing []asset
	for _, want := range b.assets {
		got, ok := remote[want.name]
		if !ok {
			missing = append(missing, want)
			continue
		}
		if got.Size != want.size {
			return nil, fmt.Errorf("%s: size %d, expected %d bytes", got.Name, got.Size, want.size)
		}
		digest := got.Digest
		if digest == "" {
			data, err := got.download()
			if err != nil {
				return nil, err
			}
			digest = "sha256:" + describe(got.Name, data).digest
		}
		if digest != "sha256:"+want.digest {
			return nil, fmt.Errorf("%s digest %q, expected sha256:%s", got.Name, digest, want.digest)
		}
	}
	return missing, nil
}

func (b batch) upload(r githubRelease, a asset) error {
	data, err := os.ReadFile(filepath.Join(b.out, a.name))
	if err != nil {
		return err
	}
	if describe(a.name, data) != a {
		return fmt.Errorf("%s changed since verification", a.name)
	}
	endpoint := "https://uploads.github.com/" + r.path() + "/assets?name=" + url.QueryEscape(a.name)
	_, err = gh(data, "api", endpoint, "-X", "POST", "--input", "-", "-H", "Content-Type: application/octet-stream", "-H", fmt.Sprintf("Content-Length: %d", len(data)))
	return err
}

func (b batch) complete(id int64) (githubRelease, error) {
	r, err := b.find(id)
	if err != nil {
		return r, err
	}
	missing, err := b.missing(r)
	if err != nil {
		return r, fmt.Errorf("review release %d: %w", id, err)
	}
	if len(missing) > 0 {
		return r, fmt.Errorf("release %d missing %s, resume only a matching draft with Prepare release", id, missing[0].name)
	}
	return r, nil
}

func (b batch) prepareDraft() error {
	r, err := b.find(0)
	if err != nil {
		return err
	}
	if r.ID == 0 {
		_, createErr := gh([]byte(b.body), "release", "create", b.tag,
			"--repo", "github.com/"+repository, "--draft", "--verify-tag",
			"--target", b.sha, "--title", b.title, "--notes-file", "-")
		r, err = b.find(0)
		if err != nil {
			return errors.Join(createErr, err)
		}
		if r.ID == 0 {
			return errors.Join(createErr, errors.New("draft creation unconfirmed, inspect GitHub before retrying"))
		}
		if createErr != nil {
			return fmt.Errorf("found release %d after uncertain create, recheck with Prepare release: %w", r.ID, createErr)
		}
	}
	missing, err := b.missing(r)
	if err != nil {
		return fmt.Errorf("review release %d: %w", r.ID, err)
	}
	if len(missing) > 0 && !r.Draft {
		return fmt.Errorf("published release %d missing %s, stop for maintainer review", r.ID, missing[0].name)
	}
	if r.Draft {
		for _, a := range missing {
			if err := b.upload(r, a); err != nil {
				_, checkErr := b.complete(r.ID)
				return errors.Join(fmt.Errorf("uncertain upload of %s, inspect release %d before resuming Prepare release: %w", a.name, r.ID, err), checkErr)
			}
		}
		r, err = b.complete(r.ID)
		if err != nil {
			return err
		}
	}
	b.summary(r)
	return nil
}

func (b batch) publish(id int64) error {
	if err := b.verifyInputs(); err != nil {
		return err
	}
	// Re-read the reviewed ID and inventory after downloading the batch.
	r, err := b.complete(id)
	if err != nil {
		return err
	}
	if r.Draft {
		_, publishErr := gh(nil, "api", r.path(), "-X", "PATCH", "-F", "draft=false")
		r, err = b.complete(id)
		if err != nil {
			return errors.Join(publishErr, err)
		}
		if r.Draft {
			return errors.Join(publishErr, fmt.Errorf("release %d still draft, review before retrying Publish release and images", id))
		}
	}
	b.summary(r)
	return nil
}

func (b batch) summary(r githubRelease) {
	state := "published"
	if r.Draft {
		state = "draft"
	}
	fmt.Printf("\n### [%s](%s) · %s ID %d\n\nCommit %s · %d verified assets\n", b.title, r.URL, state, r.ID, b.sha, len(b.assets))
}
