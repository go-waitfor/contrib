package postgres_test

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"github.com/go-waitfor/contrib/postgres"
	"github.com/go-waitfor/waitfor/v2"
	"github.com/stretchr/testify/require"
)

// Speak just enough of the PostgreSQL protocol to observe the actual startup
// parameters, ping and Terminate message without installing a server.
func TestPingAndClose(t *testing.T) {
	for _, scheme := range []string{"postgres", "postgresql"} {
		t.Run(scheme, func(t *testing.T) {
			ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
			require.NoError(t, err)
			defer func() { _ = ln.Close() }()
			deadline := time.Now().Add(5 * time.Second)
			require.NoError(t, ln.SetDeadline(deadline))
			ctx, cancel := context.WithDeadline(t.Context(), deadline)
			defer cancel()
			location := scheme + "://test@" + ln.Addr().String() + "/app?sslmode=disable&application_name=ready%20check&connect_timeout=3"
			runner, err := waitfor.New(postgres.Use())
			require.NoError(t, err)
			done := make(chan error, 1)
			go func() { done <- runner.Test(ctx, []string{location}, waitfor.WithAttempts(1)) }()
			c, err := ln.Accept()
			require.NoError(t, err)
			defer func() { _ = c.Close() }()
			require.NoError(t, c.SetDeadline(deadline))
			read := func(n int) string {
				t.Helper()
				b := make([]byte, n)
				_, err := io.ReadFull(c, b)
				require.NoError(t, err)
				return string(b)
			}
			size := binary.BigEndian.Uint32([]byte(read(4)))
			require.True(t, size >= 8 && size < 65536)
			startup := read(int(size) - 4)
			for _, param := range []string{"user\x00test\x00", "database\x00app\x00", "application_name\x00ready check\x00"} {
				require.Contains(t, startup, param)
			}
			const ready = "Z\x00\x00\x00\x05I"
			const authenticated = "R\x00\x00\x00\x08\x00\x00\x00\x00"
			const emptyQuery = "I\x00\x00\x00\x04"
			_, err = io.WriteString(c, authenticated+ready)
			require.NoError(t, err)
			require.Equal(t, "Q\x00\x00\x00\x06;\x00", read(7))
			_, err = io.WriteString(c, emptyQuery+ready)
			require.NoError(t, err)
			require.Equal(t, "X\x00\x00\x00\x04", read(5))
			_, err = c.Read(make([]byte, 1))
			require.ErrorIs(t, err, io.EOF)
			select {
			case err := <-done:
				require.NoError(t, err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		})
	}
}
