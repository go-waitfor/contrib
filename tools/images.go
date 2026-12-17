package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/layout"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
	"github.com/google/go-containerregistry/pkg/v1/types"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

func imageDestination(out, path string) (string, error) {
	dest, err := destination("IMAGES", path)
	if err != nil {
		return "", err
	}
	// OUT already exists and dest does not, so dest cannot contain OUT.
	rel, err := filepath.Rel(out, dest)
	if err != nil {
		return "", err
	}
	if filepath.IsLocal(rel) {
		return "", errors.New("IMAGES must be outside OUT")
	}
	return dest, nil
}

func (b batch) images(path string) error {
	dest, err := imageDestination(b.out, path)
	if err != nil {
		return err
	}
	if err := b.checkSources("tools"); err != nil {
		return err
	}
	if err := b.verifyBuild(); err != nil {
		return fmt.Errorf("cannot verify release images: %w", err)
	}
	return b.assembleImages(path, dest)
}

func (b batch) assembleImages(path, dest string) (err error) {
	stage, err := os.MkdirTemp(filepath.Dir(dest), ".waitfor-images-")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(stage))
		}
	}()

	assets := make(map[string]asset, len(b.assets))
	for _, a := range b.assets {
		assets[a.name] = a
	}
	var summary strings.Builder
	for _, dir := range b.dirs {
		if err := b.writeImage(stage, dir, assets, &summary); err != nil {
			return fmt.Errorf("%s: %w", dir, err)
		}
	}
	if err := b.checkLayouts(stage); err != nil {
		return err
	}
	if err := b.revalidate(); err != nil {
		return err
	}
	if err := b.checkSources("tools"); err != nil {
		return err
	}
	current, err := imageDestination(b.out, path)
	if err != nil {
		return err
	}
	if current != dest {
		return errors.New("IMAGES changed during assembly")
	}
	if err := os.Rename(stage, dest); err != nil {
		return err
	}
	fmt.Print(summary.String())
	return nil
}

func (b batch) writeImage(stage, dir string, assets map[string]asset, summary *strings.Builder) error {
	archives, err := b.linuxArchives(dir, assets)
	if err != nil {
		return err
	}
	index, err := b.imageIndex(dir, archives)
	if err != nil {
		return err
	}
	name := filepath.Base(commandPath(dir))
	p, err := layout.Write(filepath.Join(stage, name), referenceIndex(index, b.version))
	if err != nil {
		return err
	}
	digest, err := index.Digest()
	if err != nil {
		return err
	}
	manifests, err := index.IndexManifest()
	if err != nil {
		return err
	}
	fmt.Fprintf(summary, "%s %s index %s\n", name, b.version, digest)
	for _, m := range manifests.Manifests {
		archive, _ := (target{m.Platform.OS, m.Platform.Architecture}).names(dir, b.version)
		a := assets[archive]
		hash := v1.Hash{Algorithm: "sha256", Hex: a.digest}
		data, err := p.Bytes(hash)
		if err != nil {
			return err
		}
		if describe(a.name, data) != a {
			return fmt.Errorf("layer differs from verified %s", a.name)
		}
		fmt.Fprintf(summary, "  %s/%s manifest %s layer %s\n", m.Platform.OS, m.Platform.Architecture, m.Digest, hash)
	}
	return nil
}

// Read each Linux archive once and keep only bytes that match the verified batch.
func (b batch) linuxArchives(dir string, assets map[string]asset) (map[target][]byte, error) {
	archives := make(map[target][]byte)
	for _, t := range targets {
		if t.os != "linux" {
			continue
		}
		name, _ := t.names(dir, b.version)
		a, ok := assets[name]
		if !ok {
			return nil, fmt.Errorf("missing verified archive %s", name)
		}
		data, err := os.ReadFile(filepath.Join(b.out, name))
		if err != nil {
			return nil, err
		}
		if describe(name, data) != a {
			return nil, fmt.Errorf("%s: archive changed since verification", name)
		}
		archives[t] = data
	}
	return archives, nil
}

// imageIndex is the only definition of a member's image. Both the local
// layout and the registry publisher derive the same bytes from the verified
// archives, approved revision, version and command name.
func (b batch) imageIndex(dir string, archives map[target][]byte) (v1.ImageIndex, error) {
	name := filepath.Base(commandPath(dir))
	labels := map[string]string{
		ocispec.AnnotationSource:   "https://github.com/" + repository,
		ocispec.AnnotationRevision: b.sha,
		ocispec.AnnotationVersion:  b.version,
	}
	var platforms []mutate.IndexAddendum
	for _, t := range targets {
		if t.os != "linux" {
			continue
		}
		data, ok := archives[t]
		if !ok {
			return nil, fmt.Errorf("missing %s/%s archive", t.os, t.arch)
		}
		img, err := platformImage(data, t, name, labels)
		if err != nil {
			archive, _ := t.names(dir, b.version)
			return nil, fmt.Errorf("%s: %w", archive, err)
		}
		platforms = append(platforms, mutate.IndexAddendum{
			Add:        img,
			Descriptor: v1.Descriptor{Platform: &v1.Platform{OS: t.os, Architecture: t.arch}},
		})
	}
	return mutate.AppendManifests(empty.Index, platforms...), nil
}

// Only the outer layout descriptor carries the local reference.
func referenceIndex(index v1.ImageIndex, version string) v1.ImageIndex {
	return mutate.AppendManifests(empty.Index, mutate.IndexAddendum{
		Add:        index,
		Descriptor: v1.Descriptor{Annotations: map[string]string{ocispec.AnnotationRefName: version}},
	})
}

func platformImage(data []byte, t target, name string, labels map[string]string) (v1.Image, error) {
	// The library opens the layer multiple times for the digest, DiffID and
	// layout. Give it the same checked bytes on every pass, never a live path.
	layer, err := tarball.LayerFromOpener(func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(data)), nil
	}, tarball.WithMediaType(types.OCILayer))
	if err != nil {
		return nil, err
	}
	stamp := v1.Time{Time: epoch}
	base, err := mutate.ConfigFile(empty.Image, &v1.ConfigFile{
		OS:           t.os,
		Architecture: t.arch,
		Created:      stamp,
		RootFS:       v1.RootFS{Type: "layers"},
		Config: v1.Config{
			Entrypoint: []string{"/" + name},
			User:       "65532:65532",
			WorkingDir: "/",
			Labels:     labels,
		},
	})
	if err != nil {
		return nil, err
	}
	base = mutate.MediaType(base, types.OCIManifestSchema1)
	base = mutate.ConfigMediaType(base, types.OCIConfigJSON)
	return mutate.Append(base, mutate.Addendum{Layer: layer, History: v1.History{Created: stamp}})
}
