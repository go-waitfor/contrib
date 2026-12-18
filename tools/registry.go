package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/authn/github"
	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"github.com/google/go-containerregistry/pkg/v1/static"
	"github.com/google/go-containerregistry/pkg/v1/types"
)

// Every member publishes one exact version tag in this namespace and nowhere else.
const imageNamespace = "ghcr.io/go-waitfor"

// Grammars from the OCI Distribution Specification.
var (
	pathComponent = regexp.MustCompile(`^[a-z0-9]+(?:(?:\.|_|__|-+)[a-z0-9]+)*$`)
	tagName       = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}$`)
)

// imageReference validates the destination and refuses any rewritten form.
func imageReference(dir, version string) (name.Tag, error) {
	repo := "waitfor-" + dir
	want := imageNamespace + "/" + repo + ":" + version
	if !pathComponent.MatchString(repo) || !tagName.MatchString(version) {
		return name.Tag{}, fmt.Errorf("invalid image reference %q", want)
	}
	tag, err := name.NewTag(want, name.StrictValidation)
	if err != nil {
		return tag, fmt.Errorf("invalid image reference %q: %w", want, err)
	}
	if tag.String() != want || tag.RegistryStr() != "ghcr.io" ||
		tag.RepositoryStr() != "go-waitfor/"+repo || tag.TagStr() != version {
		return tag, fmt.Errorf("image reference %q would be rewritten as %q", want, tag.String())
	}
	return tag, nil
}

// blob holds verified bytes. Manifests are pushed exactly as held here.
type blob struct {
	media  types.MediaType
	digest v1.Hash
	data   []byte
}

func newBlob(media types.MediaType, data []byte) blob {
	digest, _, _ := v1.SHA256(bytes.NewReader(data)) // reading memory cannot fail
	return blob{media, digest, data}
}

func (b blob) RawManifest() ([]byte, error)        { return b.data, nil }
func (b blob) MediaType() (types.MediaType, error) { return b.media, nil }

type platformBlobs struct {
	platform                string
	manifest, config, layer blob
}

// memberImage is the complete expected graph for one version reference.
type memberImage struct {
	dir       string
	tag       name.Tag
	reference []byte // the local layout's index.json
	index     blob
	platforms []platformBlobs
}

func (m memberImage) pinned() string { return m.tag.String() + "@" + m.index.digest.String() }

// expectedImage derives every byte from the verified archives with the same
// construction as release-images. Layers are the original archive bytes.
func (b batch) expectedImage(dir string, archives map[target][]byte) (memberImage, error) {
	m := memberImage{dir: dir}
	var err error
	if m.tag, err = imageReference(dir, b.version); err != nil {
		return m, err
	}
	index, err := b.imageIndex(dir, archives)
	if err != nil {
		return m, err
	}
	if m.reference, err = referenceIndex(index, b.version).RawManifest(); err != nil {
		return m, err
	}
	raw, err := index.RawManifest()
	if err != nil {
		return m, err
	}
	m.index = newBlob(types.OCIImageIndex, raw)
	manifest, err := index.IndexManifest()
	if err != nil {
		return m, err
	}
	for _, d := range manifest.Manifests {
		if d.Platform == nil {
			return m, errors.New("platform descriptor without platform")
		}
		t := target{d.Platform.OS, d.Platform.Architecture}
		img, err := index.Image(d.Digest)
		if err != nil {
			return m, err
		}
		raw, err := img.RawManifest()
		if err != nil {
			return m, err
		}
		config, err := img.RawConfigFile()
		if err != nil {
			return m, err
		}
		mf, err := img.Manifest()
		if err != nil {
			return m, err
		}
		if len(mf.Layers) != 1 {
			return m, fmt.Errorf("%s: expected one layer", t.os+"/"+t.arch)
		}
		p := platformBlobs{
			platform: t.os + "/" + t.arch,
			manifest: newBlob(d.MediaType, raw),
			config:   newBlob(mf.Config.MediaType, config),
			layer:    newBlob(mf.Layers[0].MediaType, archives[t]),
		}
		if p.manifest.digest != d.Digest || p.config.digest != mf.Config.Digest || p.layer.digest != mf.Layers[0].Digest {
			return m, fmt.Errorf("%s: inconsistent image construction", p.platform)
		}
		m.platforms = append(m.platforms, p)
	}
	digest, err := index.Digest()
	if err != nil {
		return m, err
	}
	if len(m.platforms) != 2 || m.index.digest != digest {
		return m, errors.New("expected one index with two Linux platforms")
	}
	return m, nil
}

// registryClient has no destination, transport or credential override outside tests.
type registryClient struct {
	keychain authn.Keychain
	base     http.RoundTripper
	log      io.Writer
}

func productionRegistry(log io.Writer) registryClient {
	return registryClient{github.Keychain, remote.DefaultTransport, log}
}

type repoClient struct {
	img  memberImage
	repo name.Repository
	opts []remote.Option
	log  io.Writer
}

func (c registryClient) connect(ctx context.Context, img memberImage) (*repoClient, error) {
	repo := img.tag.Context()
	auth, err := authn.Resolve(ctx, c.keychain, repo)
	if err != nil {
		return nil, fmt.Errorf("%s: cannot read the configured registry credentials: %w", repo, err)
	}
	if auth == authn.Anonymous {
		return nil, fmt.Errorf("no credentials for %s, set the image job GITHUB_TOKEN", repo.RegistryStr())
	}
	// A wrapper reuses this token and suppresses the library's own retry,
	// logging and user-agent layers. A write is never replayed automatically.
	rt, err := transport.NewWithContext(ctx, repo.Registry, auth, c.base, []string{repo.Scope(transport.PushScope)})
	if err != nil {
		return nil, fmt.Errorf("%s: cannot authenticate for push: %w", repo, err)
	}
	return &repoClient{img, repo, []remote.Option{
		remote.WithContext(ctx),
		remote.WithTransport(rt),
		remote.WithRetryPredicate(func(error) bool { return false }),
		remote.WithJobs(1),
	}, c.log}, nil
}

// Absence needs a structured 404 for an unknown manifest or repository.
func confirmedAbsent(err error) bool {
	var terr *transport.Error
	if !errors.As(err, &terr) || terr.StatusCode != http.StatusNotFound || len(terr.Errors) == 0 {
		return false
	}
	for _, d := range terr.Errors {
		if d.Code != transport.ManifestUnknownErrorCode && d.Code != transport.NameUnknownErrorCode {
			return false
		}
	}
	return true
}

func unknownState(ref name.Reference, err error) error {
	kind := "inconclusive response"
	var terr *transport.Error
	if errors.As(err, &terr) {
		switch {
		case terr.StatusCode == http.StatusUnauthorized || terr.StatusCode == http.StatusForbidden:
			kind = "access denied"
		case terr.StatusCode == http.StatusTooManyRequests || terr.StatusCode >= 500:
			kind = "transient registry failure"
		}
	}
	return fmt.Errorf("%s: %s, state unknown and absence not assumed: %w", ref, kind, err)
}

// check reports whether ref holds exactly want. Different, malformed or
// unverifiable content is an error and is never replaced.
func (r *repoClient) check(ref name.Reference, want blob) (bool, error) {
	d, err := remote.Get(ref, r.opts...)
	if confirmedAbsent(err) {
		return false, nil
	}
	if err != nil {
		return false, unknownState(ref, err)
	}
	if d.Digest != want.digest || d.MediaType != want.media || !bytes.Equal(d.Manifest, want.data) {
		return false, fmt.Errorf("%s is %s (%s, %d bytes), expected %s (%s, %d bytes); conflicting content is never replaced or deleted",
			ref, d.Digest, d.MediaType, d.Size, want.digest, want.media, len(want.data))
	}
	return true, nil
}

// readBlob proves that the registry serves exactly want.
func (r *repoClient) readBlob(want blob) error {
	ref := r.repo.Digest(want.digest.String())
	layer, err := remote.Layer(ref, r.opts...)
	if err != nil {
		return err
	}
	rc, err := layer.Compressed()
	if err != nil {
		return fmt.Errorf("%s: blob not verified: %w", ref, err)
	}
	data, err := io.ReadAll(rc) // the reader checks the digest at EOF
	err = errors.Join(err, rc.Close())
	if err != nil {
		return fmt.Errorf("%s: blob not verified: %w", ref, err)
	}
	if !bytes.Equal(data, want.data) {
		return fmt.Errorf("%s: served bytes differ from the verified %s", ref, want.media)
	}
	return nil
}

// verifyGraph reads every platform manifest, config and layer by digest.
func (r *repoClient) verifyGraph() error {
	ok, err := r.check(r.repo.Digest(r.img.index.digest.String()), r.img.index)
	if err == nil && !ok {
		err = fmt.Errorf("%s: index %s is missing", r.repo, r.img.index.digest)
	}
	if err != nil {
		return err
	}
	for _, p := range r.img.platforms {
		ok, err := r.check(r.repo.Digest(p.manifest.digest.String()), p.manifest)
		if err == nil && !ok {
			err = fmt.Errorf("%s: %s manifest %s is missing", r.repo, p.platform, p.manifest.digest)
		}
		if err != nil {
			return err
		}
		for _, b := range []blob{p.config, p.layer} {
			if err := r.readBlob(b); err != nil {
				return err
			}
		}
	}
	return nil
}

// note reports progress. A failed progress write never changes the outcome.
func note(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}

func uncertain(target fmt.Stringer, writeErr, readErr error) error {
	return fmt.Errorf("uncertain write of %s, read-back did not confirm it. Rerun with the same inputs: %w",
		target, errors.Join(writeErr, readErr))
}

// upload sends one blob. HEAD skips content the registry already holds.
func (r *repoClient) upload(b blob) error {
	err := remote.WriteLayer(r.repo, static.NewLayer(b.data, b.media), r.opts...)
	if err == nil {
		return nil
	}
	ref := r.repo.Digest(b.digest.String())
	if readErr := r.readBlob(b); readErr != nil {
		return uncertain(ref, err, readErr)
	}
	note(r.log, "%s: upload reply failed, read-back confirmed the blob (%v)\n", ref, err)
	return nil
}

func (r *repoClient) put(ref name.Reference, m blob) error {
	err := remote.Put(ref, m, r.opts...)
	if err == nil {
		return nil
	}
	ok, readErr := r.check(ref, m)
	if !ok || readErr != nil {
		return uncertain(ref, err, readErr)
	}
	note(r.log, "%s: write reply failed, read-back confirmed %s (%v)\n", ref, m.digest, err)
	return nil
}

func (r *repoClient) putDigest(m blob) error {
	ref := r.repo.Digest(m.digest.String())
	ok, err := r.check(ref, m)
	if err != nil || ok {
		return err
	}
	return r.put(ref, m)
}

// publish writes content in dependency order, then exposes the version tag.
func (r *repoClient) publish() (string, error) {
	for _, p := range r.img.platforms {
		for _, b := range []blob{p.layer, p.config} {
			if err := r.upload(b); err != nil {
				return "", err
			}
		}
		if err := r.putDigest(p.manifest); err != nil {
			return "", err
		}
	}
	if err := r.putDigest(r.img.index); err != nil {
		return "", err
	}
	if err := r.verifyGraph(); err != nil {
		return "", err
	}
	// Single-writer assumption: nothing prevents another writer between this
	// read and the assignment. The read-back below detects a different result.
	present, err := r.check(r.img.tag, r.img.index)
	if err != nil {
		return "", err
	}
	status := "present"
	if !present {
		if err := r.put(r.img.tag, r.img.index); err != nil {
			return "", err
		}
		status = "published"
	}
	ok, err := r.check(r.img.tag, r.img.index)
	if err == nil && !ok {
		err = fmt.Errorf("%s is not visible after assignment, rerun with the same inputs", r.img.tag)
	}
	return status, err
}

// reconcile preflights the entire set before the first write, publishes only
// confirmed absences in order and finally re-verifies every reference.
func (c registryClient) reconcile(ctx context.Context, images []memberImage, out io.Writer) error {
	clients := make([]*repoClient, len(images))
	status := make([]string, len(images))
	for i, img := range images {
		rc, err := c.connect(ctx, img)
		if err != nil {
			return fmt.Errorf("preflight stopped before any registry write: %w", err)
		}
		present, err := rc.check(img.tag, img.index)
		if err != nil {
			return fmt.Errorf("preflight stopped before any registry write: %w", err)
		}
		if present {
			if err := rc.verifyGraph(); err != nil {
				return fmt.Errorf("preflight stopped before any registry write, %s is incomplete: %w", img.tag, err)
			}
			status[i] = "present"
		}
		note(c.log, "%s %s\n", img.tag, map[bool]string{true: "present and verified", false: "confirmed absent"}[present])
		clients[i] = rc
	}
	for i, rc := range clients {
		if status[i] != "" {
			continue
		}
		s, err := rc.publish()
		if err != nil {
			err = fmt.Errorf("%s: %w", rc.img.tag, err)
			if i > 0 {
				var done []string
				for _, img := range images[:i] {
					done = append(done, img.tag.String())
				}
				err = fmt.Errorf("%w\nverified references stay in place: %s", err, strings.Join(done, " "))
			}
			return err
		}
		status[i] = s
		note(c.log, "%s %s\n", rc.img.tag, s)
	}
	var summary strings.Builder
	for i, rc := range clients {
		ok, err := rc.check(rc.img.tag, rc.img.index)
		if err == nil && !ok {
			err = fmt.Errorf("%s disappeared during publication", rc.img.tag)
		}
		if err == nil {
			err = rc.verifyGraph()
		}
		if err != nil {
			return fmt.Errorf("final verification: %w", err)
		}
		fmt.Fprintf(&summary, "%s %s\n", rc.img.pinned(), status[i])
		for _, p := range rc.img.platforms {
			fmt.Fprintf(&summary, "  %s %s\n", p.platform, p.manifest.digest)
		}
	}
	_, err := io.WriteString(out, summary.String())
	return err
}
