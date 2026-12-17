package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func publishFixture(t *testing.T, base, out, other, images, sha string, names []string) {
	t.Helper()
	path := fakeGitHub(t, base)
	notes := filepath.Join(base, "notes.md")
	write(t, notes, "Reviewed changes\n")
	t.Setenv("APPROVED", sha)
	t.Setenv("OUT", out)
	t.Setenv("NOTES", notes)
	runCmd(t, "git", "switch", "--detach", sha)
	refs := []string{"refs/tags/alpha/v1.23.4", "refs/tags/bravo/v1.23.4", "refs/tags/fs/v1.23.4", "refs/tags/contrib-v1.23.4"}
	msg := fmt.Sprintf("checksums.txt SHA256 %x", sha256.Sum256([]byte(read(t, filepath.Join(out, "checksums.txt")))))
	before := runCmd(t, "git", "show-ref")
	// Locally ignored inputs must neither feed the rebuild nor be cleaned up by it.
	runCmd(t, "make", "workspace")
	work := read(t, "go.work")
	const local = "fs/cmd/waitfor-fs/local.go"
	const source = "package main\nfunc init() { releaseVersion = \"ignored-input\" }\n"
	write(t, ".git/info/exclude", "/"+local+"\n")
	write(t, local, source)
	plan := runPlan(t, base, out, sha, "")
	equal(t, read(t, "go.work"), work)
	equal(t, read(t, local), source)
	if err := os.Remove(local); err != nil {
		t.Fatal(err)
	}
	write(t, ".git/info/exclude", "")
	want := "version v1.23.4\ncommit " + sha + "\nbatch contrib-v1.23.4\ntitle Waitfor Contrib v1.23.4\n" + msg + "\nref " + strings.Join(refs, "\nref ") + "\nasset " + strings.Join(names, "\nasset ")
	equal(t, plan, want+"\n")
	t.Run("pre-signing failures", func(t *testing.T) {
		planFailures(t, base, out, sha, names)
	})
	equal(t, runCmd(t, "git", "show-ref"), before)
	equal(t, runCmd(t, "git", "status", "--porcelain"), "")
	runCmd(t, "diff", "-r", out, other)
	builds := filepath.Join(base, "builds")
	previous := read(t, builds)
	reject(t, "APPROVED", "make", "release-plan", "APPROVED="+sha[:10])
	reject(t, "MODULE", "make", "release-plan", "MODULE=alpha")
	equal(t, read(t, builds), previous)
	reject(t, "DRAFT_ID", "make", "release-publish")
	reject(t, "separately", "make", "release-draft", "release-publish", "DRAFT_ID=42")
	reject(t, "NOTES", "make", "release-draft", "NOTES="+filepath.Join(out, names[0]))
	equal(t, read(t, path), "{}")
	t.Logf("read-only pre-tag plan, zero GitHub calls\n%s", plan)

	signingKey(t, base)
	remote := filepath.Join(base, "release.git")
	runCmd(t, "git", "init", "-q", "--bare", remote)
	runCmd(t, "git", "remote", "add", "origin", "https://github.com/other/repo")
	reject(t, "expected origin", "make", "release-draft")
	runCmd(t, "git", "remote", "set-url", "origin", "https://github.com/go-waitfor/contrib")
	runCmd(t, "git", "config", "url.file://"+filepath.Join(base, "conflict.git")+".insteadOf", "https://github.com/go-waitfor/contrib")
	runCmd(t, "multimod", "tag", "--module-set-name", "stable-v1", "--commit-hash", sha, "--print-tags")
	const tag = "contrib-v1.23.4"
	runCmd(t, "git", "tag", "-s", tag, sha, "-m", msg)
	for _, ref := range refs {
		runCmd(t, "git", "verify-tag", ref)
		equal(t, runCmd(t, "git", "rev-parse", ref+"^{}"), sha)
	}
	atomicConflict(t, base, sha, refs)
	reject(t, "remote refs/tags", "make", "release-draft")
	runCmd(t, "git", "config", "--unset", "url.file://"+filepath.Join(base, "conflict.git")+".insteadOf")
	runCmd(t, "git", "config", "url.file://"+remote+".insteadOf", "https://github.com/go-waitfor/contrib")
	equal(t, read(t, builds), previous)
	equal(t, runPlan(t, base, out, sha, ""), plan)
	previous = read(t, builds)
	runCmd(t, append([]string{"git", "push", "--atomic", "--no-follow-tags", "origin"}, refs...)...)
	signed := runCmd(t, "git", "rev-parse", tag)
	runCmd(t, "git", "tag", "-f", "-a", tag, sha, "-m", msg)
	reject(t, "verify-tag", "make", "release-draft")
	runCmd(t, "git", "tag", "-f", "-s", tag, sha, "-m", msg, "-m", msg)
	reject(t, "signed checksum mismatch", "make", "release-draft")
	runCmd(t, "git", "tag", "-f", "-s", "alpha/v1.23.4", sha, "-m", "different signed object")
	runCmd(t, "git", "update-ref", refs[3], signed)
	reject(t, "remote refs/tags/alpha", "make", "release-draft")
	runCmd(t, "git", "update-ref", refs[0], runCmd(t, "git", "-C", remote, "rev-parse", refs[0]))
	t.Run("batch failures", func(t *testing.T) {
		t.Setenv("OUT", other)
		file := filepath.Join(other, names[1])
		extra := filepath.Join(other, "extra")
		write(t, extra, "extra")
		reject(t, "unexpected asset", "make", "release-draft")
		if err := os.Remove(extra); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
		reject(t, "missing asset", "make", "release-draft")
		if err := os.Symlink(filepath.Join(out, names[1]), file); err != nil {
			t.Fatal(err)
		}
		reject(t, "regular file", "make", "release-draft")
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
		write(t, file, "changed")
		reject(t, "canonical", "make", "release-draft")
		if err := os.Remove(filepath.Join(other, names[0])); err != nil {
			t.Fatal(err)
		}
		if err := checksums(other, names[1:]); err != nil {
			t.Fatal(err)
		}
		reject(t, "signed checksum mismatch", "make", "release-draft")
		runCmd(t, "cp", filepath.Join(out, names[1]), file)
		runCmd(t, "cp", filepath.Join(out, names[0]), other)
	})
	equal(t, read(t, path), "{}")
	if !t.Run("tagged consumer", func(t *testing.T) {
		t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(base, "consumer.gitconfig"))
		localModules(t, base, remote)
		t.Setenv("GOBIN", filepath.Join(base, "consumer-bin"))
		t.Chdir(base)
		runCmd(t, "go", "install", prefix+"fs/cmd/waitfor-fs@v1.23.4")
		equal(t, runCmd(t, filepath.Join(base, "consumer-bin", "waitfor-fs"), "--version"), "waitfor-fs v1.23.4")
	}) {
		return
	}
	exerciseGitHub(t, path, names)
	t.Run("registry", func(t *testing.T) {
		exerciseRegistry(t, base, images, names)
	})
	equal(t, read(t, builds), previous)
	runCmd(t, "diff", "-r", out, other)
	equal(t, runCmd(t, "git", "status", "--porcelain"), "")
}

func exerciseGitHub(t *testing.T, path string, names []string) {
	t.Helper()
	writes := func(want ...string) {
		t.Helper()
		got := loadService(t, path).Writes
		if !slices.Equal(got, want) {
			t.Fatalf("writes %v, want %v", got, want)
		}
	}
	reject(t, "expected reviewed ID", "make", "release-publish", "DRAFT_ID=42")
	writes()
	t.Setenv("LOSE_RESPONSE", "create")
	reject(t, "uncertain create", "make", "release-draft")
	writes("create")
	t.Setenv("LOSE_RESPONSE", names[2])
	reject(t, "uncertain upload", "make", "release-draft")
	writes("create", names[0], names[1], names[2])
	t.Setenv("LOSE_RESPONSE", "")
	draft := runCmd(t, "make", "release-draft")
	if !strings.Contains(draft, "draft ID 42 https://github.com/go-waitfor/contrib/releases/42 (19 verified assets)") {
		t.Fatal(draft)
	}
	expected := append([]string{"create"}, names...)
	writes(expected...)
	s := loadService(t, path)
	for _, text := range []string{"Reviewed changes", "v1.23.4", os.Getenv("APPROVED"), "waitfor-alpha", "waitfor-bravo", "waitfor-fs", "SHA-256", "--version"} {
		if !strings.Contains(s.Record.Body, text) {
			t.Fatal(s.Record.Body)
		}
	}
	for _, name := range names {
		if read(t, path+"."+name) != read(t, filepath.Join(os.Getenv("OUT"), name)) {
			t.Fatalf("upload changed %s", name)
		}
	}
	t.Setenv("DRAFT_ID", "42")
	reject(t, "expected reviewed ID", "make", "release-publish", "DRAFT_ID=43")
	for _, tc := range []struct {
		reason string
		change func(*service)
	}{
		{"digest", func(s *service) { s.Assets[18].Digest = "sha256:wrong" }},
		{"size", func(s *service) { s.Assets[0].Size++ }},
		{"unexpected", func(s *service) { s.Assets[18].Name = "extra" }},
		{"duplicate asset", func(s *service) { s.Assets = append(s.Assets, s.Assets[0]) }},
		{"starter", func(s *service) { s.Assets[1].State = "starter" }},
		{"missing", func(s *service) { s.Assets = s.Assets[:18] }},
		{"notes differ", func(s *service) { s.Record.Body = "changed" }},
		{"metadata", func(s *service) { s.Record.Name = "changed" }},
		{"multiple releases", func(s *service) { s.Duplicate = true }},
		{"expected reviewed ID", func(s *service) { s.Record.ID++ }},
	} {
		bad := loadService(t, path)
		tc.change(&bad)
		bad.save(t, path)
		reject(t, tc.reason, "make", "release-publish")
		writes(expected...)
		s.save(t, path)
	}
	s.Assets[0].Digest = ""
	s.save(t, path)
	download := path + ".checksums.txt"
	original := read(t, download)
	write(t, download, "corrupt download")
	reject(t, "digest", "make", "release-publish")
	writes(expected...)
	write(t, download, original)
	runCmd(t, "make", "release-draft")
	writes(expected...)
	t.Setenv("LOSE_RESPONSE", "publish")
	result := runCmd(t, "make", "release-publish")
	if !strings.Contains(result, "published ID 42") || !strings.Contains(result, "19 verified assets") {
		t.Fatal(result)
	}
	t.Setenv("LOSE_RESPONSE", "")
	runCmd(t, "make", "release-publish")
	runCmd(t, "make", "release-draft")
	writes(append(expected, "publish")...)
	s = loadService(t, path)
	if s.Record.Draft || !slices.Contains(s.Calls, "api repos/go-waitfor/contrib/releases/assets/1 -H Accept: application/octet-stream") {
		t.Fatal("missing verified publication or fallback download")
	}
	reviewed := s
	s.Record.Body = "conflict"
	s.save(t, path)
	reject(t, "notes differ", "make", "release-publish")
	writes(append(expected, "publish")...)
	reviewed.save(t, path)
	t.Logf("lost create, upload and publish responses, then read-only retries. Recorded writes: %v", s.Writes)
}
