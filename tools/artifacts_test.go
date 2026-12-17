package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDestination(t *testing.T) {
	base := t.TempDir()
	repo := filepath.Join(base, "repo")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)
	link := filepath.Join(base, "link")
	if err := os.Symlink(repo, link); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(base, "dangling")
	if err := os.Symlink("absent", dangling); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", "relative", repo, repo + "/dist", link, link + "/dist", dangling} {
		if _, err := destination("OUT", path); err == nil {
			t.Fatalf("accepted OUT=%q", path)
		}
	}
	if _, err := destination("OUT", filepath.Join(base, "repo-dist")); err != nil {
		t.Fatal(err)
	}
}

func TestAttributionAtCommit(t *testing.T) {
	fixture(t)
	if err := os.Mkdir("alpha", 0700); err != nil {
		t.Fatal(err)
	}
	write(t, "alpha/LICENSE", "reviewed license\n")
	sha := commit(t, "reviewed attribution")
	write(t, "alpha/LICENSE", "later license\n")
	write(t, "alpha/NOTICE", "later notice\n")
	commit(t, "change attribution")

	docs, err := attribution(sha, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 1 || docs[0].name != "LICENSE" || string(docs[0].data) != "reviewed license\n" {
		t.Fatalf("unexpected attribution for %s: %v", sha, docs)
	}
}

func TestArtifactFailures(t *testing.T) {
	fixture(t)
	parent := t.TempDir()
	out := "OUT=" + filepath.Join(parent, "dist")
	rejectBatch := func(reason string, extra ...string) {
		t.Helper()
		reject(t, reason, append([]string{"make", "release-artifacts", out}, extra...)...)
		if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
			t.Fatalf("partial output or staging files: %v, %v", entries, err)
		}
	}
	metadata(t, "v1.0.0")
	rejectBatch("empty release")
	addModule(t, "alpha", "")
	rejectBatch("expected each integration once")
	metadata(t, "v1.0.0", "alpha")
	write(t, "alpha/.gitignore", "/LICENSE\n")
	commit(t, "missing license")
	rejectBatch("alpha/LICENSE")
	write(t, "alpha/LICENSE", "fixture license")
	equal(t, runCmd(t, "git", "status", "--porcelain"), "")
	rejectBatch("alpha/LICENSE")
	runCmd(t, "git", "add", "-f", "alpha/LICENSE")
	if err := os.Symlink("LICENSE", "alpha/NOTICE"); err != nil {
		t.Fatal(err)
	}
	commit(t, "symlinked notice")
	rejectBatch("alpha/NOTICE must be a regular file")
	if err := os.Remove("alpha/NOTICE"); err != nil {
		t.Fatal(err)
	}
	commit(t, "valid release")
	rejectBatch("MODULE", "MODULE=alpha")
	rejectBatch("MODULE", "MODULE=unknown")
	saved := t.TempDir()
	sentinel := filepath.Join(saved, "sentinel")
	write(t, sentinel, "preserve me")
	reject(t, "already exists", "make", "release-artifacts", "OUT="+saved)
	equal(t, read(t, sentinel), "preserve me")

	const cmd = "alpha/cmd/waitfor-alpha"
	write(t, cmd+"/main.go", "package library\n")
	rejectBatch("clean checkout")
	commit(t, "wrong package")
	rejectBatch("expected package main at " + cmd)
	write(t, cmd+"/main.go", "package main\nfunc main() { panic(\"never execute\") }\n")
	// The first build succeeds. Only the second target fails to compile.
	write(t, cmd+"/bad_linux_arm64.go", "package main\nvar _ = undefinedOnArm64\n")
	commit(t, "break one target")
	rejectBatch(cmd + " (linux/arm64)")
	equal(t, runCmd(t, "git", "status", "--porcelain"), "")
}

func TestArtifactRelease(t *testing.T) {
	src, err := filepath.Abs("../fs")
	if err != nil {
		t.Fatal(err)
	}
	base := fixture(t)
	if err := os.CopyFS("fs", os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	// Observe the real target in every checkout, including private rebuilds.
	write(t, "Makefile", read(t, "Makefile")+`
ifneq ($(filter release-artifacts,$(MAKECMDGOALS)),)
$(file >>`+filepath.Join(base, "builds")+`,$(CURDIR))
endif
`)
	t.Run("filesystem images", func(t *testing.T) {
		metadata(t, "v1.0.0", "fs")
		sha := commit(t, "single member")
		out := filepath.Join(base, "single")
		runCmd(t, "make", "release-artifacts", "OUT="+out)
		fakeGitHub(t, base)
		checkImages(t, base, out, sha, "v1.0.0", map[string][]string{"fs": {"LICENSE"}}, filepath.Join(t.TempDir(), "local images"))
	})
	for _, dir := range []string{"alpha", "bravo"} {
		addModule(t, dir, "")
		write(t, dir+"/LICENSE", dir+" license\n")
	}
	write(t, "alpha/NOTICE", "original authors\n")
	write(t, "alpha/NOTICE.txt", "modifications\n")
	write(t, "bravo/NOTICES.out", "committed attribution\n")
	runCmd(t, "git", "add", "-f", "bravo/NOTICES.out")
	const version = "v1.23.4"
	metadata(t, version, "fs", "bravo", "alpha")
	sha := commit(t, "unpublished release")
	refs := runCmd(t, "git", "show-ref")
	preview := runCmd(t, "make", "-s", "release-check")
	equal(t, runCmd(t, "git", "tag"), "")
	t.Run("ignored sources", func(t *testing.T) {
		ignoredSources(t, base, sha)
	})
	first, second := filepath.Join(base, "with spaces", "first batch"), filepath.Join(base, "second")
	if err := os.Mkdir(filepath.Dir(first), 0700); err != nil {
		t.Fatal(err)
	}
	build := func(t *testing.T, out string) {
		t.Helper()
		result := runCmd(t, "make", "release-artifacts", "OUT="+out)
		if !strings.HasSuffix(result, "version "+version+"\ncommit "+sha+"\ntoolchain "+runtime.Version()+"\narchives 18") {
			t.Fatalf("unexpected summary:\n%s", result)
		}
	}
	build(t, first)
	// The same ignore rule matches a committed notice above and this local file.
	write(t, "fs/NOTICE.out", "local output must stay out of the release\n")
	equal(t, runCmd(t, "git", "status", "--porcelain"), "")
	t.Run("ambient settings", func(t *testing.T) {
		t.Setenv("GOFLAGS", "-tags=developer")
		t.Setenv("GOAMD64", "v3")
		t.Setenv("GOARM64", "v8.2")
		t.Setenv("GOOS", "windows")
		t.Setenv("GOARCH", "arm64")
		build(t, second)
	})
	equal(t, runCmd(t, "make", "-s", "release-check"), preview)
	equal(t, runCmd(t, "git", "show-ref"), refs)
	equal(t, runCmd(t, "git", "status", "--porcelain"), "")

	var names []string
	attributionFiles := map[string][]string{
		"alpha": {"LICENSE", "NOTICE", "NOTICE.txt"},
		"bravo": {"LICENSE", "NOTICES.out"},
		"fs":    {"LICENSE"},
	}
	for dir, docs := range attributionFiles {
		for _, system := range []string{"linux", "darwin", "windows"} {
			ext := ".tar.gz"
			if system == "windows" {
				ext = ".zip"
			}
			for _, arch := range []string{"amd64", "arm64"} {
				name := "waitfor-" + dir + "_1.23.4_" + system + "_" + arch + ext
				inspectArchive(t, filepath.Join(second, name), dir, system, arch, docs)
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	var sums strings.Builder
	for _, name := range names {
		data := []byte(read(t, filepath.Join(first, name)))
		fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256(data), name)
		t.Logf("%s: %d bytes", name, len(data))
	}
	equal(t, read(t, filepath.Join(first, "checksums.txt")), sums.String())
	names = append([]string{"checksums.txt"}, names...)
	for _, dir := range []string{first, second} {
		files, err := os.ReadDir(dir)
		if err != nil || len(files) != len(names) {
			t.Fatalf("%s: unexpected batch: %v, %v", dir, files, err)
		}
		for i, f := range files {
			equal(t, f.Name(), names[i])
			if dir == second && read(t, filepath.Join(first, f.Name())) != read(t, filepath.Join(second, f.Name())) {
				t.Fatalf("%s differs across builds", f.Name())
			}
		}
	}
	// Keep the previews for exact layout and substitution checks.
	images := filepath.Join(base, "local images")
	t.Run("images", func(t *testing.T) {
		fakeGitHub(t, base)
		imageFailures(t, base, first, sha)
		t.Setenv("GOFLAGS", "-tags=developer")
		t.Setenv("GOOS", "windows")
		t.Setenv("GOARCH", "arm64")
		t.Setenv("GOAMD64", "v3")
		t.Setenv("GOARM64", "v8.2")
		checkImages(t, base, first, sha, version, attributionFiles, images)
	})
	equal(t, runCmd(t, "make", "-s", "release-check"), preview)
	equal(t, runCmd(t, "git", "show-ref"), refs)
	runCmd(t, "diff", "-r", first, second)
	t.Run("preview", func(t *testing.T) {
		previewFixture(t, base, first, second, images, sha, names)
	})
	t.Run("corruption", func(t *testing.T) {
		t.Chdir(second)
		runCmd(t, "sha256sum", "-c", "checksums.txt")
		write(t, names[1], "corrupt")
		reject(t, names[1]+": FAILED", "sha256sum", "-c", "checksums.txt")
	})
	t.Run("native", func(t *testing.T) {
		if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
			t.Skip("native Linux amd64 smoke test")
		}
		smoke(t, base, first, version)
	})
}

func ignoredSources(t *testing.T, base, sha string) {
	// Leave the main fixture pristine for the same-commit build and native smoke test.
	repo := filepath.Join(base, "ignored inputs")
	runCmd(t, "git", "clone", "-q", "--no-local", ".", repo)
	t.Chdir(repo)
	equal(t, runCmd(t, "git", "rev-parse", "HEAD"), sha)
	preview := runCmd(t, "make", "-s", "release-check")
	for path, source := range map[string]string{
		"fs/cmd/waitfor-fs/local.go": "package main\nfunc init() { releaseVersion = \"ignored-input\" }\n",
		"fs/local.go":                "package fs\nvar _ = undefinedIgnoredSource\n",
		"tools/local.go":             "package main\nfunc init() { panic(\"ran ignored tooling\") }\n",
	} {
		t.Run(path, func(t *testing.T) {
			write(t, ".git/info/exclude", "/"+path+"\n")
			write(t, path, source)
			defer func() {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}()
			targets := []string{"release-artifacts", "release-prepare", "release-publish", "release-publish-images"}
			want := "unexpected Go source " + path + ", use a fresh checkout"
			if path == "tools/local.go" {
				targets = append(targets, "release-plan", "release-images", "release-resolve")
				want = "Unexpected Go source, use a fresh checkout:\n" + path
			} else {
				equal(t, runCmd(t, "make", "-s", "release-check"), preview)
			}
			for _, mode := range []string{"default", "GIT_GLOB_PATHSPECS", "GIT_LITERAL_PATHSPECS", "GIT_NOGLOB_PATHSPECS"} {
				for _, target := range targets {
					t.Run(mode+"/"+target, func(t *testing.T) {
						equal(t, runCmd(t, "git", "status", "--porcelain"), "")
						rejectIgnoredSource(t, target, mode, want)
						equal(t, read(t, path), source)
					})
				}
			}
		})
	}
}

func rejectIgnoredSource(t *testing.T, target, mode, want string) {
	t.Helper()
	parent := t.TempDir()
	cmd := exec.Command("make", "-s", target, "OUT="+filepath.Join(parent, "dist"))
	if mode != "default" {
		cmd.Env = append(cmd.Environ(), mode+"=1")
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	if err == nil || len(stdout) != 0 || !strings.Contains(stderr.String(), want) {
		t.Errorf("expected %q and empty stdout, got %v\nstdout %q\nstderr %s", want, err, stdout, &stderr)
	}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
		t.Errorf("partial output or staging files: %v, %v", entries, err)
	}
}

func smoke(t *testing.T, base, dist, version string) {
	t.Helper()
	bin := filepath.Join(base, "waitfor-fs")
	runCmd(t, "tar", "-xzf", filepath.Join(dist, "waitfor-fs_1.23.4_linux_amd64.tar.gz"), "-C", base)
	check := func(code int, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || (code == 0) != (stderr.Len() == 0) {
			t.Fatalf("%v: %v, stdout %q, stderr %q", args, err, stdout.String(), stderr.String())
		}
		return stdout.String()
	}
	equal(t, check(0, "--version"), "waitfor-fs "+version+"\n")
	if !strings.Contains(check(0, "--help"), "Usage: waitfor-fs") {
		t.Fatal("missing usage")
	}
	equal(t, check(0, "--attempts", "1", "fs/LICENSE"), "")
	equal(t, check(1, "--attempts", "1", "missing"), "")
	equal(t, check(2), "")

	// No injection. Install from a fixture-only tag after the pre-tag checks.
	const installed = "v1.23.5"
	runCmd(t, "git", "tag", "fs/"+installed)
	localModules(t, base, filepath.Join(base, "repo"))
	t.Setenv("GOBIN", filepath.Join(base, "bin"))
	t.Chdir(base)
	runCmd(t, "go", "install", prefix+"fs/cmd/waitfor-fs@"+installed)
	equal(t, runCmd(t, filepath.Join(base, "bin", "waitfor-fs"), "--version"), "waitfor-fs "+installed)
}
