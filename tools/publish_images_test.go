package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/layout"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	ociValidate "github.com/google/go-containerregistry/pkg/v1/validate"
	oci "github.com/opencontainers/image-spec/specs-go/v1"
)

func (f *fakeRegistry) tunnelLog() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.tunnels)
}

// localImage reads a retained layout with the OCI spec types only.
type localImage struct {
	ref, index string
	manifests  []oci.Descriptor
	blobs      string
}

func readLocalImage(t *testing.T, root, dir string) localImage {
	t.Helper()
	path := filepath.Join(root, "waitfor-"+dir)
	var outer, index oci.Index
	if err := json.Unmarshal([]byte(read(t, filepath.Join(path, "index.json"))), &outer); err != nil || len(outer.Manifests) != 1 {
		t.Fatalf("%s: %v", path, err)
	}
	blobs := filepath.Join(path, "blobs", "sha256")
	digest := outer.Manifests[0].Digest
	if err := json.Unmarshal([]byte(read(t, filepath.Join(blobs, digest.Encoded()))), &index); err != nil {
		t.Fatal(err)
	}
	ref := "ghcr.io/go-waitfor/waitfor-" + dir + ":" + outer.Manifests[0].Annotations[oci.AnnotationRefName]
	return localImage{ref, digest.String(), index.Manifests, blobs}
}

func (l localImage) summary(status string) string {
	s := fmt.Sprintf("%s@%s %s\n", l.ref, l.index, status)
	for _, m := range l.manifests {
		s += fmt.Sprintf("  %s/%s %s\n", m.Platform.OS, m.Platform.Architecture, m.Digest)
	}
	return s
}

// independentRead resolves each reference by tag and by digest straight from
// the registry's storage and compares every byte with the retained files.
func independentRead(t *testing.T, f *fakeRegistry, images, out string, dirs []string) {
	t.Helper()
	get := func(path string) ([]byte, string) {
		t.Helper()
		status, data, media := f.direct(http.MethodGet, path, "", nil)
		if status != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, status, data)
		}
		return data, media
	}
	for _, dir := range dirs {
		local := readLocalImage(t, images, dir)
		repo := "/v2/go-waitfor/waitfor-" + dir
		tag := strings.TrimPrefix(local.ref, "ghcr.io/go-waitfor/waitfor-"+dir+":")
		for _, ref := range []string{tag, local.index} {
			data, media := get(repo + "/manifests/" + ref)
			equal(t, media, oci.MediaTypeImageIndex)
			equal(t, fmt.Sprintf("sha256:%x", sha256.Sum256(data)), local.index)
		}
		data, _ := get(repo + "/manifests/" + local.index)
		var index oci.Index
		if err := json.Unmarshal(data, &index); err != nil || len(index.Manifests) != 2 {
			t.Fatalf("%s index: %v", dir, err)
		}
		for i, arch := range []string{"amd64", "arm64"} {
			d := index.Manifests[i]
			if d.Platform == nil || d.Platform.OS != "linux" || d.Platform.Architecture != arch || d.Digest != local.manifests[i].Digest {
				t.Fatalf("%s: unexpected platform %+v", dir, d)
			}
			raw, media := get(repo + "/manifests/" + d.Digest.String())
			equal(t, media, oci.MediaTypeImageManifest)
			equal(t, fmt.Sprintf("sha256:%x", sha256.Sum256(raw)), d.Digest.String())
			var m oci.Manifest
			if err := json.Unmarshal(raw, &m); err != nil || len(m.Layers) != 1 {
				t.Fatalf("%s/%s: %v", dir, arch, err)
			}
			config, _ := get(repo + "/blobs/" + m.Config.Digest.String())
			equal(t, string(config), read(t, filepath.Join(local.blobs, m.Config.Digest.Encoded())))
			var c oci.Image
			if err := json.Unmarshal(config, &c); err != nil || c.OS != "linux" || c.Architecture != arch ||
				!slices.Equal(c.Config.Entrypoint, []string{"/waitfor-" + dir}) {
				t.Fatalf("%s/%s config: %v %+v", dir, arch, err, c)
			}
			layer, _ := get(repo + "/blobs/" + m.Layers[0].Digest.String())
			archive := filepath.Join(out, fmt.Sprintf("waitfor-%s_1.23.4_linux_%s.tar.gz", dir, arch))
			if !bytes.Equal(layer, []byte(read(t, archive))) {
				t.Fatalf("%s/%s layer differs from %s", dir, arch, archive)
			}
		}
	}
}

// substitute keeps the original layers and rewrites the fs entrypoint, then
// regenerates every dependent descriptor into an internally consistent layout.
func substitute(t *testing.T, images string) (string, string, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "substituted images")
	runCmd(t, "cp", "-R", images, root)
	path := filepath.Join(root, "waitfor-fs")
	p, err := layout.FromPath(path)
	if err != nil {
		t.Fatal(err)
	}
	outer, err := p.ImageIndex()
	if err != nil {
		t.Fatal(err)
	}
	om, err := outer.IndexManifest()
	if err != nil {
		t.Fatal(err)
	}
	original, err := outer.ImageIndex(om.Manifests[0].Digest)
	if err != nil {
		t.Fatal(err)
	}
	im, err := original.IndexManifest()
	if err != nil {
		t.Fatal(err)
	}
	var platforms []mutate.IndexAddendum
	for _, d := range im.Manifests {
		img, err := original.Image(d.Digest)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := img.ConfigFile()
		if err != nil {
			t.Fatal(err)
		}
		cfg = cfg.DeepCopy()
		cfg.Config.Entrypoint = []string{"/bin/sh"}
		changed, err := mutate.ConfigFile(img, cfg)
		if err != nil {
			t.Fatal(err)
		}
		before, err := img.Manifest()
		if err != nil {
			t.Fatal(err)
		}
		after, err := changed.Manifest()
		if err != nil {
			t.Fatal(err)
		}
		if after.Layers[0].Digest != before.Layers[0].Digest || after.Config.Digest == before.Config.Digest {
			t.Fatal("expected the original layer with a new config")
		}
		platforms = append(platforms, mutate.IndexAddendum{Add: changed, Descriptor: v1.Descriptor{Platform: d.Platform}})
	}
	index := mutate.AppendManifests(empty.Index, platforms...)
	if err := ociValidate.Index(index); err != nil {
		t.Fatalf("replacement is not internally consistent: %v", err)
	}
	// The layers still stream from the original layout, so write beside it.
	replacement := filepath.Join(t.TempDir(), "waitfor-fs")
	if _, err := layout.Write(replacement, referenceIndex(index, "v1.23.4")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	runCmd(t, "cp", "-R", replacement, path)
	digest, err := index.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if digest == om.Manifests[0].Digest {
		t.Fatal("substitution kept the index digest")
	}
	return root, digest.String(), om.Manifests[0].Digest.String()
}

// exerciseRegistry runs the real publisher through Make against loopback
// registries after exerciseGitHub has published reviewed release 42.
func exerciseRegistry(t *testing.T, base, images string, names []string) {
	out, sha, path := os.Getenv("OUT"), os.Getenv("APPROVED"), os.Getenv("FAKE_GH")
	dirs := []string{"alpha", "bravo", "fs"}
	github := loadService(t, path)
	builds := read(t, filepath.Join(base, "builds"))
	refs := runCmd(t, "git", "show-ref")
	retained := t.TempDir()
	for _, dir := range []string{out, images} {
		runCmd(t, "cp", "-R", dir, filepath.Join(retained, filepath.Base(dir)))
	}

	// The test executable answers as the configured credential helper.
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.Symlink(exe, filepath.Join(bin, "docker-credential-waitfor-fixture")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	creds, docker := t.TempDir(), t.TempDir()
	t.Setenv("FAKE_CREDENTIALS", creds)
	const config = `{"credHelpers":{"ghcr.io":"waitfor-fixture"}}`
	write(t, filepath.Join(docker, "config.json"), config)
	t.Setenv("DOCKER_CONFIG", docker)
	t.Setenv("SSL_CERT_DIR", t.TempDir())
	t.Setenv("IMAGES", images)
	t.Setenv("DRAFT_ID", "42")
	for _, key := range []string{"NO_PROXY", "no_proxy", "HTTP_PROXY", "http_proxy", "REGISTRY_AUTH_FILE"} {
		t.Setenv(key, "")
	}
	var secrets []string
	use := func(t *testing.T) *fakeRegistry {
		t.Helper()
		f := newFakeRegistry(t)
		secrets = append(secrets, f.secret)
		write(t, filepath.Join(creds, "secret"), f.secret)
		for _, key := range []string{"HTTPS_PROXY", "https_proxy"} {
			t.Setenv(key, f.proxy.URL)
		}
		t.Setenv("SSL_CERT_FILE", f.caFile)
		return f
	}
	publish := func(t *testing.T, f *fakeRegistry, reason string, args ...string) string {
		t.Helper()
		cmd := exec.Command("make", append([]string{"-s", "release-publish-images"}, args...)...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		for _, secret := range secrets {
			if strings.Contains(stdout.String()+stderr.String(), secret) {
				t.Fatal("credential printed")
			}
		}
		if reason == "" && err != nil {
			t.Fatalf("%v\n%s", err, &stderr)
		}
		if reason != "" && (err == nil || stdout.Len() != 0 || !strings.Contains(stderr.String(), reason)) {
			t.Fatalf("expected %q and no summary, got %v\nstdout %s\nstderr %s", reason, err, &stdout, &stderr)
		}
		if f != nil {
			t.Logf("%d registry writes in total\n%s", len(writes(f.log())), &stderr)
		}
		return stdout.String()
	}
	untouched := func(t *testing.T, f *fakeRegistry) {
		t.Helper()
		if len(f.log()) != 0 || len(f.tunnelLog()) != 0 {
			t.Fatalf("registry contacted: %v %v", f.log(), f.tunnelLog())
		}
		if _, err := os.Stat(filepath.Join(creds, "calls")); !os.IsNotExist(err) {
			t.Fatalf("credential helper called: %v", err)
		}
	}

	t.Run("approval failures", func(t *testing.T) {
		f := use(t)
		parent := runCmd(t, "git", "rev-parse", sha+"^")
		publish(t, f, "APPROVED must equal", "APPROVED="+parent)
		publish(t, f, "MODULE", "MODULE=fs")
		reject(t, "separately", "make", "release-publish", "release-publish-images")
		reject(t, "invoke release-publish-images separately", "make", "release-images", "release-publish-images")
		publish(t, f, "DRAFT_ID", "DRAFT_ID=")
		publish(t, f, "expected reviewed ID 43", "DRAFT_ID=43")
		publish(t, f, "absolute", "IMAGES=relative")
		publish(t, f, "existing release-images directory", "IMAGES="+filepath.Join(base, "absent images"))
		publish(t, f, "separate directories", "IMAGES="+out)
		publish(t, f, "NOTES", "NOTES="+filepath.Join(base, "absent.md"))

		// An unsigned batch tag, then a retained batch the signature does not cover.
		tag := "refs/tags/contrib-v1.23.4"
		signed := runCmd(t, "git", "rev-parse", tag)
		message := runCmd(t, "git", "tag", "-l", "--format=%(contents:subject)", "contrib-v1.23.4")
		runCmd(t, "git", "tag", "-f", "-a", "contrib-v1.23.4", sha, "-m", message)
		publish(t, f, "verify-tag")
		runCmd(t, "git", "update-ref", tag, signed)
		other := filepath.Join(t.TempDir(), "other batch")
		runCmd(t, "cp", "-R", out, other)
		write(t, filepath.Join(other, names[1]), "changed")
		if err := os.Remove(filepath.Join(other, names[0])); err != nil {
			t.Fatal(err)
		}
		if err := checksums(other, names[1:]); err != nil {
			t.Fatal(err)
		}
		publish(t, f, "signed checksum mismatch", "OUT="+other)

		// GitHub must already hold the complete, published release.
		for _, tc := range []struct {
			reason string
			change func(*service)
		}{
			{"still a draft", func(s *service) { s.Record.Draft = true }},
			{"digest", func(s *service) { s.Assets[18].Digest = "sha256:wrong" }},
			{"missing", func(s *service) { s.Assets = s.Assets[:18] }},
			{"notes differ", func(s *service) { s.Record.Body = "changed" }},
		} {
			bad := loadService(t, path)
			tc.change(&bad)
			bad.save(t, path)
			publish(t, f, tc.reason)
			github.save(t, path)
		}
		t.Setenv("DOCKER_CONFIG", t.TempDir())
		write(t, filepath.Join(os.Getenv("DOCKER_CONFIG"), "config.json"), "{}")
		publish(t, f, "no credentials for ghcr.io")
		untouched(t, f)
	})

	t.Run("retained marker", func(t *testing.T) {
		f := use(t)
		remoteRefs := runCmd(t, "git", "ls-remote", "origin")
		notes := read(t, os.Getenv("NOTES"))
		// A bad final member must stop the whole batch before credential lookup.
		const marker = "waitfor-fs/oci-layout"
		original := read(t, filepath.Join(images, marker))
		rejectMarker := func(t *testing.T, root, reason string) {
			t.Helper()
			before := filepath.Join(t.TempDir(), "rejected images")
			runCmd(t, "cp", "-R", root, before)
			publish(t, f, "retained layout waitfor-fs: "+reason, "IMAGES="+root)
			untouched(t, f)
			runCmd(t, "diff", "-r", before, root)
		}
		for _, tc := range []struct{ name, data string }{
			{"second JSON value", original + "\n{}"},
			{"trailing junk", original + "junk"},
			{"trailing whitespace", original + " \t\n"},
			{"compact", `{"imageLayoutVersion":"1.0.0"}`},
			{"duplicate key", `{"imageLayoutVersion":"0.9.0","imageLayoutVersion":"1.0.0"}`},
			{"wrong version", strings.Replace(original, "1.0.0", "1.0.1", 1)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				root := filepath.Join(t.TempDir(), "changed images")
				runCmd(t, "cp", "-R", images, root)
				write(t, filepath.Join(root, marker), tc.data)
				rejectMarker(t, root, "oci-layout differs from release-images output")
			})
		}
		root := filepath.Join(t.TempDir(), "missing marker")
		runCmd(t, "cp", "-R", images, root)
		file := filepath.Join(root, marker)
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
		rejectMarker(t, root, "contains [blobs index.json], expected blobs, index.json and oci-layout")
		target := filepath.Join(images, marker)
		if err := os.Symlink(target, file); err != nil {
			t.Fatal(err)
		}
		rejectMarker(t, root, "unexpected entry oci-layout")
		link, err := os.Readlink(file)
		if err != nil {
			t.Fatal(err)
		}
		equal(t, link, target)
		equal(t, runCmd(t, "git", "ls-remote", "origin"), remoteRefs)
		equal(t, read(t, os.Getenv("NOTES")), notes)
	})

	t.Run("image substitution", func(t *testing.T) {
		f := use(t)
		root, changed, original := substitute(t, images)
		publish(t, f, "retained layout waitfor-fs: references index "+changed+` for "v1.23.4", expected index `+original, "IMAGES="+root)
		// Each change returns the diagnostic it must produce.
		for _, change := range []func(string) string{
			func(root string) string { // an extra member
				if err := os.Mkdir(filepath.Join(root, "waitfor-extra"), 0700); err != nil {
					t.Fatal(err)
				}
				return "IMAGES must hold one layout per release member: " + root + " contains [waitfor-alpha waitfor-bravo waitfor-extra waitfor-fs]"
			},
			func(root string) string { // a missing member
				if err := os.RemoveAll(filepath.Join(root, "waitfor-bravo")); err != nil {
					t.Fatal(err)
				}
				return "IMAGES must hold one layout per release member: " + root + " contains [waitfor-alpha waitfor-fs]"
			},
			func(root string) string { // an extra blob
				blobs := filepath.Join(root, "waitfor-alpha", "blobs", "sha256")
				write(t, filepath.Join(blobs, strings.Repeat("0", 64)), "extra")
				return "retained layout waitfor-alpha: " + blobs + " contains [" + strings.Repeat("0", 64)
			},
			func(root string) string { // a symlinked blob with the right bytes
				local := readLocalImage(t, root, "alpha")
				blob := filepath.Join(local.blobs, local.manifests[0].Digest.Encoded())
				copied := filepath.Join(t.TempDir(), "copied")
				runCmd(t, "cp", blob, copied)
				if err := os.Remove(blob); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(copied, blob); err != nil {
					t.Fatal(err)
				}
				return "retained layout waitfor-alpha: unexpected entry " + blob
			},
		} {
			root := filepath.Join(t.TempDir(), "changed images")
			runCmd(t, "cp", "-R", images, root)
			publish(t, f, change(root), "IMAGES="+root)
		}
		untouched(t, f)
	})

	tagPath := func(dir string) string { return "/v2/go-waitfor/waitfor-" + dir + "/manifests/v1.23.4" }
	t.Run("whole set stops before writes", func(t *testing.T) {
		for _, tc := range []struct {
			reason string
			setup  func(*testing.T, *fakeRegistry)
		}{
			{"conflicting content is never replaced", func(t *testing.T, f *fakeRegistry) {
				f.seed(t, tagPath("fs"), oci.MediaTypeImageIndex, []byte(`{"schemaVersion":2,"mediaType":"`+oci.MediaTypeImageIndex+`","manifests":[]}`))
			}},
			{"access denied", func(t *testing.T, f *fakeRegistry) { f.inject(&fault{"GET", tagPath("bravo"), "deny", nil}) }},
			{"inconclusive response", func(t *testing.T, f *fakeRegistry) { f.inject(&fault{"GET", tagPath("fs"), "bare404", nil}) }},
			{"transient registry failure", func(t *testing.T, f *fakeRegistry) {
				f.inject(&fault{"GET", tagPath("fs"), "unavailable", nil})
			}},
		} {
			t.Run(tc.reason, func(t *testing.T) {
				f := use(t)
				tc.setup(t, f)
				publish(t, f, tc.reason)
				if w := writes(f.log()); len(w) != 0 {
					t.Fatalf("wrote %v", w)
				}
				status, _, _ := f.direct(http.MethodGet, tagPath("alpha"), "", nil)
				equal(t, fmt.Sprint(status), "404")
			})
		}
	})

	var want strings.Builder
	for _, dir := range dirs {
		want.WriteString(readLocalImage(t, images, dir).summary("published"))
	}
	present := strings.ReplaceAll(want.String(), " published\n", " present\n")
	t.Run("happy path", func(t *testing.T) {
		f := use(t)
		equal(t, publish(t, f, ""), want.String())
		independentRead(t, f, images, out, dirs)
		before := len(f.log())
		equal(t, publish(t, f, ""), present)
		if w := writes(f.log()[before:]); len(w) != 0 {
			t.Fatalf("completed batch wrote %v", w)
		}
		t.Logf("published and re-verified read-only\n%s", want.String())
	})

	t.Run("interrupted publication", func(t *testing.T) {
		f := use(t)
		counts := func() int { return len(writes(f.log())) }
		f.inject(&fault{"PUT", tagPath("alpha"), "lose", nil},
			&fault{"PATCH", "/v2/go-waitfor/waitfor-bravo/blobs/uploads/", "interrupt", nil})
		publish(t, f, "uncertain write")
		first := counts()
		f.inject(&fault{"PUT", tagPath("bravo"), "lose", &fault{"GET", tagPath("bravo"), "unavailable", nil}})
		publish(t, f, "uncertain write of ghcr.io/go-waitfor/waitfor-bravo:v1.23.4")
		second := counts()
		third := publish(t, f, "")
		equal(t, third, strings.Replace(present, readLocalImage(t, images, "fs").summary("present"), readLocalImage(t, images, "fs").summary("published"), 1))
		after := counts()
		equal(t, publish(t, f, ""), present)
		if counts() != after {
			t.Fatalf("completed batch wrote %v", writes(f.log())[after:])
		}
		independentRead(t, f, images, out, dirs)
		attempts, accepted := tagPuts(f.log(), "v1.23.4")
		equal(t, fmt.Sprint(attempts), "map[go-waitfor/waitfor-alpha:1 go-waitfor/waitfor-bravo:1 go-waitfor/waitfor-fs:1]")
		equal(t, fmt.Sprint(accepted), fmt.Sprint(attempts))
		for _, w := range writes(f.log()) {
			if w.Method == http.MethodDelete {
				t.Fatalf("deleted %s", w.Path)
			}
		}
		t.Logf("registry writes per attempt: %d, %d, %d, 0; one accepted assignment per tag", first, second-first, after-second)
	})

	// Everything outside the loopback registries stays exactly as reviewed.
	equal(t, fmt.Sprint(loadService(t, path).Writes), fmt.Sprint(github.Writes))
	equal(t, read(t, filepath.Join(base, "builds")), builds)
	runCmd(t, "diff", "-r", filepath.Join(retained, filepath.Base(out)), out)
	runCmd(t, "diff", "-r", filepath.Join(retained, filepath.Base(images)), images)
	equal(t, runCmd(t, "git", "status", "--porcelain"), "")
	equal(t, runCmd(t, "git", "show-ref"), refs)
	equal(t, read(t, filepath.Join(docker, "config.json")), config)
	for _, call := range strings.Split(strings.TrimSpace(read(t, filepath.Join(creds, "calls"))), "\n") {
		equal(t, call, "get ghcr.io")
	}
}
