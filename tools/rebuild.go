package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Keep the installed toolchain and external Go caches. Never inherit the
// caller's Git repository, configuration, Make includes or command-line overrides.
func rebuildCommand(dir, name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	env := slices.DeleteFunc(cmd.Environ(), func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return strings.HasPrefix(key, "GIT_") || strings.HasPrefix(key, "MAKE") ||
			key == "MFLAGS" || key == "GNUMAKEFLAGS" || key == "OUT" || key == "IMAGES" || key == "APPROVED" ||
			key == "GH_TOKEN" || key == "GITHUB_TOKEN"
	})
	cmd.Env = append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_ALLOW_PROTOCOL=file", "GIT_NO_REPLACE_OBJECTS=1")
	cmd.Stderr = os.Stderr
	return cmd
}

func (b batch) verifyBuild() (err error) {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	// OUT's resolved parent is outside the checkout. Keep the repository and
	// rebuilt batch separate from one another and from the retained files.
	scratch, err := os.MkdirTemp(filepath.Dir(b.out), ".waitfor-verify-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(scratch)) }()
	repo, dist := filepath.Join(scratch, "repo"), filepath.Join(scratch, "dist")
	if err := os.Mkdir(repo, 0700); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"init", "-q", "--template="},
		{"fetch", "-q", "--no-tags", root, b.sha},
		{"checkout", "-q", "-b", "reviewed", "FETCH_HEAD"},
		{"config", "user.name", "github-actions[bot]"},
		{"config", "user.email", "41898282+github-actions[bot]@users.noreply.github.com"},
	} {
		if err := rebuildCommand(repo, "git", args...).Run(); err != nil {
			return fmt.Errorf("git %s for independent build: %w", args[0], err)
		}
	}
	// Multimod needs a branch and can skip preparation when tags exist.
	// Compare trees because an unchanged set still gets an empty commit.
	if err := rebuildCommand(repo, "multimod", "prerelease", "--module-set-names", "stable-v1").Run(); err != nil {
		return fmt.Errorf("multimod prerelease: %w", err)
	}
	if err := rebuildCommand(repo, "git", "diff", "--exit-code", b.sha, "prerelease_stable-v1_"+b.version).Run(); err != nil {
		return fmt.Errorf("multimod preparation differs from %s, review the changes before releasing: %w", b.sha, err)
	}
	head, err := rebuildCommand(repo, "git", "rev-parse", "HEAD").Output()
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(head)) != b.sha {
		return fmt.Errorf("independent checkout does not match %s", b.sha)
	}
	build := rebuildCommand(repo, "make", "release-artifacts", "OUT="+dist)
	build.Stdout = os.Stderr
	if err := build.Run(); err != nil {
		return fmt.Errorf("independent build of %s: %w", b.sha, err)
	}
	if err := b.compareBuild(dist); err != nil {
		return err
	}

	return b.revalidate()
}

// Recheck the entire retained batch and caller after a build or image assembly.
func (b batch) revalidate() error {
	current := b
	if err := current.inspectAssets(); err != nil {
		return err
	}
	if !slices.Equal(current.assets, b.assets) {
		return errors.New("retained batch changed during verification")
	}
	sha, err := cleanCommit()
	if err != nil {
		return err
	}
	if sha != b.sha {
		return errors.New("HEAD changed during verification")
	}
	return nil
}

func (b batch) compareBuild(dist string) error {
	// checksums.txt sorts first. Compare it last to name the actual archive.
	names := make([]string, 0, len(b.assets))
	for _, a := range b.assets[1:] {
		names = append(names, a.name)
	}
	if _, _, err := inspect(dist, names, true); err != nil {
		return fmt.Errorf("independent batch: %w", err)
	}
	for _, name := range append(names, "checksums.txt") {
		want, err := os.ReadFile(filepath.Join(dist, name))
		if err != nil {
			return err
		}
		got, err := os.ReadFile(filepath.Join(b.out, name))
		if err != nil {
			return err
		}
		if !bytes.Equal(got, want) {
			return fmt.Errorf("%s differs from the independent build of %s", name, b.sha)
		}
	}
	return nil
}
