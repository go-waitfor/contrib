package main

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	oci "github.com/opencontainers/image-spec/specs-go/v1"
)

func TestImageDestination(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo, out := filepath.Join(base, "repo"), filepath.Join(base, "archives")
	for _, dir := range []string{repo, out} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(repo)
	for name, target := range map[string]string{"source": repo, "retained": out, "dangling": "absent", "parent": base} {
		if err := os.Symlink(target, filepath.Join(base, name)); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(base, "file"), "caller")
	for _, path := range []string{"", "relative", base, repo, repo + "/new", base + "/source/new",
		out, out + "/new", base + "/retained/new", base + "/dangling", base + "/file", base + "/absent/new"} {
		if _, err := imageDestination(out, path); err == nil {
			t.Errorf("accepted IMAGES=%q", path)
		}
	}
	got, err := imageDestination(out, base+"/parent/archives with spaces")
	if err != nil {
		t.Fatal(err)
	}
	equal(t, got, base+"/archives with spaces")
	equal(t, read(t, base+"/file"), "caller")
}

func TestImageLayers(t *testing.T) {
	b := batch{release: release{[]string{"demo"}, "v1.2.3", strings.Repeat("a", 40)}, out: t.TempDir()}
	assets := map[string]asset{}
	for _, arch := range []string{"amd64", "arm64"} {
		name := "waitfor-demo_1.2.3_linux_" + arch + ".tar.gz"
		path := filepath.Join(b.out, name)
		if err := writeArchive(path, []entry{{"waitfor-demo", 0755, []byte(arch)}, {"LICENSE", 0644, []byte("license")}}); err != nil {
			t.Fatal(err)
		}
		a := describe(name, []byte(read(t, path)))
		assets[name] = a
		b.assets = append(b.assets, a)
	}
	var first string
	for range 2 {
		root := t.TempDir()
		var summary strings.Builder
		if err := b.writeImage(root, "demo", assets, &summary); err != nil {
			t.Fatal(err)
		}
		equal(t, summary.String(), inspectLayout(t, root, b.out, "demo", b.version, b.sha, nil))
		if first != "" {
			runCmd(t, "diff", "-r", first, root)
		}
		first = root
	}

	// Change a later layer after verification. The earlier layout must disappear
	// along with the private directory, without touching the supplied files.
	b.dirs = append(b.dirs, "later")
	name := "waitfor-later_1.2.3_linux_amd64.tar.gz"
	b.assets = append(b.assets, describe(name, []byte("before")))
	write(t, filepath.Join(b.out, name), "change")
	parent := t.TempDir()
	dest := filepath.Join(parent, "images")
	if err := b.assembleImages(dest, dest); err == nil || !strings.Contains(err.Error(), name+": archive changed") {
		t.Fatalf("expected changed archive, got %v", err)
	}
	assertEmpty(t, parent)
	equal(t, read(t, filepath.Join(b.out, name)), "change")
}

func assertEmpty(t *testing.T, dir string) {
	t.Helper()
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("unexpected output or staging in %s: %v, %v", dir, entries, err)
	}
}

// Walk the layout with the OCI spec types independently of the writer. Resolve
// each descriptor from its parent, then check the actual file before decoding.
func inspectLayout(t *testing.T, root, out, dir, version, sha string, docs []string) string {
	t.Helper()
	name := "waitfor-" + dir
	path := filepath.Join(root, name)
	decode := func(data []byte, v any) {
		t.Helper()
		if err := json.Unmarshal(data, v); err != nil {
			t.Fatal(err)
		}
	}
	blob := func(d oci.Descriptor, media string, v any) string {
		t.Helper()
		equal(t, d.MediaType, media)
		file := filepath.Join(path, "blobs", "sha256", strings.TrimPrefix(d.Digest.String(), "sha256:"))
		info, err := os.Lstat(file)
		if err != nil || !info.Mode().IsRegular() || info.Size() != d.Size {
			t.Fatalf("invalid blob %s: %v, %v", file, info, err)
		}
		data := []byte(read(t, file))
		equal(t, d.Digest.String(), fmt.Sprintf("sha256:%x", sha256.Sum256(data)))
		if v != nil {
			decode(data, v)
		}
		return file
	}
	marker := read(t, filepath.Join(path, "oci-layout"))
	if marker != layoutMarker {
		t.Fatalf("%s/oci-layout: writer produced %q, expected %q", name, marker, layoutMarker)
	}
	var layout oci.ImageLayout
	decode([]byte(marker), &layout)
	equal(t, layout.Version, "1.0.0")
	var outer, index oci.Index
	decode([]byte(read(t, filepath.Join(path, "index.json"))), &outer)
	if outer.SchemaVersion != 2 || outer.MediaType != oci.MediaTypeImageIndex || len(outer.Manifests) != 1 {
		t.Fatalf("expected one version reference: %+v", outer)
	}
	ref := outer.Manifests[0]
	equal(t, ref.Annotations[oci.AnnotationRefName], version)
	blob(ref, oci.MediaTypeImageIndex, &index)
	if index.SchemaVersion != 2 || index.MediaType != oci.MediaTypeImageIndex || len(index.Manifests) != 2 {
		t.Fatalf("expected two platform descriptors: %+v", index)
	}
	var summary strings.Builder
	fmt.Fprintf(&summary, "%s %s index %s\n", name, version, ref.Digest)
	for i, arch := range []string{"amd64", "arm64"} {
		d := index.Manifests[i]
		if d.Platform == nil || d.Platform.OS != "linux" || d.Platform.Architecture != arch {
			t.Fatalf("expected linux/%s, got %+v", arch, d.Platform)
		}
		var m oci.Manifest
		blob(d, oci.MediaTypeImageManifest, &m)
		if m.SchemaVersion != 2 || m.MediaType != oci.MediaTypeImageManifest || len(m.Layers) != 1 {
			t.Fatalf("unexpected manifest: %+v", m)
		}
		var c oci.Image
		blob(m.Config, oci.MediaTypeImageConfig, &c)
		equal(t, c.OS, "linux")
		equal(t, c.Architecture, arch)
		equal(t, c.Config.User, "65532:65532")
		equal(t, c.Config.WorkingDir, "/")
		equal(t, c.Config.Labels[oci.AnnotationVersion], version)
		equal(t, c.Config.Labels[oci.AnnotationRevision], sha)
		equal(t, c.Config.Labels[oci.AnnotationSource], "https://github.com/go-waitfor/contrib")
		if !slices.Equal(c.Config.Entrypoint, []string{"/" + name}) || len(c.Config.Cmd) != 0 ||
			c.RootFS.Type != "layers" || len(c.RootFS.DiffIDs) != 1 || c.Created == nil || !c.Created.Equal(epoch) {
			t.Fatalf("unexpected config: %+v", c)
		}
		layer := blob(m.Layers[0], oci.MediaTypeImageLayerGzip, nil)
		archive := filepath.Join(out, name+"_"+strings.TrimPrefix(version, "v")+"_linux_"+arch+".tar.gz")
		original, err := os.Stat(archive)
		if err != nil {
			t.Fatal(err)
		}
		copyInfo, err := os.Stat(layer)
		if err != nil || os.SameFile(original, copyInfo) || read(t, layer) != read(t, archive) {
			t.Fatalf("expected independent copy of %s: %v", archive, err)
		}
		gz, err := gzip.NewReader(strings.NewReader(read(t, layer)))
		if err != nil {
			t.Fatal(err)
		}
		diff := sha256.Sum256(contents(t, gz)) // through EOF, including all tar padding
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		equal(t, c.RootFS.DiffIDs[0].String(), fmt.Sprintf("sha256:%x", diff))
		if docs != nil {
			inspectArchive(t, layer, dir, "linux", arch, docs)
		}
		fmt.Fprintf(&summary, "  linux/%s manifest %s layer %s\n", arch, d.Digest, m.Layers[0].Digest)
	}
	return summary.String()
}

func checkImages(t *testing.T, base, out, sha, version string, docs map[string][]string, root string) {
	t.Helper()
	got := runVerified(t, base, out, sha, "", "release-images", "IMAGES="+root)
	dirs, err := os.ReadDir(root)
	if err != nil || len(dirs) != len(docs) {
		t.Fatalf("unexpected layouts: %v, %v", dirs, err)
	}
	var want strings.Builder
	for _, entry := range dirs {
		dir := strings.TrimPrefix(entry.Name(), "waitfor-")
		if !entry.IsDir() || docs[dir] == nil {
			t.Fatalf("unexpected image %s", entry.Name())
		}
		want.WriteString(inspectLayout(t, root, out, dir, version, sha, docs[dir]))
	}
	equal(t, got, want.String())
	t.Logf("one private rebuild, %d image layouts\n%s", len(dirs), got)
}

func imageFailures(t *testing.T, base, out, sha string) {
	t.Helper()
	t.Setenv("APPROVED", sha)
	t.Setenv("OUT", out)
	builds := filepath.Join(base, "builds")
	before := read(t, builds)
	parent := t.TempDir()
	dest := filepath.Join(parent, "images")
	reject(t, "APPROVED", "make", "release-images", "IMAGES="+dest, "APPROVED="+sha[:10])
	reject(t, "MODULE", "make", "release-images", "IMAGES="+dest, "MODULE=fs")
	reject(t, "outside OUT", "make", "release-images", "IMAGES="+filepath.Join(out, "images"))
	saved := t.TempDir()
	write(t, filepath.Join(saved, "sentinel"), "preserve me")
	reject(t, "already exists", "make", "release-images", "IMAGES="+saved)
	equal(t, read(t, filepath.Join(saved, "sentinel")), "preserve me")
	equal(t, read(t, builds), before)
	assertEmpty(t, parent)

	// Exercise the final checks after all layouts have been written, without
	// introducing timing dependencies or a hook in the production target.
	r := release{[]string{"alpha", "bravo", "fs"}, "v1.23.4", sha}
	b, err := r.plan()
	if err != nil {
		t.Fatal(err)
	}
	failure := func(reason string) {
		t.Helper()
		if err := b.assembleImages(dest, dest); err == nil || !strings.Contains(err.Error(), reason) {
			t.Fatalf("expected %q, got %v", reason, err)
		}
		assertEmpty(t, parent)
	}
	write(t, filepath.Join(out, "extra"), "drift")
	failure("unexpected asset")
	equal(t, read(t, filepath.Join(out, "extra")), "drift")
	if err := os.Remove(filepath.Join(out, "extra")); err != nil {
		t.Fatal(err)
	}
	write(t, "drift", "local file")
	failure("clean checkout")
	equal(t, read(t, "drift"), "local file")
	if err := os.Remove("drift"); err != nil {
		t.Fatal(err)
	}
}
