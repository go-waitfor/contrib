package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"

	v1 "github.com/google/go-containerregistry/pkg/v1"
)

// imageSource names the retained release-images output, never a new path.
func imageSource(out, path string) (string, error) {
	src, err := outsideCheckout("IMAGES", path)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(src)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("IMAGES must be the existing release-images directory, not a symlink: %s", src)
	}
	for _, pair := range [][2]string{{out, src}, {src, out}} {
		rel, err := filepath.Rel(pair[0], pair[1])
		if err != nil {
			return "", err
		}
		if filepath.IsLocal(rel) {
			return "", errors.New("IMAGES and OUT must be separate directories")
		}
	}
	return src, nil
}

// publishImages pushes the retained layouts only after the reviewed GitHub
// Release is published and complete. It never writes to GitHub or locally.
func (b batch) publishImages(id int64, images string) error {
	r, err := b.complete(id)
	if err != nil {
		return fmt.Errorf("images require the complete reviewed GitHub Release %d: %w", id, err)
	}
	if r.Draft {
		return fmt.Errorf("release %d is still a draft, publish and verify it with release-publish first", id)
	}
	if err := b.checkSources("tools"); err != nil {
		return err
	}
	want, err := b.retainedImages(images)
	if err != nil {
		return err
	}
	// From here on only the verified in-memory bytes are used.
	if err := b.revalidate(); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return productionRegistry(os.Stderr).reconcile(ctx, want, os.Stdout)
}

// retainedImages derives each expected image from the signed archives and
// requires the retained layout to hold exactly those bytes and nothing else.
func (b batch) retainedImages(root string) ([]memberImage, error) {
	assets := make(map[string]asset, len(b.assets))
	for _, a := range b.assets {
		assets[a.name] = a
	}
	var want []string
	for _, dir := range b.dirs {
		want = append(want, "waitfor-"+dir)
	}
	if err := exactEntries(root, want, true); err != nil {
		return nil, fmt.Errorf("IMAGES must hold one layout per release member: %w", err)
	}
	var images []memberImage
	for _, dir := range b.dirs {
		archives, err := b.linuxArchives(dir, assets)
		if err != nil {
			return nil, err
		}
		img, err := b.expectedImage(dir, archives)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", dir, err)
		}
		if err := checkLayout(filepath.Join(root, "waitfor-"+dir), img); err != nil {
			return nil, fmt.Errorf("retained layout waitfor-%s: %w", dir, err)
		}
		images = append(images, img)
	}
	return images, nil
}

// exactEntries compares a directory listing with sorted names of the expected type.
func exactEntries(dir string, want []string, dirs bool) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var got []string
	for _, e := range entries {
		if e.IsDir() != dirs || (!dirs && !e.Type().IsRegular()) {
			return fmt.Errorf("unexpected entry %s", filepath.Join(dir, e.Name()))
		}
		got = append(got, e.Name())
	}
	want = slices.Sorted(slices.Values(want))
	want = slices.Compact(want)
	if !slices.Equal(got, want) {
		return fmt.Errorf("%s contains %v, expected %v", dir, got, want)
	}
	return nil
}

// Match go-containerregistry's layout.Write output, including indentation
// and the absence of a trailing newline. inspectLayout checks fresh output.
const layoutMarker = `{
    "imageLayoutVersion": "1.0.0"
}`

func checkLayout(path string, img memberImage) error {
	// One blobs directory and two regular files, each of the exact type.
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	var names []string
	for _, e := range entries {
		want := e.Name() == "blobs"
		if e.IsDir() != want || (!want && !e.Type().IsRegular()) {
			return fmt.Errorf("unexpected entry %s", e.Name())
		}
		names = append(names, e.Name())
	}
	if !slices.Equal(names, []string{"blobs", "index.json", "oci-layout"}) {
		return fmt.Errorf("contains %v, expected blobs, index.json and oci-layout", names)
	}
	if err := exactEntries(filepath.Join(path, "blobs"), []string{"sha256"}, true); err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(path, "oci-layout"))
	if err != nil {
		return err
	}
	if string(data) != layoutMarker {
		return errors.New("oci-layout differs from release-images output")
	}
	data, err = os.ReadFile(filepath.Join(path, "index.json"))
	if err != nil {
		return err
	}
	if !bytes.Equal(data, img.reference) {
		observed := "malformed index.json"
		if m, err := v1.ParseIndexManifest(bytes.NewReader(data)); err == nil && len(m.Manifests) == 1 {
			d := m.Manifests[0]
			observed = fmt.Sprintf("index %s for %q", d.Digest, d.Annotations["org.opencontainers.image.ref.name"])
		}
		return fmt.Errorf("references %s, expected index %s for %q derived from the signed archives",
			observed, img.index.digest, img.tag.TagStr())
	}
	blobs := map[string]blob{img.index.digest.Hex: img.index}
	for _, p := range img.platforms {
		for _, b := range []blob{p.manifest, p.config, p.layer} {
			blobs[b.digest.Hex] = b
		}
	}
	dir := filepath.Join(path, "blobs", "sha256")
	var hexes []string
	for hex := range blobs {
		hexes = append(hexes, hex)
	}
	if err := exactEntries(dir, hexes, false); err != nil {
		return err
	}
	for _, hex := range slices.Sorted(slices.Values(hexes)) {
		data, err := os.ReadFile(filepath.Join(dir, hex))
		if err != nil {
			return err
		}
		if !bytes.Equal(data, blobs[hex].data) {
			return fmt.Errorf("blob sha256:%s differs from the expected %s", hex, blobs[hex].media)
		}
	}
	return nil
}
