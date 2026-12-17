package postgres_test

import (
	"context"
	"database/sql/driver"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/url"
	"syscall"
	"testing"
	"time"

	"github.com/go-waitfor/contrib/postgres"
	"github.com/go-waitfor/waitfor/v2"
	"github.com/stretchr/testify/require"
)

func listen(t *testing.T) *net.TCPListener {
	t.Helper()
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	require.NoError(t, ln.SetDeadline(time.Now().Add(5*time.Second)))
	return ln
}

func read(t *testing.T, c net.Conn, n int) string {
	t.Helper()
	b := make([]byte, n)
	_, err := io.ReadFull(c, b)
	require.NoError(t, err)
	return string(b)
}

// Keep the peer open after the specified packet. Only the client can
// unblock a read before the watchdog expires.
func acceptPacket(t *testing.T, ln *net.TCPListener, stage string) net.Conn {
	t.Helper()
	c, err := ln.Accept()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })
	require.NoError(t, c.SetDeadline(time.Now().Add(5*time.Second)))
	size := binary.BigEndian.Uint32([]byte(read(t, c, 4)))
	require.True(t, size >= 8 && size < 65536)
	packet := read(t, c, int(size)-4)
	if stage == "ssl" {
		require.Equal(t, "\x04\xd2\x16\x2f", packet)
		return c
	}
	require.Equal(t, "\x00\x03\x00\x00", packet[:4])
	for _, param := range []string{"user\x00test\x00", "database\x00app\x00", "application_name\x00ready check\x00"} {
		require.Contains(t, packet, param)
	}
	if stage == "ping" {
		const authenticated = "R\x00\x00\x00\x08\x00\x00\x00\x00"
		_, err = io.WriteString(c, authenticated+ready)
		require.NoError(t, err)
		require.Equal(t, "Q\x00\x00\x00\x06;\x00", read(t, c, 7))
	}
	return c
}

const ready = "Z\x00\x00\x00\x05I"

func finishPing(t *testing.T, c net.Conn) {
	t.Helper()
	const emptyQuery = "I\x00\x00\x00\x04"
	_, err := io.WriteString(c, emptyQuery+ready)
	require.NoError(t, err)
	require.Equal(t, "X\x00\x00\x00\x04", read(t, c, 5))
	_, err = c.Read(make([]byte, 1))
	require.ErrorIs(t, err, io.EOF)
}

func requireClosed(t *testing.T, c net.Conn, by time.Time) {
	t.Helper()
	require.NoError(t, c.SetReadDeadline(by))
	_, err := c.Read(make([]byte, 1))
	require.True(t, errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET), "client did not close: %v", err)
}

func location(ln *net.TCPListener, options string) string {
	return "postgres://test@" + ln.Addr().String() + "/app?application_name=ready%20check" + options
}

func probe(t *testing.T, target string) waitfor.Resource {
	t.Helper()
	u, err := url.Parse(target)
	require.NoError(t, err)
	resource, err := postgres.New(u)
	require.NoError(t, err)
	return resource
}

func await(t *testing.T, done <-chan error, by time.Time) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(time.Until(by)):
		t.Fatal("probe still waiting")
		return nil
	}
}

func TestPingAndClose(t *testing.T) {
	for _, scheme := range []string{"postgres", "postgresql"} {
		t.Run(scheme, func(t *testing.T) {
			ln := listen(t)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			target := scheme + "://test@" + ln.Addr().String() + "/app?sslmode=disable&application_name=ready%20check&connect_timeout=3"
			runner, err := waitfor.New(postgres.Use())
			require.NoError(t, err)
			done := make(chan error, 1)
			go func() { done <- runner.Test(ctx, []string{target}, waitfor.WithAttempts(1)) }()
			finishPing(t, acceptPacket(t, ln, "ping"))
			require.NoError(t, await(t, done, time.Now().Add(time.Second)))
		})
	}
}

func TestStalledConnection(t *testing.T) {
	for _, stage := range []string{"ssl", "startup", "ping"} {
		for _, api := range []string{"direct", "check"} {
			for _, mode := range []string{"cancel", "deadline"} {
				for _, driverTimeout := range []string{"", "&connect_timeout=10"} {
					t.Run(stage+"/"+api+"/"+mode+driverTimeout, func(t *testing.T) {
						testStall(t, stage, api, mode, driverTimeout)
					})
				}
			}
		}
	}
}

func testStall(t *testing.T, stage, api, mode, driverTimeout string) {
	ln := listen(t)
	// An explicit sslmode keeps an inherited PGSSLMODE from changing
	// whether the driver starts with an SSLRequest.
	options := "&sslmode=disable"
	if stage == "ssl" {
		options = "&sslmode=require"
	}
	target := location(ln, options+driverTimeout)
	resource := probe(t, target)
	runner, err := waitfor.New(postgres.Use())
	require.NoError(t, err)

	timeout := 5 * time.Second
	want := context.Canceled
	if mode == "deadline" {
		timeout = 100 * time.Millisecond
		want = context.DeadlineExceeded
	}
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	var results []waitfor.Result
	done := make(chan error, 1)
	go func() {
		if api == "direct" {
			done <- resource.Test(ctx)
			return
		}
		var err error
		results, err = runner.Check(ctx, []string{target}, waitfor.WithInterval(time.Millisecond))
		done <- err
	}()
	c := acceptPacket(t, ln, stage)
	start, _ := ctx.Deadline()
	if mode == "cancel" {
		start = time.Now()
		cancel()
	}
	by := start.Add(time.Second)
	requireClosed(t, c, by)
	err = await(t, done, by)
	require.ErrorIs(t, err, want)
	if stage == "ping" {
		require.ErrorIs(t, err, driver.ErrBadConn)
	}
	if api == "check" {
		require.Len(t, results, 1)
		require.Equal(t, 1, results[0].Attempts)
		require.ErrorIs(t, results[0].Err, want)
	}
}

func TestShorterConnectTimeout(t *testing.T) {
	ln := listen(t)
	resource := probe(t, location(ln, "&sslmode=require&connect_timeout=1"))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- resource.Test(ctx) }()
	c := acceptPacket(t, ln, "ssl")
	by := start.Add(3 * time.Second)
	requireClosed(t, c, by)
	err := await(t, done, by)
	var netErr net.Error
	require.ErrorAs(t, err, &netErr)
	require.True(t, netErr.Timeout())
	require.NoError(t, ctx.Err())
	require.GreaterOrEqual(t, time.Since(start), time.Second)
}

func TestConcurrentCancellation(t *testing.T) {
	ln := listen(t)
	resource := probe(t, location(ln, "&sslmode=disable&connect_timeout=3"))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	first, stop := context.WithCancel(ctx)
	defer stop()
	a, b := make(chan error, 1), make(chan error, 1)
	go func() { a <- resource.Test(first) }()
	ca := acceptPacket(t, ln, "ping")
	go func() { b <- resource.Test(ctx) }()
	cb := acceptPacket(t, ln, "ping")
	stop()
	by := time.Now().Add(time.Second)
	requireClosed(t, ca, by)
	require.ErrorIs(t, await(t, a, by), context.Canceled)
	finishPing(t, cb)
	require.NoError(t, await(t, b, time.Now().Add(time.Second)))
}
