package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runPlan(t *testing.T, base, out, sha, failure string) string {
	t.Helper()
	return runVerified(t, base, out, sha, failure, "release-plan")
}

// Every case here has a complete, internally consistent batch. Even the
// failures must reach the real release-artifacts target in another checkout.
func runVerified(t *testing.T, base, out, sha, failure string, args ...string) string {
	t.Helper()
	check := exec.Command("sha256sum", "-c", "checksums.txt")
	check.Dir = out
	if data, err := check.CombinedOutput(); err != nil {
		t.Fatalf("invalid fixture: %v\n%s", err, data)
	}
	snapshot := filepath.Join(t.TempDir(), "snapshot")
	runCmd(t, "cp", "-R", out, snapshot)
	log := filepath.Join(base, "builds")
	before := read(t, log)
	repo := filepath.Join(base, "repo")
	include := filepath.Join(base, "caller.mk")
	write(t, include, "ifeq ($(MAKECMDGOALS),release-artifacts)\n$(error inherited caller makefile)\nendif\n")
	cmd := exec.Command("make", append([]string{"-s", "APPROVED=" + sha, "OUT=" + out}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_DIR="+filepath.Join(repo, ".git"), "GIT_WORK_TREE="+repo, "MAKEFILES="+include)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	index := read(t, ".git/index")
	stdout, err := cmd.Output()
	if failure == "" {
		if err != nil {
			t.Fatalf("%s: %v\n%s", args[0], err, &stderr)
		}
	} else if err == nil || len(stdout) != 0 || !strings.Contains(stderr.String(), failure) {
		t.Fatalf("expected %q and empty stdout, got %v\nstdout %q\nstderr %s", failure, err, stdout, &stderr)
	}
	dir := strings.TrimSpace(strings.TrimPrefix(read(t, log), before))
	if dir == "" || strings.Contains(dir, "\n") || filepath.Dir(filepath.Dir(dir)) != filepath.Dir(out) {
		t.Fatalf("expected one private rebuild beside OUT, got %q", dir)
	}
	if _, err := os.Lstat(filepath.Dir(dir)); !os.IsNotExist(err) {
		t.Fatalf("private build or partial destination left behind: %s", dir)
	}
	if read(t, ".git/index") != index {
		t.Fatalf("%s changed the caller's index", args[0])
	}
	equal(t, runCmd(t, "git", "rev-parse", "HEAD"), sha)
	equal(t, read(t, os.Getenv("FAKE_GH")), "{}")
	runCmd(t, "diff", "-r", snapshot, out)
	return string(stdout)
}

func planFailures(t *testing.T, base, out, sha string, names []string) {
	const archive = "waitfor-fs_1.23.4_linux_amd64.tar.gz"
	wrong := filepath.Join(base, "substituted")
	runCmd(t, "cp", "-R", out, wrong)
	builds := read(t, filepath.Join(base, "builds"))
	extra, file := filepath.Join(wrong, "extra"), filepath.Join(wrong, archive)
	write(t, extra, "unexpected")
	reject(t, "unexpected asset", "make", "release-plan", "OUT="+wrong)
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	reject(t, "missing asset", "make", "release-plan", "OUT="+wrong)
	if err := os.Symlink(filepath.Join(out, archive), file); err != nil {
		t.Fatal(err)
	}
	reject(t, "regular file", "make", "release-plan", "OUT="+wrong)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	runCmd(t, "cp", filepath.Join(wrong, strings.Replace(archive, "amd64", "arm64", 1)), file)
	reject(t, "canonical", "make", "release-plan", "OUT="+wrong)
	equal(t, read(t, filepath.Join(base, "builds")), builds)
	if err := os.Remove(filepath.Join(wrong, "checksums.txt")); err != nil {
		t.Fatal(err)
	}
	if err := checksums(wrong, names[1:]); err != nil {
		t.Fatal(err)
	}
	runPlan(t, base, wrong, sha, archive+" differs")
	parent := t.TempDir()
	runVerified(t, base, wrong, sha, archive+" differs", "release-images", "IMAGES="+filepath.Join(parent, "images"))
	assertEmpty(t, parent)

	// Commit different, valid code, build it, then restore the approved checkout.
	defer runCmd(t, "git", "switch", "--detach", sha)
	const stale = "package fs\n\nfunc Version() string {\n\treturn \"0.1.0\"\n}\n"
	write(t, "fs/version.go", stale)
	unprepared := commit(t, "leave a version change for Multimod")
	reject(t, "multimod preparation differs", "make", "release-plan", "APPROVED="+unprepared, "OUT="+out)
	equal(t, read(t, "fs/version.go"), stale)
	equal(t, runCmd(t, "git", "rev-parse", "HEAD"), unprepared)
	runCmd(t, "git", "switch", "--detach", sha)

	write(t, "fs/cmd/waitfor-fs/local.go", "package main\nfunc init() { releaseVersion = \"changed\" }\n")
	commit(t, "different source, same version")
	changed := filepath.Join(base, "different source")
	runCmd(t, "make", "release-artifacts", "OUT="+changed)
	runCmd(t, "git", "switch", "--detach", sha)
	runPlan(t, base, changed, sha, "waitfor-fs_1.23.4_darwin_amd64.tar.gz differs")

	write(t, "alpha/cmd/waitfor-alpha/bad_linux_arm64.go", "package main\nvar _ = undefinedOnArm64\n")
	broken := commit(t, "break second target of independent build")
	runPlan(t, base, out, broken, "undefinedOnArm64")
}
