// Modified from go-waitfor/waitfor-postgres v2.0.0 to use the contrib import.

package postgres_test

import (
	"context"
	"net"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/go-waitfor/contrib/postgres"
	"github.com/go-waitfor/waitfor/v2"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestUse(t *testing.T) {
	runner, err := waitfor.New(postgres.Use())
	require.NoError(t, err)
	require.Equal(t, []string{"postgres", "postgresql"}, runner.Resources().List())

	for _, scheme := range []string{"postgres", "postgresql"} {
		t.Run(scheme, func(t *testing.T) {
			// An out-of-range port exercises URL parsing without dialing a server.
			location := scheme + "://usr:secret@127.0.0.1:65536/db?sslmode=disable"
			results, err := runner.Check(t.Context(), []string{location}, waitfor.WithAttempts(1))
			require.ErrorIs(t, err, waitfor.ErrWait)
			require.Len(t, results, 1)
			require.Equal(t, 1, results[0].Attempts)
			var addrErr *net.AddrError
			require.ErrorAs(t, err, &addrErr)
			require.NotContains(t, err.Error(), "secret")
			require.NotContains(t, err.Error(), "sslmode")
		})
	}
}

func TestMalformedURL(t *testing.T) {
	runner, err := waitfor.New(postgres.Use())
	require.NoError(t, err)

	results, err := runner.Check(t.Context(), []string{"postgres://localhost:bad/db"})
	require.ErrorIs(t, err, waitfor.ErrWait)
	require.Len(t, results, 1)
	require.Zero(t, results[0].Attempts)
}

func TestNewNilURL(t *testing.T) {
	resource, err := postgres.New(nil)
	require.ErrorIs(t, err, waitfor.ErrInvalidArgument)
	require.Nil(t, resource)
}

func TestCanceled(t *testing.T) {
	u, err := url.Parse("postgres://localhost:5432/testdb")
	require.NoError(t, err)
	resource, err := postgres.New(u)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, resource.Test(ctx), context.Canceled)
}

func TestPostgresIntegration(t *testing.T) {
	location := os.Getenv("WAITFOR_POSTGRES_TEST_URL")
	if location == "" {
		t.Skip("set WAITFOR_POSTGRES_TEST_URL to run against PostgreSQL")
	}
	u, err := url.Parse(location)
	if err != nil {
		t.Fatal("invalid WAITFOR_POSTGRES_TEST_URL")
	}
	runner, err := waitfor.New(postgres.Use())
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	for _, scheme := range []string{"postgres", "postgresql"} {
		u.Scheme = scheme
		if err := runner.Test(ctx, []string{u.String()}, waitfor.WithAttempts(1)); err != nil {
			t.Fatalf("%s ping failed: %v", scheme, err)
		}
	}

	u.Path = "/waitfor_missing_database"
	err = runner.Test(ctx, []string{u.String()}, waitfor.WithAttempts(1))
	var dbErr *pq.Error
	require.ErrorAs(t, err, &dbErr)
	require.Equal(t, pq.ErrorCode("3D000"), dbErr.Code) // invalid_catalog_name
}
