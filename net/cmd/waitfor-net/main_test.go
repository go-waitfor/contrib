package main

import (
	"bytes"
	"context"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/go-waitfor/waitfor/v2"
)

func TestOptions(t *testing.T) {
	const target = "tcp://localhost:5432?timeout=2s"
	c, err := parse([]string{"--", target}, io.Discard)
	if err != nil || c != (config{timeout: 30 * time.Second, interval: time.Second, location: target}) {
		t.Fatalf("defaults: %+v, %v", c, err)
	}
	c, err = parse([]string{"--quiet", "--timeout=2s", "--interval", "10ms", "--attempts", "2", "--", target}, io.Discard)
	if err != nil || !c.quiet || c.attempts != 2 || c.interval != 10*time.Millisecond || c.timeout != 2*time.Second || c.location != target {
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
	bin := filepath.Join(t.TempDir(), "waitfor-net")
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
		for _, part := range []string{"Usage: waitfor-net", "default 30s", "default 1s", "default 0", "-quiet", "-version"} {
			if msg != "" || !strings.Contains(out, part) {
				t.Fatalf("help missing %q or unexpected stderr", part)
			}
		}
	}
	for version, exe := range map[string]string{"dev": bin, "v1.9.2": build(t, "-ldflags=-X main.releaseVersion=v1.9.2")} {
		out, msg := invoke(t, exe, 0, nil, "--quiet", "--version")
		if out != "waitfor-net "+version+"\n" || msg != "" {
			t.Fatalf("expected version %s", version)
		}
	}
	const valid = "tcp://localhost:5432?timeout=2s"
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
		{"tcp://sensitive-user:secret@localhost:1234"},
		{"tls://localhost:99999?server_name=private"},
		{"unix://private/x"},
		{"tcp://localhost:80?timeout=private"},
		{"wrong://sensitive-user:secret@localhost/db?query=private"},
	} {
		out, msg := invoke(t, bin, 2, nil, append([]string{"--quiet"}, args...)...)
		if out != "" || !strings.Contains(msg, "--help") {
			t.Error("expected usage diagnostic")
		}
	}
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	check(0, "", "--attempts=1", "tcp://"+addr+"?timeout=2s")
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	missing := "tls://" + addr + "?server_name=private.test"
	check(1, "waitfor-net: resource unavailable\n", "--attempts=1", missing)
	check(1, "", "--quiet", "--attempts=1", missing)
	check(1, "waitfor-net: timed out\n", "--timeout=50ms", missing)
	if runtime.GOOS == "linux" {
		// Keep the socket path short even with a long test directory.
		dir, err := os.MkdirTemp("/tmp", "wf-")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.RemoveAll(dir) }()
		socket, err := net.Listen("unix", filepath.Join(dir, "a b#%.sock"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = socket.Close() }()
		check(0, "", "--attempts=1", "unix://"+dir+"/a%20b%23%25.sock")
		for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
			listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = listener.Close() })
			if err := listener.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			target := strings.Replace(missing, addr, listener.Addr().String(), 1)
			out, msg := invoke(t, bin, 1, func(p *os.Process) error {
				conn, err := listener.Accept()
				if err != nil {
					return err
				}
				defer func() { _ = conn.Close() }()
				return p.Signal(sig)
			}, target)
			if out != "" || msg != "waitfor-net: canceled\n" {
				t.Errorf("unexpected output after %v", sig)
			}
		}
	}
}

func TestExecutableTLS(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("SSL_CERT_FILE trust fixture requires Linux")
	}
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	roots := filepath.Join(t.TempDir(), "roots.pem")
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(roots, cert, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", roots)
	bin := build(t)
	endpoint := "tls://" + server.Listener.Addr().String()
	out, msg := invoke(t, bin, 0, nil, "--attempts=1", endpoint+"?server_name=example.com")
	if out != "" || msg != "" {
		t.Error("unexpected output for verified TLS")
	}
	out, msg = invoke(t, bin, 1, nil, "--attempts=1", endpoint+"?server_name=private.test")
	if out != "" || msg != "waitfor-net: resource unavailable\n" {
		t.Error("expected identity rejection")
	}
}
