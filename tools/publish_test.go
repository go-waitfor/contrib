package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func previewFixture(t *testing.T, base, out, other, images, sha string, names []string) {
	t.Helper()
	path := fakeGitHub(t, base)
	t.Setenv("APPROVED", sha)
	t.Setenv("OUT", out)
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
	t.Run("plan failures", func(t *testing.T) {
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
	equal(t, read(t, path), "{}")
	t.Logf("read-only pre-tag plan, zero GitHub calls\n%s", plan)

	r := release{[]string{"alpha", "bravo", "fs"}, "v1.23.4", sha}
	b, err := r.plan()
	if err != nil {
		t.Fatal(err)
	}
	layoutFailures(t, b, images)
}

// A smaller batch keeps repeated failures and fresh-runner retries affordable.
func TestReleaseRecovery(t *testing.T) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	base := fixture(t)
	dirs := []string{"fs", "net"}
	for _, dir := range dirs {
		if err := os.CopyFS(dir, os.DirFS(filepath.Join(root, dir))); err != nil {
			t.Fatal(err)
		}
	}
	const version = "v1.23.4"
	metadata(t, version, dirs...)
	if err := os.MkdirAll("docs/releases", 0700); err != nil {
		t.Fatal(err)
	}
	write(t, "docs/releases/"+version+".md", "Reviewed changes\n")
	sha := commit(t, "review release")
	f := newRehearsal(t, base, release{dirs, version, sha})
	runCmd(t, "git", "config", "--global", "tag.gpgSign", "true")
	reject(t, "separately", "make", "release-prepare", "release-publish")
	reject(t, "separately", "make", "release-publish", "release-publish-images")
	f.job(t, "release-prepare", "manual dispatch", "GITHUB_REF=refs/heads/other")
	f.job(t, "release-prepare", "manual dispatch", "GITHUB_REPOSITORY=other/contrib")
	f.job(t, "release-prepare", "manual dispatch", "GITHUB_EVENT_NAME=push")
	f.job(t, "release-prepare", "dispatch SHA", "GITHUB_SHA="+strings.Repeat("0", 40))
	f.job(t, "release-prepare", "stable-v1 version", "RELEASE_VERSION=v1.0.0")
	f.job(t, "release-prepare", "MODULE", "MODULE=net")
	runCmd(t, "git", "-C", f.remote, "update-ref", "refs/tags/contrib-v1.22.0", sha)
	f.job(t, "release-prepare", "v1.23.4 must follow released v1.22.0 as v1.22.1 or v1.23.0")
	runCmd(t, "git", "-C", f.remote, "update-ref", "-d", "refs/tags/contrib-v1.22.0")
	equal(t, read(t, f.pushes), "")
	equal(t, read(t, f.service), "{}")

	t.Setenv("LOSE_PUSH", "1")
	f.job(t, "release-prepare", "lost push reply")
	t.Setenv("LOSE_PUSH", "")
	tags := runCmd(t, "git", "ls-remote", "--tags", f.remote)
	equal(t, runCmd(t, "git", "-C", f.remote, "tag"), "contrib-v1.23.4\nfs/v1.23.4\nnet/v1.23.4")
	if len(loadService(t, f.service).Writes) > 0 {
		t.Fatal("draft before consumer checks")
	}

	// Rerun the old Prepare job. Publish will dispatch at this new main.
	metadata(t, "v1.23.5", dirs...)
	write(t, "docs/releases/"+version+".md", "Later edits must never enter the reviewed release\n")
	write(t, "docs/releases/v1.23.5.md", "Next release\n")
	advanced := commit(t, "start work on the next version")
	runCmd(t, "git", "-C", f.remote, "fetch", "-q", filepath.Join(base, "repo"), "refs/heads/main:refs/heads/main")
	equal(t, runCmd(t, "git", "-C", f.remote, "rev-parse", "main"), advanced)
	t.Logf("pushed all tags at %s, lost reply and interrupted read-back, main advanced to %s", sha, advanced)

	t.Setenv("LOSE_RESPONSE", "create")
	t.Setenv("PROPAGATION", t.TempDir())
	f.job(t, "release-prepare", "uncertain create")
	t.Setenv("PROPAGATION", "")
	equal(t, strings.Join(loadService(t, f.service).Writes, " "), "create")
	t.Setenv("LOSE_RESPONSE", "waitfor-fs_1.23.4_darwin_arm64.tar.gz")
	f.job(t, "release-prepare", "uncertain upload")
	t.Setenv("LOSE_RESPONSE", "")
	partial := loadService(t, f.service)
	equal(t, strings.Join(partial.Writes, " "), "create checksums.txt waitfor-fs_1.23.4_darwin_amd64.tar.gz waitfor-fs_1.23.4_darwin_arm64.tar.gz")
	f.job(t, "release-publish", "missing")
	bad := loadService(t, f.service)
	bad.Assets[1].Digest = "sha256:wrong"
	bad.save(t, f.service)
	f.job(t, "release-prepare", "digest")
	equal(t, strings.Join(loadService(t, f.service).Writes, " "), strings.Join(partial.Writes, " "))
	partial.save(t, f.service)
	f.verifyDraft(t, f.job(t, "release-prepare", ""))
	ready := loadService(t, f.service)
	equal(t, ready.Record.Target, sha)
	t.Run("reject drift", f.rejectDrift)
	equal(t, strings.Join(loadService(t, f.service).Writes, " "), strings.Join(ready.Writes, " "))

	t.Setenv("LOSE_RESPONSE", "publish")
	t.Setenv("INTERRUPT_AFTER_PUBLISH", "1")
	f.job(t, "release-publish", "interrupted after publication")
	t.Setenv("LOSE_RESPONSE", "")
	t.Setenv("INTERRUPT_AFTER_PUBLISH", "")
	published := loadService(t, f.service)
	if published.Record.Draft {
		t.Fatal("publication did not land")
	}
	equal(t, strings.Join(published.Writes, " "), strings.Join(ready.Writes, " ")+" publish")
	if out := f.job(t, "release-publish", ""); !strings.Contains(out, "published ID 42") {
		t.Fatal(out)
	}
	t.Run("registry", f.registryRecovery)
	f.job(t, "release-prepare", "")
	f.job(t, "release-publish", "")
	equal(t, runCmd(t, "git", "ls-remote", "--tags", f.remote), tags)
	equal(t, read(t, f.pushes), "push --atomic --no-follow-tags origin "+strings.Join(f.batch("").refs, " ")+"\n")
	equal(t, strings.Join(loadService(t, f.service).Writes, " "), strings.Join(published.Writes, " "))
	t.Logf("across all attempts, one push and GitHub writes %v. Completed retries performed zero release writes", published.Writes)
}

func (f rehearsal) rejectDrift(t *testing.T) {
	original := loadService(t, f.service)
	for _, id := range []string{"", "0", "-1", "42x", "+42"} {
		f.job(t, "release-resolve", "DRAFT_ID", "DRAFT_ID="+id)
	}
	f.job(t, "release-resolve", "unexpected gh", "DRAFT_ID=43")
	for _, tc := range []struct {
		action, reason string
		change         func(*service)
	}{
		{"release-resolve", "expected reviewed ID", func(s *service) { s.Record.ID++ }},
		{"release-resolve", "invalid batch tag", func(s *service) { s.Record.Tag = "fs/v1.23.4" }},
		{"release-resolve", "on main", func(s *service) { s.Record.Target = strings.Repeat("a", 40) }},
		{"release-resolve", "annotated tag", func(s *service) { s.Record.Target = runCmd(t, "git", "rev-parse", "HEAD") }},
		{"release-publish", "notes differ", func(s *service) { s.Record.Body = "changed" }},
		{"release-publish", "metadata", func(s *service) { s.Record.Name = "changed" }},
		{"release-publish", "metadata", func(s *service) { s.Record.Prerelease = true }},
		{"release-publish", "multiple releases", func(s *service) { s.Duplicate = true }},
		{"release-publish", "digest", func(s *service) { s.Assets[len(s.Assets)-1].Digest = "sha256:wrong" }},
		{"release-publish", "size", func(s *service) { s.Assets[0].Size++ }},
		{"release-publish", "unexpected", func(s *service) { s.Assets[0].Name = "../escape" }},
		{"release-publish", "duplicate asset", func(s *service) { s.Assets = append(s.Assets, s.Assets[0]) }},
		{"release-publish", "duplicate asset", func(s *service) { s.Assets[1].ID = s.Assets[0].ID }},
		{"release-publish", "starter", func(s *service) { s.Assets[1].State = "starter" }},
		{"release-publish", "missing", func(s *service) { s.Assets = s.Assets[1:] }},
	} {
		bad := loadService(t, f.service)
		tc.change(&bad)
		bad.save(t, f.service)
		f.job(t, tc.action, tc.reason)
		equal(t, strings.Join(loadService(t, f.service).Writes, " "), strings.Join(original.Writes, " "))
		original.save(t, f.service)
	}

	// Replace a download without changing GitHub metadata, then substitute
	// the matching checksum file and both metadata digests as well.
	bad := loadService(t, f.service)
	dir := f.service + ".assets"
	file := filepath.Join(dir, bad.Assets[1].Name)
	sums := filepath.Join(dir, "checksums.txt")
	archive, manifest := read(t, file), read(t, sums)
	write(t, file, "substitute")
	f.job(t, "release-publish", "digest")
	if err := os.Remove(sums); err != nil {
		t.Fatal(err)
	}
	if err := checksums(dir, f.archives()); err != nil {
		t.Fatal(err)
	}
	for i, path := range []string{sums, file} {
		a := describe(bad.Assets[i].Name, []byte(read(t, path)))
		bad.Assets[i].Size, bad.Assets[i].Digest = a.size, "sha256:"+a.digest
	}
	bad.save(t, f.service)
	f.job(t, "release-publish", "annotation mismatch")
	equal(t, strings.Join(loadService(t, f.service).Writes, " "), strings.Join(original.Writes, " "))
	write(t, file, archive)
	write(t, sums, manifest)
	original.Assets[0].Digest = "" // Exercise download fallback on publication and all retries.
	original.save(t, f.service)
}
