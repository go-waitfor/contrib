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
	data, err := gh(nil, "api", match.path())
	if err != nil {
		return match, err
	}
	var r githubRelease
	if err := json.Unmarshal(data, &r); err != nil {
		return r, err
	}
	if r.ID != match.ID || r.Tag != b.tag || r.Draft != match.Draft {
		return r, fmt.Errorf("release %d identity or draft state changed, inspect GitHub", match.ID)
	}
	if r.Name != b.title || r.Target != b.sha || r.Prerelease || !strings.HasPrefix(r.URL, "https://github.com/"+repository+"/releases/") {
		return r, fmt.Errorf("review release %d metadata: title %q, target %q, prerelease %t, URL %q, expected %s at %s", r.ID, r.Name, r.Target, r.Prerelease, r.URL, b.title, b.sha)
	}
	if r.Body != b.body {
		return r, fmt.Errorf("release %d notes differ, check NOTES against the reviewed draft", r.ID)
	}
	return r, nil
}

// Inspect the entire remote set before allowing even one upload.
func (b batch) missing(r githubRelease) ([]asset, error) {
	remote, err := list[githubAsset](r.path() + "/assets")
	if err != nil {
		return nil, err
	}
	pending := map[string]asset{}
	for _, a := range b.assets {
		pending[a.name] = a
	}
	for _, got := range remote {
		want, ok := pending[got.Name]
		if !ok || got.ID <= 0 {
			return nil, fmt.Errorf("unexpected or duplicate asset %q (ID %d)", got.Name, got.ID)
		}
		if got.State != "uploaded" || got.Size != want.size {
			return nil, fmt.Errorf("%s: state %q, size %d, expected uploaded and %d bytes", got.Name, got.State, got.Size, want.size)
		}
		digest := got.Digest
		if digest == "" {
			data, err := gh(nil, "api", fmt.Sprintf("%s/assets/%d", releases, got.ID), "-H", "Accept: application/octet-stream")
			if err != nil {
				return nil, fmt.Errorf("cannot verify %s without digest: %w", got.Name, err)
			}
			digest = "sha256:" + describe(got.Name, data).digest
		}
		if digest != "sha256:"+want.digest {
			return nil, fmt.Errorf("%s digest %q, expected sha256:%s", got.Name, digest, want.digest)
		}
		delete(pending, got.Name)
	}
	var missing []asset
	for _, a := range b.assets {
		if _, ok := pending[a.name]; ok {
			missing = append(missing, a)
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
		return r, fmt.Errorf("release %d missing %s, resume only a matching draft with release-draft", id, missing[0].name)
	}
	return r, nil
}

// A zero ID selects the draft operation. Only a reviewed positive ID may publish.
func (b batch) reconcile(id int64) error {
	r, err := b.find(id)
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
			return fmt.Errorf("found release %d after uncertain create, recheck with release-draft: %w", r.ID, createErr)
		}
	}
	missing, err := b.missing(r)
	if err != nil {
		return fmt.Errorf("review release %d: %w", r.ID, err)
	}
	if len(missing) > 0 && !r.Draft {
		return fmt.Errorf("published release %d missing %s, stop for maintainer review", r.ID, missing[0].name)
	}
	if len(missing) > 0 && id != 0 {
		return fmt.Errorf("draft %d missing %s, resume with release-draft", r.ID, missing[0].name)
	}
	if r.Draft && id == 0 {
		for _, a := range missing {
			if err := b.upload(r, a); err != nil {
				_, checkErr := b.complete(r.ID)
				return errors.Join(fmt.Errorf("uncertain upload of %s, inspect release %d before resuming release-draft: %w", a.name, r.ID, err), checkErr)
			}
		}
		r, err = b.complete(r.ID)
		if err != nil {
			return err
		}
	} else if r.Draft {
		if err := b.verifyTags(); err != nil {
			return err
		}
		r, err = b.complete(id)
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
				return errors.Join(publishErr, fmt.Errorf("release %d still draft, review before retrying release-publish", id))
			}
		}
	}
	state := "published"
	if r.Draft {
		state = "draft"
	}
	fmt.Printf("%s ID %d %s (%d verified assets)\n", state, r.ID, r.URL, len(b.assets))
	return nil
}
