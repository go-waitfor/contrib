package main

import (
	"crypto/sha256"
	"debug/buildinfo"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

type target struct{ os, arch string }

var targets = []target{
	{"linux", "amd64"}, {"linux", "arm64"},
	{"darwin", "amd64"}, {"darwin", "arm64"},
	{"windows", "amd64"}, {"windows", "arm64"},
}

func (t target) names(dir, version string) (archive, executable string) {
	name := filepath.Base(commandPath(dir))
	executable, ext := name, ".tar.gz"
	if t.os == "windows" {
		executable, ext = name+".exe", ".zip"
	}
	return fmt.Sprintf("%s_%s_%s_%s%s", name, strings.TrimPrefix(version, "v"), t.os, t.arch, ext), executable
}

// Resolve the parent, never the destination itself. Even a dangling link is taken.
func destination(out string) (string, error) {
	if !filepath.IsAbs(out) {
		return "", errors.New("OUT must be an absolute path to a new directory")
	}
	parent, name := filepath.Split(strings.TrimRight(out, string(filepath.Separator)))
	if name == "" || name == "." || name == ".." {
		return "", errors.New("OUT must name a new directory")
	}
	parent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", err
	}
	root, err := os.Getwd()
	if err != nil {
		return "", err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, parent)
	if err != nil {
		return "", err
	}
	if filepath.IsLocal(rel) {
		return "", errors.New("OUT must be outside the checkout")
	}
	out = filepath.Join(parent, name)
	if _, err := os.Lstat(out); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			return "", fmt.Errorf("OUT already exists: %s", out)
		}
		return "", err
	}
	return out, nil
}

func (r release) artifacts(out string) (err error) {
	out, err = destination(out)
	if err != nil {
		return err
	}
	for _, dir := range r.dirs {
		if err := checkCommand(dir); err != nil {
			return err
		}
	}
	stage, err := os.MkdirTemp(filepath.Dir(out), ".waitfor-")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(stage))
		}
	}()

	var archives []string
	for _, dir := range r.dirs {
		docs, err := attribution(r.sha, dir)
		if err != nil {
			return err
		}
		for _, t := range targets {
			name, exe := t.names(dir, r.version)
			if err := t.build(dir, r.version, stage, name, exe, docs); err != nil {
				return fmt.Errorf("%s/%s (%s/%s): %w", dir, commandPath(dir), t.os, t.arch, err)
			}
			archives = append(archives, name)
		}
	}
	if err := checksums(stage, archives); err != nil {
		return err
	}
	sha, err := cleanCommit()
	if err != nil {
		return err
	}
	if sha != r.sha {
		return errors.New("HEAD changed during the build")
	}
	if _, err := destination(out); err != nil {
		return err
	}
	// A sibling directory rename publishes the whole set in one operation.
	if err := os.Rename(stage, out); err != nil {
		return err
	}
	fmt.Printf("version %s\ncommit %s\ntoolchain %s\narchives %d\n", r.version, r.sha, runtime.Version(), len(archives))
	return nil
}

func (t target) build(dir, version, stage, name, exe string, docs []entry) error {
	bin := filepath.Join(stage, exe)
	cmd := exec.Command("go", "-C", dir, "build", "-mod=readonly", "-trimpath", "-buildvcs=false",
		"-ldflags=-s -w -X main.releaseVersion="+version, "-o", bin, "./"+commandPath(dir))
	cmd.Env = append(os.Environ(), "GOOS="+t.os, "GOARCH="+t.arch)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	// Build constraints can select a different package on another target.
	// A successful go build alone could have produced a library archive.
	info, err := buildinfo.ReadFile(bin)
	if err != nil {
		return err
	}
	if info.Path != prefix+dir+"/"+commandPath(dir) || info.Main.Path != prefix+dir {
		return fmt.Errorf("unexpected executable %s from %s", info.Path, info.Main.Path)
	}
	settings := make(map[string]string)
	for _, s := range info.Settings {
		settings[s.Key] = s.Value
	}
	if settings["GOOS"] != t.os || settings["GOARCH"] != t.arch || settings["CGO_ENABLED"] != "0" {
		return fmt.Errorf("unexpected build settings: %s/%s CGO_ENABLED=%s", settings["GOOS"], settings["GOARCH"], settings["CGO_ENABLED"])
	}
	data, err := os.ReadFile(bin)
	if err != nil {
		return err
	}
	if err := os.Remove(bin); err != nil {
		return err
	}
	files := append([]entry{{exe, 0755, data}}, docs...)
	return writeArchive(filepath.Join(stage, name), files)
}

// Hash only closed, compressed archives. Reject missing, extra or duplicate names.
func checksums(stage string, archives []string) error {
	files, err := os.ReadDir(stage)
	if err != nil {
		return err
	}
	slices.Sort(archives)
	if len(files) != len(archives) || len(archives) == 0 {
		return fmt.Errorf("incomplete batch: got %d files, expected %d archives", len(files), len(archives))
	}
	var sums strings.Builder
	for i, name := range archives {
		if files[i].Name() != name || !files[i].Type().IsRegular() {
			return fmt.Errorf("expected archive %s, found %s", name, files[i].Name())
		}
		data, err := os.ReadFile(filepath.Join(stage, name))
		if err != nil {
			return err
		}
		fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256(data), name)
	}
	return os.WriteFile(filepath.Join(stage, "checksums.txt"), []byte(sums.String()), 0644)
}
