package postgres_test

import (
	"context"
	"net"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/go-waitfor/contrib/postgres"
	"github.com/go-waitfor/waitfor/v2"
	"github.com/stretchr/testify/require"
)

func TestDriverEnvironment(t *testing.T) {
	// Isolate these checks from the developer's own lib/pq settings.
	if os.Getenv("WAITFOR_ENV_CHILD") != "1" {
		exe, err := os.Executable()
		require.NoError(t, err)
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestDriverEnvironment$")
		cmd.Env = []string{"WAITFOR_ENV_CHILD=1", "GORACE=atexit_sleep_ms=0"}
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return
	}

	ln := listen(t)
	target := "postgresql://test:secret@" + ln.Addr().String() + "/app?application_name=private"
	resource := probe(t, target)
	runner, err := waitfor.New(postgres.Use())
	require.NoError(t, err)
	for _, key := range []string{
		"PGHOSTADDR", "PGSERVICE", "PGSERVICEFILE", "PGREALM", "PGREQUIRESSL",
		"PGSSLCRL", "PGREQUIREPEER", "PGKRBSRVNAME", "PGGSSLIB", "PGSYSCONFDIR", "PGLOCALEDIR",
	} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "secret")
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			err := resource.Test(ctx)
			require.ErrorIs(t, err, waitfor.ErrInvalidArgument)
			require.Contains(t, err.Error(), key)
			require.NotContains(t, err.Error(), "secret")
			require.NotContains(t, err.Error(), "private")
			results, err := runner.Check(ctx, []string{target}, waitfor.WithAttempts(3), waitfor.WithInterval(time.Millisecond))
			require.ErrorIs(t, err, waitfor.ErrInvalidArgument)
			require.Len(t, results, 1)
			require.Equal(t, 1, results[0].Attempts)
			require.Equal(t, "secret", os.Getenv(key))
		})
	}
	t.Run("empty", func(t *testing.T) {
		t.Setenv("PGSERVICE", "")
		require.ErrorIs(t, resource.Test(t.Context()), waitfor.ErrInvalidArgument)
	})
	require.NoError(t, ln.SetDeadline(time.Now().Add(50*time.Millisecond)))
	c, err := ln.Accept()
	if err == nil {
		_ = c.Close()
		t.Fatal("unexpected connection")
	}
	var netErr net.Error
	require.ErrorAs(t, err, &netErr)
	require.True(t, netErr.Timeout())

	// The driver must use the environment SSL mode and prefer the URL's
	// application name. acceptPacket checks both on the wire.
	t.Setenv("PGSSLMODE", "disable")
	t.Setenv("PGAPPNAME", "from environment")
	t.Setenv("PGUNKNOWN", "ignored")
	ln = listen(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runner.Test(ctx, []string{location(ln, "")}, waitfor.WithAttempts(1)) }()
	finishPing(t, acceptPacket(t, ln, "ping"))
	require.NoError(t, await(t, done, time.Now().Add(time.Second)))
}
