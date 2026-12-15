package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/go-waitfor/contrib/fs"
	"github.com/go-waitfor/waitfor/v2"
)

func TestReleaseVersion(t *testing.T) {
	old := releaseVersion
	t.Cleanup(func() { releaseVersion = old })
	releaseVersion = "v1.9.2"
	var stdout bytes.Buffer
	code := run(t.Context(), []string{"--version"}, &stdout, io.Discard)
	if code != 0 || stdout.String() != "waitfor-fs v1.9.2\n" {
		t.Fatalf("version: exit %d, stdout %q", code, stdout.String())
	}
}

func TestOptions(t *testing.T) {
	c, err := parse([]string{"ready"}, io.Discard)
	if err != nil || c != (config{timeout: 30 * time.Second, interval: time.Second, location: "file://./ready"}) {
		t.Fatalf("defaults: %+v, %v", c, err)
	}
	c, err = parse([]string{"--quiet", "--timeout=2s", "--interval", "10ms", "--attempts", "2", "--", "-ready"}, io.Discard)
	want := config{quiet: true, timeout: 2 * time.Second, interval: 10 * time.Millisecond, attempts: 2, location: "file://./-ready"}
	if err != nil || c != want {
		t.Fatalf("parsed: %+v, %v", c, err)
	}

	t.Chdir(t.TempDir())
	runner, err := waitfor.New(fs.Use())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var next time.Duration
	opts := append(c.options(), waitfor.WithAttemptObserver(func(a waitfor.Attempt) { next = a.Next }))
	results, err := runner.Check(ctx, []string{c.location}, opts...)
	if !errors.Is(err, waitfor.ErrWait) || len(results) != 1 || results[0].Attempts != 2 {
		t.Fatalf("attempts: %+v, %v", results, err)
	}
	// Inspect the scheduled delay, independent of actual scheduling latency.
	if next < c.interval/2 || next > c.interval*3/2 {
		t.Fatalf("unexpected first retry delay %s", next)
	}
}

func TestFileURL(t *testing.T) {
	cases := map[string]string{
		"missing/../ready": "file://./missing/../ready",
		"ready/":           "file://./ready/",
		"./dir//./":        "file://././dir//./",
		"a b%20+#?":        "file://./a%20b%2520+%23%3F",
		"file://./ready":   "file://./file://./ready",
	}
	if runtime.GOOS == "windows" {
		cases["C:\\dir\\a b"] = "file:///C:/dir/a%20b"
		cases["dir\\ready"] = "file://./dir/ready"
		for _, name := range []string{"C:ready", "\\ready", "/ready", "\\\\server\\share", "\\\\?\\C:\\ready", "\\\\.\\pipe\\x"} {
			if _, err := fileURL(name); err == nil {
				t.Errorf("accepted ambiguous path %q", name)
			}
		}
	} else {
		cases["/dir/../ready"] = "file:///dir/../ready"
		cases["a\\b"] = "file://./a%5Cb"
	}
	for name, want := range cases {
		if got, err := fileURL(name); err != nil || got != want {
			t.Errorf("fileURL(%q) = %q, %v, want %q", name, got, err, want)
		}
	}
}

func TestCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var stdout, stderr bytes.Buffer
	code := run(ctx, []string{"."}, &stdout, &stderr)
	if code != 1 || stdout.Len() != 0 || stderr.String() != "waitfor-fs: canceled\n" {
		t.Fatalf("got %d, %q, %q", code, stdout.String(), stderr.String())
	}
}

func TestExecutable(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "waitfor-fs")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.CommandContext(t.Context(), "go", "build", "-mod=readonly", "-buildvcs=false", "-o", bin, ".")
	build.Env = append(os.Environ(), "GOWORK=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	dir := t.TempDir()
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	// The outer deadline bounds even a broken wait or signal handler.
	invoke := func(want int, afterStart func(*os.Process) error, args ...string) (string, string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = dir
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if afterStart != nil {
			if err := afterStart(cmd.Process); err != nil {
				cancel()
				_ = cmd.Wait()
				t.Fatal(err)
			}
		}
		err := cmd.Wait()
		if ctx.Err() != nil || cmd.ProcessState.ExitCode() != want {
			t.Fatalf("%q: want exit %d, got %v, stdout %q, stderr %q", args, want, err, stdout.String(), stderr.String())
		}
		return stdout.String(), stderr.String()
	}
	check := func(code int, diagnostic string, args ...string) {
		t.Helper()
		out, msg := invoke(code, nil, args...)
		if out != "" || msg != diagnostic {
			t.Errorf("%q: stdout %q, stderr %q, want silent stdout and stderr %q", args, out, msg, diagnostic)
		}
	}

	const unavailable = "waitfor-fs: path unavailable\n"
	space := " "
	if runtime.GOOS == "windows" {
		space = "embedded space"
	}
	for _, name := range []string{"ready", "a+b", "a#b", "a%b", "-ready", space} {
		write(name)
		check(0, "", "--attempts", "1", "--", name)
	}
	check(0, "", "--attempts", "1", dir)
	check(0, "", "--attempts", "1", filepath.Join(dir, "ready"))
	// Windows may resolve dot segments before looking up the components.
	if runtime.GOOS != "windows" {
		check(1, unavailable, "--attempts", "1", "ready/")
		check(1, unavailable, "--attempts", "1", "missing/../ready")
	}
	check(1, unavailable, "--attempts", "1", "https://user:secret@example.org")
	check(1, "", "--quiet", "--attempts", "1", "missing")
	check(1, "waitfor-fs: timed out\n", "--timeout", "30ms", "missing")
	for _, pair := range [][2]string{{"a b", "a%20b"}, {"a%20b", "a b"}} {
		write(pair[0])
		check(0, "", "--attempts", "1", pair[0])
		check(1, unavailable, "--attempts", "1", pair[1])
		if err := os.Remove(filepath.Join(dir, pair[0])); err != nil {
			t.Fatal(err)
		}
	}

	for _, args := range [][]string{
		{}, {""}, {"ready", "extra"}, {"--unknown=secret"}, {"--timeout"}, {"--timeout=secret", "."},
		{"--timeout=0", "."}, {"--timeout=-1s", "."}, {"--interval=0", "."}, {"--interval=-1s", "."},
		{"--attempts=-1", "."}, {"--attempts=secret", "."}, {"--interval=61s", "."},
		{"--attempts=18446744073709551615", "."},
	} {
		out, msg := invoke(2, nil, append([]string{"--quiet"}, args...)...)
		if out != "" || !strings.Contains(msg, "--help") || strings.Contains(msg, "secret") {
			t.Errorf("%q: stdout %q, stderr %q", args, out, msg)
		}
	}
	for _, help := range []string{"-h", "--help"} {
		out, msg := invoke(0, nil, "--quiet", help)
		for _, s := range []string{"Usage: waitfor-fs", "default 30s", "default 1s", "default 0"} {
			if msg != "" || !strings.Contains(out, s) {
				t.Fatalf("%s: stdout %q, stderr %q", help, out, msg)
			}
		}
	}
	out, msg := invoke(0, nil, "--quiet", "--version")
	if out != "waitfor-fs dev\n" || msg != "" {
		t.Fatalf("version: stdout %q, stderr %q", out, msg)
	}

	out, msg = invoke(0, func(*os.Process) error {
		time.Sleep(100 * time.Millisecond)
		return os.WriteFile(filepath.Join(dir, "later"), nil, 0600)
	}, "--interval=10ms", "--timeout=5s", "later")
	if out != "" || msg != "" {
		t.Fatalf("eventual creation: stdout %q, stderr %q", out, msg)
	}
	if runtime.GOOS == "linux" {
		out, msg = invoke(1, func(p *os.Process) error {
			time.Sleep(300 * time.Millisecond)
			return p.Signal(syscall.SIGTERM)
		}, "missing")
		if out != "" || msg != "waitfor-fs: canceled\n" {
			t.Fatalf("SIGTERM: stdout %q, stderr %q", out, msg)
		}
	}
}
