package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestReleasedVersions(t *testing.T) {
	tags := map[string]string{
		"refs/tags/contrib-v1.0.1":       "a",
		"refs/tags/contrib-v1.0.1^{}":    "b",
		"refs/tags/contrib-v1.10.0":      "c",
		"refs/tags/contrib-v1.2.0":       "d",
		"refs/tags/contrib-v1.3":         "e",
		"refs/tags/contrib-v1.4.0-rc.1":  "f",
		"refs/tags/contrib-v2.0.0":       "g",
		"refs/tags/fs/v1.9.0":            "h",
		"refs/tags/contrib-v1.5.0+build": "i",
	}
	got := releasedVersions(tags)
	if want := []string{"v1.0.1", "v1.2.0", "v1.10.0"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestCheckSequence(t *testing.T) {
	for _, tc := range []struct {
		version  string
		released []string
		reason   string
	}{
		{"v1.0.0", nil, ""},
		{"v1.23.4", nil, ""},
		{"v1.0.1", []string{"v1.0.0"}, ""},
		{"v1.1.0", []string{"v1.0.0"}, ""},
		{"v1.10.0", []string{"v1.0.0", "v1.9.3"}, ""},
		{"v1.0.1", []string{"v1.0.0", "v1.0.1"}, ""}, // resume
		{"v1.0.2", []string{"v1.0.0"}, "as v1.0.1 or v1.1.0"},
		{"v1.2.0", []string{"v1.0.0"}, "as v1.0.1 or v1.1.0"},
		{"v1.1.1", []string{"v1.0.0"}, "as v1.0.1 or v1.1.0"},
		{"v1.0.0", []string{"v1.0.0", "v1.0.1"}, "older than released v1.0.1"},
		{"v1.0.5", []string{"v1.0.0", "v1.1.0"}, "older than released v1.1.0"},
	} {
		err := checkSequence(tc.version, tc.released)
		if tc.reason == "" && err != nil || tc.reason != "" && (err == nil || !strings.Contains(err.Error(), tc.reason)) {
			t.Errorf("%s after %v: expected %q, got %v", tc.version, tc.released, tc.reason, err)
		}
	}
}

// Walk one batch through pending, released and the next membership change
// against a local origin. The review never writes refs.
func TestReleaseReview(t *testing.T) {
	base := fixture(t)
	populate(t)
	fakeGitHub(t, base)
	remote := filepath.Join(base, "origin.git")
	runCmd(t, "git", "init", "--bare", "-q", remote)
	runCmd(t, "git", "remote", "add", "origin", remote)
	t.Setenv("GIT_COMMITTER_NAME", "Fixture")
	t.Setenv("GIT_COMMITTER_EMAIL", "fixture@example.org")

	commit(t, "review v1.0.0 without notes")
	reject(t, "expected reviewed release notes at docs/releases/v1.0.0.md", "make", "release-review")
	reject(t, "unset MODULE", "make", "release-review", "MODULE=alpha")
	if err := os.MkdirAll("docs/releases", 0700); err != nil {
		t.Fatal(err)
	}
	write(t, "docs/releases/v1.0.0.md", "Reviewed first batch\n")
	reject(t, "clean checkout", "make", "release-review")
	sha := commit(t, "add notes")

	refs := runCmd(t, "git", "show-ref")
	out := runCmd(t, "make", "-s", "release-review")
	for _, want := range []string{
		"## Release review: Waitfor Contrib v1.0.0 is pending",
		"### Tags (5)", "- `alpha/v1.0.0`", "- `delta/v1.0.0`", "- `contrib-v1.0.0`",
		"### Assets (25)", "- `checksums.txt`", "- `waitfor-delta_1.0.0_windows_arm64.zip`",
		"commit `" + sha + "`", "---\n\nReviewed first batch\n\n## Standalone commands v1.0.0\n\nCommit " + sha,
		"- `waitfor-charlie`",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in pending review:\n%s", want, out)
		}
	}
	equal(t, runCmd(t, "git", "show-ref"), refs)
	equal(t, runCmd(t, "git", "ls-remote", remote), "")

	rehearse(t, remote, "v1.0.0", sha)
	out = runCmd(t, "make", "-s", "release-review")
	if !strings.Contains(out, "Waitfor Contrib v1.0.0 is released") || !strings.Contains(out, "`"+sha+"`") || strings.Contains(out, "Not yet released") {
		t.Fatalf("unexpected released review:\n%s", out)
	}

	// A new member joins the released version until the next bump.
	addModule(t, "echo", "")
	metadata(t, "v1.0.0", append(slices.Clone(members), "echo")...)
	commit(t, "add echo")
	out = runCmd(t, "make", "-s", "release-review")
	if !strings.Contains(out, "is released") || !strings.Contains(out, "waiting for the next version: `echo/v1.0.0`") {
		t.Fatalf("unexpected membership review:\n%s", out)
	}
	metadata(t, "v1.0.2", append(slices.Clone(members), "echo")...)
	write(t, "docs/releases/v1.0.2.md", "Skipped\n")
	commit(t, "skip a version")
	reject(t, "v1.0.2 must follow released v1.0.0 as v1.0.1 or v1.1.0", "make", "release-review")
	metadata(t, "v1.1.0", append(slices.Clone(members), "echo")...)
	commit(t, "next minor without notes")
	reject(t, "expected reviewed release notes at docs/releases/v1.1.0.md", "make", "release-review")

	// Member tags without the batch tag never come from Prepare.
	runCmd(t, "git", "push", "-q", remote, "HEAD:refs/tags/alpha/v1.1.0")
	reject(t, "origin has part of the v1.1.0 tags without contrib-v1.1.0", "make", "release-review")
	equal(t, runCmd(t, "git", "status", "--porcelain"), "")
}
