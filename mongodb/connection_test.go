package mongodb_test

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"

	"github.com/go-waitfor/contrib/mongodb"
	"github.com/go-waitfor/waitfor/v2"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/x/mongo/driver/dns"
	"go.mongodb.org/mongo-driver/x/mongo/driver/topology"
)

func TestSRVOptions(t *testing.T) {
	// Replace both lookups for this synchronous parse, before any client starts.
	previous := dns.DefaultResolver
	t.Cleanup(func() { dns.DefaultResolver = previous })
	var txt, service, protocol, domain string
	dns.DefaultResolver = &dns.Resolver{
		LookupTXT: func(host string) ([]string, error) { txt = host; return nil, nil },
		LookupSRV: func(s, p, h string) (string, []*net.SRV, error) {
			service, protocol, domain = s, p, h
			return "", nil, errors.New("test lookup failed")
		},
	}
	runner, err := waitfor.New(mongodb.Use())
	require.NoError(t, err)
	probe, err := runner.Resources().Resolve("mongodb+srv://db.example.test/app?srvServiceName=custom")
	require.NoError(t, err)
	require.Empty(t, txt)
	require.Empty(t, service)
	require.ErrorContains(t, probe.Test(t.Context()), "test lookup failed")
	require.Equal(t, "db.example.test", txt)
	require.Equal(t, txt, domain)
	require.Equal(t, "custom", service)
	require.Equal(t, "tcp", protocol)
}

func TestUnavailable(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	runner, err := waitfor.New(mongodb.Use())
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err = runner.Test(ctx, []string{"mongodb://" + addr + "/db?serverSelectionTimeoutMS=100"}, waitfor.WithAttempts(1))
	require.ErrorIs(t, err, waitfor.ErrWait)
	var selection topology.ServerSelectionError
	require.ErrorAs(t, err, &selection)
	require.NoError(t, ctx.Err())
}

func TestMongoDBIntegration(t *testing.T) {
	location := os.Getenv("WAITFOR_MONGODB_TEST_URL")
	if location == "" {
		t.Skip("set WAITFOR_MONGODB_TEST_URL to run against MongoDB")
	}
	runner, err := waitfor.New(mongodb.Use())
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if err := runner.Test(ctx, []string{location}, waitfor.WithAttempts(1)); err != nil {
		t.Fatal("MongoDB ping failed")
	}
}

// Stall the handshake longer than server selection. The monitoring socket
// must close on disconnect, well before its own connection timeout.
func TestDisconnectAfterFailedPing(t *testing.T) {
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()
	deadline := time.Now().Add(5 * time.Second)
	require.NoError(t, ln.SetDeadline(deadline))
	runner, err := waitfor.New(mongodb.Use())
	require.NoError(t, err)
	ctx, cancel := context.WithDeadline(t.Context(), deadline)
	defer cancel()
	location := "mongodb://" + ln.Addr().String() + "/?appName=waitfor-probe&connectTimeoutMS=15000&serverSelectionTimeoutMS=500"
	done := make(chan error, 1)
	go func() { done <- runner.Test(ctx, []string{location}, waitfor.WithAttempts(1)) }()
	conn, err := ln.Accept()
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	require.NoError(t, conn.SetDeadline(deadline))
	hello, err := io.ReadAll(io.LimitReader(conn, 1<<20))
	require.NoError(t, err)
	require.Less(t, len(hello), 1<<20)
	require.Contains(t, string(hello), "waitfor-probe")
	select {
	case err := <-done:
		require.ErrorIs(t, err, waitfor.ErrWait)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
