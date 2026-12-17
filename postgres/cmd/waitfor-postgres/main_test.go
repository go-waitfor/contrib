package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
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
	"github.com/stretchr/testify/require"
)

func TestOptions(t *testing.T) {
	const target = "postgresql://user@localhost/app?sslmode=verify-full&connect_timeout=3"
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
	bin := filepath.Join(t.TempDir(), "waitfor-postgres")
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

func invoke(t *testing.T, bin string, code int, env []string, args ...string) (string, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	var out, msg bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &msg
	if env != nil {
		cmd.Env = append(env, "GORACE=atexit_sleep_ms=0")
	}
	err := cmd.Run()
	if ctx.Err() != nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code {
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
		for _, part := range []string{"Usage: waitfor-postgres", "default 30s", "default 1s", "default 0", "-quiet", "-version"} {
			if msg != "" || !strings.Contains(out, part) {
				t.Fatalf("help missing %q or unexpected stderr", part)
			}
		}
	}
	for version, exe := range map[string]string{"dev": bin, "v1.9.2": build(t, "-ldflags=-X main.releaseVersion=v1.9.2")} {
		out, msg := invoke(t, exe, 0, nil, "--quiet", "--version")
		if out != "waitfor-postgres "+version+"\n" || msg != "" {
			t.Fatalf("expected version %s", version)
		}
	}
	const valid = "postgresql://user@localhost/app?sslmode=verify-full&connect_timeout=3"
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
		{"postgres:private"},
		{"postgresql://sensitive-user:secret@localhost:bad/db?option=private"},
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
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	// lib/pq validates sslmode during an attempt.
	check(1, "waitfor-postgres: resource unavailable\n", "--attempts=1", "postgres://sensitive-user:secret@"+addr+"/db?sslmode=private")
	missing := "postgresql://sensitive-user:secret@" + addr + "/db?sslmode=disable&application_name=private&connect_timeout=2"
	check(1, "waitfor-postgres: resource unavailable\n", "--attempts=1", missing)
	check(1, "", "--quiet", "--attempts=1", missing)
	check(1, "waitfor-postgres: timed out\n", "--timeout=50ms", missing)
}

func TestStalledExecutable(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux signal and deadline checks")
	}
	bin := build(t)
	for _, tc := range []struct {
		name    string
		signal  os.Signal
		options string
	}{
		{"deadline", nil, ""},
		{"SIGINT", os.Interrupt, "?sslmode=disable"},
		{"SIGTERM", syscall.SIGTERM, "?connect_timeout=10"},
	} {
		for _, quiet := range []bool{false, true} {
			name := tc.name
			if quiet {
				name += "-quiet"
			}
			t.Run(name, func(t *testing.T) {
				testStalledCommand(t, bin, tc.signal, tc.options, quiet)
			})
		}
	}
}

func testStalledCommand(t *testing.T, bin string, signal os.Signal, options string, quiet bool) {
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()
	watchdog := time.Now().Add(5 * time.Second)
	require.NoError(t, ln.SetDeadline(watchdog))
	ctx, cancel := context.WithDeadline(t.Context(), watchdog)
	defer cancel()
	args := []string{"postgres://test:secret@" + ln.Addr().String() + "/app" + options}
	want := "waitfor-postgres: canceled\n"
	if signal == nil {
		args = append([]string{"--timeout=100ms"}, args...)
		want = "waitfor-postgres: timed out\n"
	}
	if quiet {
		args = append([]string{"--quiet"}, args...)
		want = ""
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = []string{"GORACE=atexit_sleep_ms=0"}
	var out, msg bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &msg
	start := time.Now()
	require.NoError(t, cmd.Start())
	defer func() {
		if cmd.ProcessState == nil {
			cancel()
			_ = cmd.Wait()
		}
	}()
	c, err := ln.Accept()
	require.NoError(t, err)
	defer func() { _ = c.Close() }()
	require.NoError(t, c.SetReadDeadline(watchdog))
	var size uint32
	require.NoError(t, binary.Read(c, binary.BigEndian, &size))
	require.True(t, size >= 8 && size < 65536)
	packet := make([]byte, size-4)
	_, err = io.ReadFull(c, packet)
	require.NoError(t, err)
	if options == "?sslmode=disable" {
		require.Equal(t, uint32(196608), binary.BigEndian.Uint32(packet))
	} else {
		require.Equal(t, uint32(80877103), binary.BigEndian.Uint32(packet))
	}

	by := start.Add(100*time.Millisecond + time.Second)
	if signal != nil {
		start = time.Now()
		by = start.Add(time.Second)
		require.NoError(t, cmd.Process.Signal(signal))
	}
	require.NoError(t, c.SetReadDeadline(by))
	_, err = c.Read(make([]byte, 1))
	require.True(t, errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET), "client did not close: %v", err)
	err = cmd.Wait()
	elapsed := time.Since(start)
	t.Logf("exit after %v", elapsed)
	require.True(t, time.Now().Before(by))
	if signal == nil {
		require.GreaterOrEqual(t, elapsed, 100*time.Millisecond)
	}
	require.Error(t, err)
	require.Equal(t, 1, cmd.ProcessState.ExitCode())
	require.Empty(t, out.String())
	require.Equal(t, want, msg.String())
}

func TestIntegration(t *testing.T) {
	target := os.Getenv("WAITFOR_POSTGRES_TEST_URL")
	if target == "" {
		t.Skip("set WAITFOR_POSTGRES_TEST_URL to exercise the command against a disposable database")
	}
	out, msg := invoke(t, build(t), 0, nil, "--timeout=8s", "--attempts=1", target)
	if out != "" || msg != "" {
		t.Fatal("unexpected output on success")
	}
}

func TestExecutableEnvironment(t *testing.T) {
	bin := build(t)
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()
	target := "postgres://test:secret@" + ln.Addr().String() + "/app?application_name=private"
	for _, key := range []string{
		"PGHOSTADDR", "PGSERVICE", "PGSERVICEFILE", "PGREALM", "PGREQUIRESSL",
		"PGSSLCRL", "PGREQUIREPEER", "PGKRBSRVNAME", "PGGSSLIB", "PGSYSCONFDIR", "PGLOCALEDIR",
	} {
		t.Run(key, func(t *testing.T) {
			for _, args := range [][]string{{target}, {"--quiet", target}} {
				out, msg := invoke(t, bin, 2, []string{key + "=secret"}, args...)
				require.Empty(t, out)
				require.Equal(t, "waitfor-postgres: unsupported PostgreSQL environment setting\n", msg)
			}
		})
	}
	for _, flag := range []string{"--help", "--version"} {
		out, msg := invoke(t, bin, 0, []string{"PGSERVICE=secret"}, flag)
		require.Contains(t, out, "waitfor-postgres")
		require.NotContains(t, out, "secret")
		require.Empty(t, msg)
	}
	require.NoError(t, ln.SetDeadline(time.Now().Add(50*time.Millisecond)))
	c, err := ln.Accept()
	if err == nil {
		_ = c.Close()
		t.Fatal("unexpected connection")
	}
	require.ErrorIs(t, err, os.ErrDeadlineExceeded)
}
