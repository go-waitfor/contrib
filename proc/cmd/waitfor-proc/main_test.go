package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/go-waitfor/waitfor/v2"
	"github.com/mitchellh/go-ps"
)

func TestOptions(t *testing.T) {
	const target = "-a b#?%"
	c, err := parse([]string{"--", target}, io.Discard)
	if err != nil || c != (config{timeout: 30 * time.Second, interval: time.Second, location: "proc:///-a%20b%23%3F%25"}) {
		t.Fatalf("defaults: %+v, %v", c, err)
	}
	c, err = parse([]string{"--quiet", "--timeout=2s", "--interval", "10ms", "--attempts", "2", "--", target}, io.Discard)
	if err != nil || !c.quiet || c.attempts != 2 || c.interval != 10*time.Millisecond || c.timeout != 2*time.Second || c.location != "proc:///-a%20b%23%3F%25" {
		t.Fatalf("parse: %+v, %v", c, err)
	}
	// Observe the applied options without a live service or timing the retries.
	failure := errors.New("unavailable")
	runner, err := waitfor.New(waitfor.ResourceConfig{Scheme: []string{"test"}, Factory: func(*url.URL) (waitfor.Resource, error) {
		return waitfor.ResourceFunc(func(ctx context.Context) error {
			deadline, ok := ctx.Deadline()
			if !ok || time.Until(deadline) > 2*time.Second {
				t.Error("missing wait deadline")
			}
			return failure
		}), nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	var next time.Duration
	opts := append(c.options(), waitfor.WithAttemptObserver(func(a waitfor.Attempt) { next = a.Next }))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	results, err := runner.Check(ctx, []string{"test://resource"}, opts...)
	if !errors.Is(err, failure) || len(results) != 1 || results[0].Attempts != 2 || next < 5*time.Millisecond || next > 15*time.Millisecond {
		t.Fatalf("results: %+v, %v, retry %v", results, err, next)
	}
}

func build(t *testing.T, flags ...string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "waitfor-proc")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	args := append([]string{"build", "-mod=readonly", "-buildvcs=false", "-o", bin}, flags...)
	cmd := exec.CommandContext(t.Context(), "go", append(args, ".")...)
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return bin
}

func invoke(t *testing.T, bin string, code int, started func(*os.Process) error, args ...string) (string, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	var out, msg bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &msg
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if started != nil {
		if err := started(cmd.Process); err != nil {
			cancel()
			_ = cmd.Wait()
			t.Fatal(err)
		}
	}
	err := cmd.Wait()
	if ctx.Err() != nil || cmd.ProcessState.ExitCode() != code {
		t.Fatalf("want exit %d, got %v (stdout %d bytes, stderr %d bytes)", code, err, out.Len(), msg.Len())
	}
	for _, s := range []string{"secret", "private", "sensitive-user"} {
		if strings.Contains(out.String()+msg.String(), s) {
			t.Fatal("sensitive output")
		}
	}
	return out.String(), msg.String()
}

func TestExecutable(t *testing.T) {
	bin := build(t)
	check := func(code int, diagnostic string, args ...string) {
		t.Helper()
		out, msg := invoke(t, bin, code, nil, args...)
		if out != "" || msg != diagnostic {
			t.Errorf("unexpected output (stdout %d bytes, stderr %d bytes)", len(out), len(msg))
		}
	}
	for _, help := range []string{"-h", "--help"} {
		out, msg := invoke(t, bin, 0, nil, "--quiet", help)
		for _, part := range []string{"Usage: waitfor-proc", "default 30s", "default 1s", "default 0", "-quiet", "-version"} {
			if msg != "" || !strings.Contains(out, part) {
				t.Fatalf("help missing %q or unexpected stderr", part)
			}
		}
	}
	for version, exe := range map[string]string{"dev": bin, "v1.9.2": build(t, "-ldflags=-X main.releaseVersion=v1.9.2")} {
		out, msg := invoke(t, exe, 0, nil, "--quiet", "--version")
		if out != "waitfor-proc "+version+"\n" || msg != "" {
			t.Fatalf("expected version %s", version)
		}
	}
	const valid = "worker"
	for _, args := range [][]string{
		{},
		{""},
		{valid, "extra"},
		{"--unknown=secret"},
		{"--timeout=secret", valid},
		{"--timeout=0", valid},
		{"--interval=-1s", valid},
		{"--attempts=-1", valid},
		{"--interval=61s", "--", valid},
		{"--attempts=18446744073709551615", "--", valid},
		{"/tmp/secret"},
		{"proc://secret"},
		{"wrong://sensitive-user:secret@localhost/db?query=private"},
	} {
		out, msg := invoke(t, bin, 2, nil, append([]string{"--quiet"}, args...)...)
		if out != "" || !strings.Contains(msg, "--help") {
			t.Error("expected usage diagnostic")
		}
	}
	if runtime.GOOS == "windows" {
		check(2, "waitfor-proc: expected an executable name without a path (see --help)\n", `wf\worker`)
	}
	current, err := ps.FindProcess(os.Getpid())
	if err != nil || current == nil {
		t.Fatalf("find test process: %v", err)
	}
	check(0, "", "--attempts=1", "--", current.Executable())
	missing := "private-secret-process-" + strconv.Itoa(os.Getpid())
	check(1, "waitfor-proc: resource unavailable\n", "--attempts=1", "--", "-private#secret")
	check(1, "waitfor-proc: resource unavailable\n", "--attempts=1", missing)
	check(1, "", "--quiet", "--attempts=1", missing)
	check(1, "waitfor-proc: timed out\n", "--timeout=50ms", missing)
	if runtime.GOOS == "linux" {
		t.Run("backslash", func(t *testing.T) {
			const name = `wf\worker`
			// Keep a test-owned executable alive under its literal name.
			path := filepath.Join(filepath.Dir(bin), name)
			if err := os.Link(bin, path); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			child := exec.CommandContext(ctx, path, missing)
			defer cancel()
			if err := child.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { cancel(); _ = child.Wait() }()
			process, err := ps.FindProcess(child.Process.Pid)
			if err != nil || process == nil {
				t.Fatalf("find child: %v", err)
			}
			if got := process.Executable(); got != name {
				t.Fatalf("OS reported %q, want %q", got, name)
			}
			for _, tc := range []struct {
				name string
				code int
				msg  string
			}{
				{name, 0, ""},
				{name + "x", 1, "waitfor-proc: resource unavailable\n"},
				{"wf/worker", 2, "waitfor-proc: expected an executable name without a path (see --help)\n"},
			} {
				out, msg := invoke(t, bin, tc.code, nil, "--attempts=1", "--", tc.name)
				if out != "" || msg != tc.msg {
					t.Errorf("unexpected output for %q: %q, %q", tc.name, out, msg)
				}
			}
		})
		// Launch the probe itself under a name containing URL delimiters.
		const literal = "-a b@#?%"
		alias := filepath.Join(filepath.Dir(bin), literal)
		if err := os.Link(bin, alias); err != nil {
			t.Fatal(err)
		}
		out, msg := invoke(t, alias, 0, nil, "--attempts=1", "--", literal)
		if out != "" || msg != "" {
			t.Error("unexpected output for literal process name")
		}
		for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
			out, msg := invoke(t, bin, 1, func(p *os.Process) error {
				// Wait for repeated /proc reads from the process scan before signaling.
				ticker := time.NewTicker(time.Millisecond)
				defer ticker.Stop()
				deadline := time.Now().Add(5 * time.Second)
				for now := range ticker.C {
					if now.After(deadline) {
						break
					}
					data, err := os.ReadFile(fmt.Sprintf("/proc/%d/io", p.Pid))
					if err != nil {
						return err
					}
					_, after, _ := strings.Cut(string(data), "syscr: ")
					var reads int
					if _, err := fmt.Sscan(after, &reads); err != nil {
						return err
					}
					if reads >= 100 {
						return p.Signal(sig)
					}
				}
				return errors.New("scan not observed")
			}, "--interval=1ms", missing)
			if out != "" || msg != "waitfor-proc: canceled\n" {
				t.Errorf("unexpected output after %v", sig)
			}
		}
	}
}
