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
func outsideCheckout(key, out string) (string, error) {
	if !filepath.IsAbs(out) {
		return "", fmt.Errorf("%s must be an absolute directory path", key)
	}
	parent, name := filepath.Split(strings.TrimRight(out, string(filepath.Separator)))
	if name == "" || name == "." || name == ".." {
		return "", fmt.Errorf("%s must name a directory", key)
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
	rel, err := filepath.Rel(root, filepath.Join(parent, name))
	if err != nil {
		return "", err
	}
	if filepath.IsLocal(rel) {
		return "", fmt.Errorf("%s must be outside the checkout", key)
	}
	return filepath.Join(parent, name), nil
}

func destination(key, out string) (string, error) {
	out, err := outsideCheckout(key, out)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(out); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			return "", fmt.Errorf("%s already exists: %s", key, out)
		}
		return "", err
	}
	return out, nil
}

// Without --exclude-standard, --others includes ignored files. Git's default
// pathspec matches across slashes, including packages imported by the command.
func (r release) checkSources(extra ...string) error {
	args := []string{"ls-files", "--others", "-z", "--"}
	for _, dir := range slices.Concat(r.dirs, extra) {
		args = append(args, dir+"/*.go")
	}
	out, err := exec.Command("git", args...).Output()
	if err != nil {
		return fmt.Errorf("checking release sources: %w", err)
	}
	if len(out) != 0 {
		path, _, _ := strings.Cut(string(out), "\x00")
		return fmt.Errorf("unexpected Go source %s, use a fresh checkout", path)
	}
	return nil
}

func (r release) artifacts(out string) (err error) {
	out, err = destination("OUT", out)
	if err != nil {
		return err
	}
	if err := r.checkSources(); err != nil {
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
	if err := r.checkSources(); err != nil {
		return err
	}
	if _, err := destination("OUT", out); err != nil {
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

type asset struct {
	name   string
	size   int64
	digest string
}

func describe(name string, data []byte) asset {
	return asset{name, int64(len(data)), fmt.Sprintf("%x", sha256.Sum256(data))}
}

// Both building and verifying use exactly the same sorted names and bytes.
func inspect(dir string, archives []string, withSums bool) ([]asset, string, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, "", err
	}
	names := slices.Clone(archives)
	if withSums {
		names = append(names, "checksums.txt")
	}
	slices.Sort(names)
	if len(archives) == 0 {
		return nil, "", errors.New("empty batch")
	}
	var supplied string
	var sums strings.Builder
	var assets []asset
	for i, name := range names {
		if i > 0 && name == names[i-1] {
			return nil, "", fmt.Errorf("duplicate asset %s", name)
		}
		if i == len(files) || files[i].Name() > name {
			return nil, "", fmt.Errorf("missing asset %s", name)
		}
		if files[i].Name() != name {
			return nil, "", fmt.Errorf("unexpected asset %s", files[i].Name())
		}
		if !files[i].Type().IsRegular() {
			return nil, "", fmt.Errorf("%s must be a regular file", name)
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, "", err
		}
		a := describe(name, data)
		assets = append(assets, a)
		if name == "checksums.txt" {
			supplied = string(data)
		} else {
			fmt.Fprintf(&sums, "%s  %s\n", a.digest, name)
		}
	}
	if len(files) > len(names) {
		return nil, "", fmt.Errorf("unexpected asset %s", files[len(names)].Name())
	}
	if withSums && supplied != sums.String() {
		return nil, "", errors.New("checksums.txt does not match the canonical archive checksums, restore the reviewed batch")
	}
	return assets, sums.String(), nil
}

func checksums(stage string, archives []string) error {
	_, sums, err := inspect(stage, archives, false)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(stage, "checksums.txt"), []byte(sums), 0644)
}
