package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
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

func firstManifestPath(t *testing.T, root, dir string) string {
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
	return filepath.Join(blobs, index.Manifests[0].Digest.Encoded())
}

// Independently resolve every published tag and digest and compare the
// original GitHub asset bytes with each layer returned by the registry.
func (r rehearsal) verifyRegistry(t *testing.T, f *fakeRegistry, summary string) {
	t.Helper()
	get := func(path, media string) []byte {
		t.Helper()
		status, data, got := f.direct(http.MethodGet, path, "", nil)
		if status != http.StatusOK || (media != "" && media != got) {
			t.Fatalf("GET %s: %d %s", path, status, got)
		}
		return data
	}
	digest := func(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }
	attempts, accepted := tagPuts(f.log(), r.version)
	if len(attempts) != len(r.dirs) || len(accepted) != len(r.dirs) {
		t.Fatalf("tag assignments: %v %v", attempts, accepted)
	}
	for _, dir := range r.dirs {
		name := "go-waitfor/waitfor-" + dir
		if attempts[name] != 1 || accepted[name] != 1 {
			t.Fatalf("%s: not assigned exactly once", name)
		}
		repo := "/v2/" + name
		data := get(repo+"/manifests/"+r.version, oci.MediaTypeImageIndex)
		indexID := digest(data)
		if !strings.Contains(summary, "ghcr.io/"+name+":"+r.version+"@"+indexID+" ") {
			t.Fatal(summary)
		}
		equal(t, digest(get(repo+"/manifests/"+indexID, oci.MediaTypeImageIndex)), indexID)
		var index oci.Index
		if err := json.Unmarshal(data, &index); err != nil || len(index.Manifests) != 2 {
			t.Fatalf("%s index: %v", dir, err)
		}
		for i, arch := range []string{"amd64", "arm64"} {
			d := index.Manifests[i]
			if d.Platform == nil || d.Platform.OS != "linux" || d.Platform.Architecture != arch ||
				!strings.Contains(summary, "linux/"+arch+" "+d.Digest.String()) {
				t.Fatalf("%s: unexpected platform %+v", dir, d)
			}
			raw := get(repo+"/manifests/"+d.Digest.String(), oci.MediaTypeImageManifest)
			equal(t, digest(raw), d.Digest.String())
			var m oci.Manifest
			if err := json.Unmarshal(raw, &m); err != nil || len(m.Layers) != 1 {
				t.Fatalf("%s/%s: %v", dir, arch, err)
			}
			config := get(repo+"/blobs/"+m.Config.Digest.String(), "")
			equal(t, digest(config), m.Config.Digest.String())
			var c oci.Image
			if err := json.Unmarshal(config, &c); err != nil || c.OS != "linux" || c.Architecture != arch ||
				c.Config.Labels[oci.AnnotationRevision] != r.sha || c.Config.Labels[oci.AnnotationVersion] != r.version ||
				!slices.Equal(c.Config.Entrypoint, []string{"/waitfor-" + dir}) {
				t.Fatalf("%s/%s config: %v %+v", dir, arch, err, c)
			}
			layer := get(repo+"/blobs/"+m.Layers[0].Digest.String(), "")
			equal(t, digest(layer), m.Layers[0].Digest.String())
			archive := filepath.Join(r.service+".assets", fmt.Sprintf("waitfor-%s_%s_linux_%s.tar.gz", dir, r.version[1:], arch))
			if !bytes.Equal(layer, []byte(read(t, archive))) {
				t.Fatalf("%s/%s layer differs from %s", dir, arch, archive)
			}
		}
	}
	t.Logf("verified %d image indexes, %d platform manifests and their original archive layers\n%s", len(r.dirs), 2*len(r.dirs), summary)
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

func layoutFailures(t *testing.T, b batch, images string) {
	rejectLayout := func(t *testing.T, root, reason string) {
		t.Helper()
		if err := b.checkLayouts(root); err == nil || !strings.Contains(err.Error(), reason) {
			t.Fatalf("expected %q, got %v", reason, err)
		}
	}
	t.Run("retained marker", func(t *testing.T) {
		// A bad final member must stop the whole batch.
		const marker = "waitfor-fs/oci-layout"
		original := read(t, filepath.Join(images, marker))
		rejectMarker := func(t *testing.T, root, reason string) {
			t.Helper()
			before := filepath.Join(t.TempDir(), "rejected images")
			runCmd(t, "cp", "-R", root, before)
			rejectLayout(t, root, "retained layout waitfor-fs: "+reason)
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
	})

	t.Run("image substitution", func(t *testing.T) {
		root, changed, original := substitute(t, images)
		rejectLayout(t, root, "retained layout waitfor-fs: references index "+changed+` for "v1.23.4", expected index `+original)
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
				blob := firstManifestPath(t, root, "alpha")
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
			rejectLayout(t, root, change(root))
		}
	})
}

func (r rehearsal) registryRecovery(t *testing.T) {
	tagPath := func(dir string) string { return "/v2/go-waitfor/waitfor-" + dir + "/manifests/" + r.version }
	t.Run("approval failures", func(t *testing.T) {
		f := loopback(t)
		github := loadService(t, r.service)
		r.job(t, "release-publish-images", "MODULE", "MODULE=fs")
		r.job(t, "release-publish-images", "DRAFT_ID", "DRAFT_ID=")
		r.job(t, "release-publish-images", "expected reviewed ID 43", "DRAFT_ID=43")
		for _, tc := range []struct {
			reason string
			change func(*service)
		}{
			{"still a draft", func(s *service) { s.Record.Draft = true }},
			{"digest", func(s *service) { s.Assets[len(s.Assets)-1].Digest = "sha256:wrong" }},
			{"missing", func(s *service) { s.Assets = s.Assets[1:] }},
			{"notes differ", func(s *service) { s.Record.Body = "changed" }},
		} {
			bad := loadService(t, r.service)
			tc.change(&bad)
			bad.save(t, r.service)
			r.job(t, "release-publish-images", tc.reason)
			github.save(t, r.service)
		}
		t.Setenv("GITHUB_TOKEN", "")
		r.job(t, "release-publish-images", "no credentials for ghcr.io")
		if len(f.log()) != 0 || len(f.tunnelLog()) != 0 {
			t.Fatalf("registry contacted: %v %v", f.log(), f.tunnelLog())
		}
	})
	t.Run("whole set stops before writes", func(t *testing.T) {
		for _, tc := range []struct {
			reason, fault string
		}{
			{"conflicting content is never replaced", ""},
			{"access denied", "deny"},
			{"inconclusive response", "bare404"},
			{"transient registry failure", "unavailable"},
		} {
			t.Run(tc.reason, func(t *testing.T) {
				f := loopback(t)
				if tc.fault == "" {
					f.seed(t, tagPath("net"), oci.MediaTypeImageIndex, []byte(`{"schemaVersion":2,"mediaType":"`+oci.MediaTypeImageIndex+`","manifests":[]}`))
				} else {
					f.inject(&fault{"GET", tagPath("net"), tc.fault, nil})
				}
				r.job(t, "release-publish-images", tc.reason)
				if w := writes(f.log()); len(w) != 0 {
					t.Fatalf("wrote %v", w)
				}
			})
		}
	})
	t.Run("interrupted publication", func(t *testing.T) {
		f := loopback(t)
		counts := func() int { return len(writes(f.log())) }
		f.inject(&fault{"PUT", tagPath("fs"), "lose", nil},
			&fault{"PATCH", "/v2/go-waitfor/waitfor-net/blobs/uploads/", "interrupt", nil})
		r.job(t, "release-publish-images", "uncertain write")
		first := counts()
		if loadService(t, r.service).Record.Draft {
			t.Fatal("GitHub publication rolled back")
		}
		f.inject(&fault{"PUT", tagPath("net"), "lose", &fault{"GET", tagPath("net"), "unavailable", nil}})
		r.job(t, "release-publish-images", "uncertain write of ghcr.io/go-waitfor/waitfor-net:"+r.version)
		second := counts()
		present := r.job(t, "release-publish-images", "")
		r.verifyRegistry(t, f, present)
		if strings.Count(present, " present\n") != len(r.dirs) || counts() != second {
			t.Fatalf("completed batch wrote %v\n%s", writes(f.log())[second:], present)
		}
		for _, w := range writes(f.log()) {
			if w.Method == http.MethodDelete {
				t.Fatalf("deleted %s", w.Path)
			}
		}
		t.Logf("registry writes per attempt: %d, %d, 0; one accepted assignment per tag", first, second-first)
	})
}
