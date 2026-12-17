package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func commit(t *testing.T, msg string) string {
	t.Helper()
	runCmd(t, "git", "add", ".")
	runCmd(t, "git", "commit", "-qm", msg)
	return runCmd(t, "git", "rev-parse", "HEAD")
}

func TestRelease(t *testing.T) {
	base := fixture(t)
	populate(t)
	runCmd(t, "git", "config", "tag.gpgSign", "true")
	fakeGitHub(t, base)
	remote := filepath.Join(base, "origin.git")
	runCmd(t, "git", "init", "--bare", "-q", remote)
	runCmd(t, "git", "remote", "add", "origin", remote)

	first := commit(t, "review v1.0.0")
	rehearse(t, remote, "v1.0.0", first)
	write(t, "alpha/sample.go", strings.Replace(read(t, "alpha/sample.go"),
		"return len", "\nif r == nil { return 0 }\nreturn len", 1))
	runCmd(t, "gofmt", "-w", "alpha/sample.go")
	metadata(t, "v1.0.1", members...)
	reject(t, "clean checkout", "make", "release-check")
	second := commit(t, "handle nil runner in alpha and review v1.0.1")
	refs := rehearse(t, remote, "v1.0.1", second)
	equal(t, runCmd(t, "git", "-C", remote, "tag", "-l"), runCmd(t, "git", "tag", "-l"))

	atomicConflict(t, base, first, refs)
	testConsumer(t, base, remote)
}

func atomicConflict(t *testing.T, base, first string, refs []string) {
	t.Helper()
	// Simulate another publisher winning a race after the preflight.
	conflict := filepath.Join(base, "conflict.git")
	runCmd(t, "git", "init", "--bare", "-q", conflict)
	runCmd(t, "git", "push", conflict, first+":"+refs[0])
	before := runCmd(t, "git", "ls-remote", "--tags", conflict)
	reject(t, "rejected", append([]string{"git", "push", "--atomic", conflict}, refs...)...)
	equal(t, runCmd(t, "git", "ls-remote", "--tags", conflict), before)
	t.Log("atomic push rejected, conflicting remote unchanged")
}

func TestConflictingTags(t *testing.T) {
	base := fixture(t)
	service := fakeGitHub(t, base)
	old := commit(t, "earlier revision")
	write(t, "change", "reviewed")
	b := (release{[]string{"fs"}, "v1.2.3", commit(t, "review")}).batch("")
	b.assets = []asset{describe("checksums.txt", []byte("reviewed\n"))}
	t.Setenv("GIT_COMMITTER_NAME", "Fixture")
	t.Setenv("GIT_COMMITTER_EMAIL", "fixture@example.org")
	for _, tc := range []struct{ name, reason string }{
		{"partial set", "annotated tag"},
		{"local only", "differs from local"},
		{"remote only", "annotated tag"},
		{"different object", "differs from local"},
		{"lightweight", "annotated tag"},
		{"wrong commit", "annotated tag"},
		{"alias", "name itself"},
		{"nested", "point directly"},
		{"wrong digest", "annotation mismatch"},
		{"extra text", "annotation mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, remote := t.TempDir(), t.TempDir()
			runCmd(t, "git", "clone", "-q", ".", repo)
			runCmd(t, "git", "clone", "-q", "--bare", ".", remote)
			t.Chdir(repo)
			runCmd(t, "git", "remote", "set-url", "origin", remote)
			mod, batch := strings.TrimPrefix(b.refs[0], "refs/tags/"), b.tag
			tag := func(dir, name, target, msg string) {
				runCmd(t, "git", "-C", dir, "tag", "-a", "--no-sign", "-m", msg, name, target)
			}
			tag(".", mod, b.sha, b.tagMessage(b.refs[0]))
			push := b.refs
			switch tc.name {
			case "partial set":
				push = b.refs[:1]
			case "remote only":
				tag(remote, batch, b.sha, b.message())
				push = b.refs[:1]
			case "different object":
				tag(".", batch, b.sha, b.message())
				t.Setenv("GIT_COMMITTER_NAME", "Other")
				tag(remote, batch, b.sha, b.message())
				push = b.refs[:1]
			case "local only":
				tag(".", batch, b.sha, b.message())
				push = nil
			case "lightweight":
				runCmd(t, "git", "tag", "--no-sign", batch, b.sha)
			case "wrong commit":
				tag(".", batch, old, b.message())
			case "alias":
				tag(".", "other", b.sha, b.message())
				runCmd(t, "git", "update-ref", b.refs[1], "refs/tags/other")
			case "nested":
				tag(".", batch, b.refs[0], b.message())
			case "wrong digest":
				tag(".", batch, b.sha, "checksums.txt SHA256 "+strings.Repeat("0", 64))
			case "extra text":
				tag(".", batch, b.sha, b.message()+"\n\nmore")
			}
			if len(push) > 0 {
				runCmd(t, append([]string{"git", "push", "origin"}, push...)...)
			}
			before := runCmd(t, "git", "ls-remote", "origin")
			if err := b.pushTags(); err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("expected %q, got %v", tc.reason, err)
			}
			equal(t, runCmd(t, "git", "ls-remote", "origin"), before)
			equal(t, read(t, service), "{}")
		})
	}
}

func rehearse(t *testing.T, remote, version, sha string) []string {
	t.Helper()
	var refs, tags []string
	for _, m := range members {
		tags = append(tags, m+"/"+version)
		refs = append(refs, "refs/tags/"+m+"/"+version)
	}
	runCmd(t, "multimod", "verify")
	before := runCmd(t, "git", "show-ref")
	remoteBefore := runCmd(t, "git", "ls-remote", remote)
	for range 2 {
		out := runCmd(t, "make", "release-check")
		want := "version " + version + "\ncommit " + sha + "\ntag " + strings.Join(tags, "\ntag ")
		if !strings.HasSuffix(out, want) {
			t.Fatalf("incorrect release preview:\n%s", out)
		}
	}
	equal(t, runCmd(t, "git", "show-ref"), before)
	equal(t, runCmd(t, "git", "ls-remote", remote), remoteBefore)
	equal(t, runCmd(t, "git", "status", "--porcelain"), "")

	runCmd(t, "multimod", "prerelease", "--module-set-names", "stable-v1")
	// Independent modules give Multimod nothing to rewrite. Never tag its empty commit.
	equal(t, runCmd(t, "git", "rev-parse", "prerelease_stable-v1_"+version+"^{tree}"),
		runCmd(t, "git", "rev-parse", sha+"^{tree}"))
	equal(t, runCmd(t, "git", "rev-parse", "HEAD"), sha)
	equal(t, runCmd(t, append([]string{"git", "ls-remote", remote}, refs...)...), "")
	b := (release{members, version, sha}).batch(filepath.Join(t.TempDir(), "out"))
	if err := os.Mkdir(b.out, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range b.archives() {
		write(t, filepath.Join(b.out, name), name)
	}
	if err := checksums(b.out, b.archives()); err != nil {
		t.Fatal(err)
	}
	if err := b.inspectAssets(); err != nil {
		t.Fatal(err)
	}
	if err := b.pushTags(); err != nil {
		t.Fatal(err)
	}
	equal(t, runCmd(t, "git", "tag", "-l", "*/"+version), strings.Join(tags, "\n"))
	refs = b.refs
	for _, ref := range refs {
		for _, suffix := range []string{"", "^{}"} {
			equal(t, runCmd(t, "git", "-C", remote, "rev-parse", ref+suffix),
				runCmd(t, "git", "rev-parse", ref+suffix))
		}
	}
	t.Logf("verified annotated tags at %s: %v", sha, tags)
	return refs
}

func localModules(t *testing.T, base, remote string) {
	t.Helper()
	// Go knows GitHub's repository boundary. Redirect that one origin to the
	// local repo using only the fixture's temporary global Git config.
	runCmd(t, "git", "config", "--file", os.Getenv("GIT_CONFIG_GLOBAL"), "url.file://"+remote+".insteadOf", "https://github.com/go-waitfor/contrib")
	t.Setenv("GOMODCACHE", filepath.Join(base, "consumer-cache"))
	t.Setenv("GOFLAGS", "-modcacherw") // let TempDir clean up the fresh module cache
	t.Setenv("GONOPROXY", prefix+"*")
	t.Setenv("GONOSUMDB", prefix+"*")
}

func testConsumer(t *testing.T, base, remote string) {
	localModules(t, base, remote)
	consumer := filepath.Join(base, "consumer")
	if err := os.Mkdir(consumer, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(consumer)
	runCmd(t, "git", "init", "-q", "-b", "main")
	write(t, "go.mod", "module example.org/consumer\n\ngo 1.26.0\n\nrequire "+prefix+"alpha v1.0.1\n")
	write(t, "main.go", "package main\nimport \""+prefix+"alpha\"\nfunc main() { alpha.Count(nil) }\n")
	runCmd(t, "go", "mod", "tidy")
	runCmd(t, "go", "build", "-mod=readonly", "./...")
	runCmd(t, "./consumer")
	if deps := runCmd(t, "go", "list", "-deps", "-mod=readonly", "."); strings.Contains(deps, prefix+"alpha/cmd/") {
		t.Fatalf("library consumer includes a command:\n%s", deps)
	}
	graph := runCmd(t, "go", "list", "-m", "all")
	if !slices.Contains(strings.Split(graph, "\n"), prefix+"alpha v1.0.1") ||
		strings.Count(graph, prefix) != 1 || strings.Contains(graph, "github.com/google/uuid") || strings.Contains(graph, "=>") {
		t.Fatalf("unexpected consumer graph:\n%s", graph)
	}
	t.Logf("isolated consumer graph:\n%s", graph)
}
