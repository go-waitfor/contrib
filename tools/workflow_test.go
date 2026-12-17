package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const fixtureOrigin = "https://github.com/go-waitfor/contrib"

type rehearsal struct {
	release
	remote, service, pushes string
}

func newRehearsal(t *testing.T, base string, r release) rehearsal {
	t.Helper()
	f := rehearsal{r, filepath.Join(base, "origin.git"), fakeGitHub(t, base), filepath.Join(base, "pushes")}
	runCmd(t, "git", "clone", "-q", "--bare", "--no-local", "-b", "main", ".", f.remote)
	runCmd(t, "git", "config", "--global", "url.file://"+f.remote+".insteadOf", fixtureOrigin)
	t.Setenv("GONOPROXY", strings.TrimSuffix(prefix, "/"))
	t.Setenv("GONOSUMDB", strings.TrimSuffix(prefix, "/"))
	t.Setenv("GITHUB_EVENT_NAME", "workflow_dispatch")
	t.Setenv("GITHUB_REPOSITORY", repository)
	t.Setenv("GITHUB_REF", "refs/heads/main")
	t.Setenv("GIT_COMMITTER_NAME", "Fixture")
	t.Setenv("GIT_COMMITTER_EMAIL", "fixture@example.org")
	for _, key := range []string{"OUT", "IMAGES", "APPROVED", "LOSE_PUSH", "PROPAGATION"} {
		t.Setenv(key, "")
	}

	// Observe the real Git push. Optionally drop its reply and interrupt
	// the immediate read-back, preserving everything the remote received.
	bin := t.TempDir()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.pushes, "")
	t.Setenv("PUSH_LOG", f.pushes)
	wrapper := filepath.Join(bin, "git")
	write(t, wrapper, `#!/bin/sh
set -e
if [ "$1" = push ]; then
    echo "$*" >> "$PUSH_LOG"
    "`+real+`" "$@"
    if [ -n "$LOSE_PUSH" ]; then
        touch "$PUSH_LOG.lost"
        echo 'lost push reply' >&2
        exit 1
    fi
    exit 0
fi
if [ "$1" = ls-remote ] && [ -n "$LOSE_PUSH" ] && [ -f "$PUSH_LOG.lost" ]; then
    exit 1
fi
exec "`+real+`" "$@"
`)
	if err := os.Chmod(wrapper, 0700); err != nil {
		t.Fatal(err)
	}
	// Exercise both proxy retries. After Prepare, even one command rebuild
	// would violate the fresh-runner handoff.
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	wrapper = filepath.Join(bin, "go")
	write(t, wrapper, `#!/bin/sh
set -e
# go run prepends GOROOT/bin. Restore the fixture PATH for the tool.
if [ "$1 $2 $3" = "-C tools run" ]; then
    shift 3
    exec "`+goBin+`" -C tools run -exec "env 'PATH=$PATH'" "$@"
fi
case " $* " in
    *" build "*|*" install "*)
        if [ -n "$NO_REBUILD" ]; then
            echo "unexpected command build: go $*" >&2
            exit 1
        fi ;;
esac
case "$1 $2" in
    "mod download"|"install "*)
        if [ -n "$PROPAGATION" ] && mkdir "$PROPAGATION/$1" 2>/dev/null; then
            echo 'version not yet available' >&2
            exit 1
        fi ;;
esac
exec "`+goBin+`" "$@"
`)
	if err := os.Chmod(wrapper, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return f
}

// Run the actual release shell steps, including the resolver's checkout
// and the pipes to the Actions summaries. CI installs the tools beforehand.
func releaseStep(t *testing.T, action string) string {
	t.Helper()
	file, job := "publish-release.yml", "publish"
	switch action {
	case "release-prepare":
		file, job = "prepare-release.yml", "prepare"
	case "release-publish-images":
		job = "images"
	}
	var wf struct {
		Jobs map[string]struct{ Steps []struct{ Run string } }
	}
	if err := yaml.Unmarshal([]byte(read(t, ".github/workflows/"+file)), &wf); err != nil {
		t.Fatal(err)
	}
	for _, step := range wf.Jobs[job].Steps {
		if strings.Contains(step.Run, "make -s "+action) {
			return step.Run
		}
	}
	t.Fatalf("missing %s step in %s", action, job)
	return ""
}

// Each invocation starts from a fresh runner. Only the bare remote, the
// fake GitHub service and (for images) the loopback registry carry state.
func (f rehearsal) job(t *testing.T, target, failure string, args ...string) string {
	t.Helper()
	repo := t.TempDir()
	runCmd(t, "git", "clone", "-q", fixtureOrigin, repo)
	dispatch := runCmd(t, "git", "-C", repo, "rev-parse", "HEAD")
	version, id := "", "42"
	if target == "release-prepare" {
		dispatch, version, id = f.sha, f.version, ""
	}
	checkout := dispatch
	if target == "release-publish-images" {
		checkout = f.sha
	}
	runCmd(t, "git", "-C", repo, "switch", "-q", "--detach", checkout)
	output, summary := filepath.Join(t.TempDir(), "output"), filepath.Join(t.TempDir(), "summary")
	run := func(action string) (string, string, error) {
		cmd := exec.Command("bash", "-eo", "pipefail", "-c", releaseStep(t, action))
		cmd.Dir = repo
		cmd.Env = append(cmd.Environ(), "GITHUB_SHA="+dispatch, "RELEASE_VERSION="+version, "DRAFT_ID="+id,
			"GITHUB_OUTPUT="+output, "GITHUB_STEP_SUMMARY="+summary, "NO_REBUILD="+id)
		cmd.Env = append(cmd.Env, args...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if secret := os.Getenv("GITHUB_TOKEN"); secret != "" && strings.Contains(stdout.String()+stderr.String(), secret) {
			t.Fatal("credential printed")
		}
		return stdout.String(), stderr.String(), err
	}
	if target == "release-publish" {
		out, log, err := run("release-resolve")
		if err != nil {
			t.Fatalf("resolve release: %v\n%s", err, log)
		}
		equal(t, out, "")
		equal(t, read(t, output), "commit="+f.sha+"\n")
		equal(t, runCmd(t, "git", "-C", repo, "rev-parse", "HEAD"), f.sha)
	}
	start := len(loadService(t, f.service).Calls)
	out, log, err := run(target)
	if os.Getenv("PROPAGATION") != "" && strings.Count(log, "version not yet available") != 2 {
		t.Fatalf("expected a retry for each version lookup: %s", log)
	}
	if failure != "" {
		if err == nil || !strings.Contains(log, failure) || strings.Contains(out, "verified assets") || strings.Contains(out, "@sha256:") {
			t.Fatalf("expected %s to fail with %q and no success summary, got %v\n%s%s", target, failure, err, out, log)
		}
		return ""
	}
	if err != nil {
		t.Fatalf("%s: %v\n%s%s", target, err, out, log)
	}
	equal(t, read(t, summary), out)
	equal(t, runCmd(t, "git", "-C", repo, "status", "--porcelain"), "")
	if target == "release-prepare" {
		for _, dir := range f.dirs {
			if !strings.Contains(log, "verified consumer "+prefix+dir+"@"+f.version+" and waitfor-"+dir+" --version") {
				t.Fatalf("missing consumer %s: %s", dir, log)
			}
		}
	} else {
		// Check the download calls, even when GitHub advertised all digests.
		s := loadService(t, f.service)
		calls := s.Calls[start:]
		if i := slices.Index(calls, "api "+s.Record.path()+" -X PATCH -F draft=false"); i >= 0 {
			calls = calls[:i]
		}
		for _, a := range s.Assets {
			if !slices.Contains(calls, fmt.Sprintf("api %s/assets/%d -H Accept: application/octet-stream", releases, a.ID)) {
				t.Fatalf("%s skipped downloading %s before publication", target, a.Name)
			}
		}
	}
	return out
}

func (f rehearsal) verifyDraft(t *testing.T, summary string) {
	t.Helper()
	s := loadService(t, f.service)
	if !s.Record.Draft || s.Record.Tag != "contrib-"+f.version || s.Record.Target != f.sha ||
		!strings.Contains(summary, "draft ID 42") || !strings.Contains(summary, s.Record.URL) ||
		!strings.Contains(summary, fmt.Sprintf("%d verified assets", len(f.dirs)*6+1)) {
		t.Fatalf("wrong draft: %+v\n%s", s.Record, summary)
	}
	notes := runCmd(t, "git", "-C", f.remote, "show", f.sha+":docs/releases/"+f.version+".md")
	if !strings.HasPrefix(s.Record.Body, notes+"\n\n## Standalone commands "+f.version+"\n\nCommit "+f.sha+"\n") ||
		!strings.Contains(s.Record.Body, "SHA-256") || !strings.Contains(s.Record.Body, "--version") {
		t.Fatal(s.Record.Body)
	}
	var tags []string
	for _, dir := range f.dirs {
		tags = append(tags, dir+"/"+f.version)
		if !strings.Contains(s.Record.Body, "- `waitfor-"+dir+"`") {
			t.Fatal(s.Record.Body)
		}
	}
	tags = append(tags, s.Record.Tag)
	slices.Sort(tags)
	equal(t, runCmd(t, "git", "-C", f.remote, "tag"), strings.Join(tags, "\n"))
	for _, name := range tags {
		data := runCmd(t, "git", "-C", f.remote, "cat-file", "tag", "refs/tags/"+name)
		if !strings.HasPrefix(data, "object "+f.sha+"\ntype commit\ntag "+name+"\n") || strings.Contains(data, "SIGNATURE") {
			t.Fatal(data)
		}
	}
	assets := f.service + ".assets"
	runCmd(t, "sh", "-c", `cd "$1" && sha256sum -c checksums.txt`, "check", assets)
	sum := sha256.Sum256([]byte(read(t, filepath.Join(assets, "checksums.txt"))))
	equal(t, runCmd(t, "git", "-C", f.remote, "tag", "-l", "--format=%(contents)", s.Record.Tag), fmt.Sprintf("checksums.txt SHA256 %x", sum))
	want := f.archives()
	slices.Sort(want)
	want = append([]string{"create", "checksums.txt"}, want...)
	if !slices.Equal(s.Writes, want) {
		t.Fatalf("writes %v, expected %v", s.Writes, want)
	}
	equal(t, read(t, f.pushes), "push --atomic --no-follow-tags origin "+strings.Join(f.batch("").refs, " ")+"\n")
	t.Logf("%s at %s: %d annotated tags, %d consumers and versioned commands, one draft, %d archives plus checksums.txt SHA256 %x", f.version, f.sha, len(tags), len(f.dirs), len(want)-2, sum)
}

// Always exercise the complete real membership in the full CI job.
func TestReleaseLifecycle(t *testing.T) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	base := fixture(t)
	for _, dir := range strings.Fields(runCmd(t, "make", "-s", "-C", root, "modules")) {
		if err := os.CopyFS(dir, os.DirFS(filepath.Join(root, dir))); err != nil {
			t.Fatal(err)
		}
	}
	write(t, "versions.yaml", read(t, filepath.Join(root, "versions.yaml")))
	dirs, err := discover()
	if err != nil {
		t.Fatal(err)
	}
	version, err := validate(dirs)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll("docs/releases", 0700); err != nil {
		t.Fatal(err)
	}
	notes := "docs/releases/" + version + ".md"
	write(t, notes, read(t, filepath.Join(root, notes)))
	r := release{dirs, version, commit(t, "review current membership")}
	f := newRehearsal(t, base, r)
	f.verifyDraft(t, f.job(t, "release-prepare", ""))
	out := f.job(t, "release-publish", "")
	if !strings.Contains(out, "published ID 42") || !strings.Contains(out, loadService(t, f.service).Record.URL) {
		t.Fatal(out)
	}
	registry := loopback(t)
	out = f.job(t, "release-publish-images", "")
	f.verifyRegistry(t, registry, out)
}

func loopback(t *testing.T) *fakeRegistry {
	t.Helper()
	f := newFakeRegistry(t)
	t.Setenv("GITHUB_ACTOR", "fixture")
	t.Setenv("GITHUB_TOKEN", f.secret)
	t.Setenv("SSL_CERT_DIR", t.TempDir())
	t.Setenv("SSL_CERT_FILE", f.caFile)
	for _, key := range []string{"NO_PROXY", "no_proxy", "HTTP_PROXY", "http_proxy"} {
		t.Setenv(key, "")
	}
	for _, key := range []string{"HTTPS_PROXY", "https_proxy"} {
		t.Setenv(key, f.proxy.URL)
	}
	return f
}
