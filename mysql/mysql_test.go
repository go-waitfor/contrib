// Modified from go-waitfor/waitfor-mysql v2.0.0 to use the contrib import.

package mysql_test

import (
	"context"
	"net"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/go-waitfor/contrib/mysql"
	"github.com/go-waitfor/waitfor/v2"
	"github.com/stretchr/testify/require"
)

func TestUse(t *testing.T) {
	runner, err := waitfor.New(mysql.Use())
	require.NoError(t, err)
	require.Equal(t, []string{"mysql"}, runner.Resources().List())

	resource, err := runner.Resources().Resolve("mysql://localhost:3306/test")
	require.NoError(t, err)
	require.IsType(t, &mysql.MySQL{}, resource)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, resource.Test(ctx), context.Canceled)
}

func TestNewInvalidURL(t *testing.T) {
	resource, err := mysql.New(nil)
	require.ErrorIs(t, err, waitfor.ErrInvalidArgument)
	require.Nil(t, resource)

	for _, location := range []string{
		"mysql:opaque",
		"mysql://localhost:999999/db",
		"mysql://localhost/db?timeout=%zz",
		"mysql://localhost/db?strict=true",
		"mysql://user:password@localhost/db?parseTime=private",
	} {
		u, err := url.Parse(location)
		require.NoError(t, err)
		resource, err := mysql.New(u)
		require.ErrorIs(t, err, waitfor.ErrInvalidArgument)
		require.Nil(t, resource)
		require.NotContains(t, err.Error(), "password")
		require.NotContains(t, err.Error(), "private")
	}
}

func TestConnectionFailure(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := listener.Addr().String()
	require.NoError(t, listener.Close())

	runner, err := waitfor.New(mysql.Use())
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	results, err := runner.Check(ctx, []string{"mysql://user:password@" + addr + "/db?timeout=1s"}, waitfor.WithAttempts(1))
	require.ErrorIs(t, err, waitfor.ErrWait)
	require.NotContains(t, err.Error(), "password")
	require.NotContains(t, err.Error(), "timeout=")
	require.Len(t, results, 1)
	require.Equal(t, 1, results[0].Attempts)
	var opErr *net.OpError
	require.ErrorAs(t, err, &opErr)
}

func TestMySQLIntegration(t *testing.T) {
	location := os.Getenv("WAITFOR_MYSQL_TEST_URL")
	if location == "" {
		t.Skip("set WAITFOR_MYSQL_TEST_URL to test with a running MySQL server")
	}

	runner, err := waitfor.New(mysql.Use())
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	require.NoError(t, runner.Test(ctx, []string{location}, waitfor.WithAttempts(3), waitfor.WithInterval(time.Second)))
}
