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

func signingKey(t *testing.T, base string) {
	t.Helper()
	key := filepath.Join(base, "sign")
	runCmd(t, "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key)
	write(t, key+".allowed", "fixture@example.org "+read(t, key+".pub"))
	runCmd(t, "git", "config", "gpg.format", "ssh")
	runCmd(t, "git", "config", "user.signingkey", key)
	runCmd(t, "git", "config", "gpg.ssh.allowedSignersFile", key+".allowed")
}

func TestRelease(t *testing.T) {
	base := fixture(t)
	populate(t)
	signingKey(t, base)
	remote := filepath.Join(base, "origin.git")
	runCmd(t, "git", "init", "--bare", "-q", remote)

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
	runCmd(t, "multimod", "tag", "--module-set-name", "stable-v1", "--commit-hash", sha, "--print-tags")
	equal(t, runCmd(t, "git", "tag", "-l", "*/"+version), strings.Join(tags, "\n"))
	for _, ref := range refs {
		runCmd(t, "git", "verify-tag", ref)
		equal(t, runCmd(t, "git", "rev-parse", ref+"^{}"), sha)
	}
	runCmd(t, append([]string{"git", "push", "--atomic", remote}, refs...)...)
	for _, ref := range refs {
		for _, suffix := range []string{"", "^{}"} {
			equal(t, runCmd(t, "git", "-C", remote, "rev-parse", ref+suffix),
				runCmd(t, "git", "rev-parse", ref+suffix))
		}
	}
	t.Logf("verified signed tags at %s: %v", sha, tags)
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
