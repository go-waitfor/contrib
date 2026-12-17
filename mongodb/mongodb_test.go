// Modified from go-waitfor/waitfor-mongodb v2.0.0 to use the contrib import.

package mongodb_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/go-waitfor/contrib/mongodb"
	"github.com/go-waitfor/waitfor/v2"
)

func TestUse(t *testing.T) {
	runner, err := waitfor.New(mongodb.Use())
	require.NoError(t, err)
	assert.Equal(t, []string{"mongodb", "mongodb+srv"}, runner.Resources().List())

	for _, location := range []string{"mongodb://localhost/db", "mongodb+srv://db.example.org/db"} {
		resource, err := runner.Resources().Resolve(location)
		require.NoError(t, err)
		assert.IsType(t, &mongodb.Mongo{}, resource)
	}
}

func TestNewNilURL(t *testing.T) {
	_, err := mongodb.New(nil)
	assert.ErrorIs(t, err, waitfor.ErrInvalidArgument)
}

func TestInvalidConnectionOption(t *testing.T) {
	runner, err := waitfor.New(mongodb.Use())
	require.NoError(t, err)

	// The driver rejects this option before trying to connect to a server.
	location := "mongodb://user:secret@localhost/db?connectTimeoutMS=invalid"
	results, err := runner.Check(t.Context(), []string{location}, waitfor.WithAttempts(1))
	require.ErrorIs(t, err, waitfor.ErrWait)
	assert.NotContains(t, err.Error(), "secret")
	assert.NotContains(t, err.Error(), "connectTimeoutMS")
	require.Len(t, results, 1)
	assert.Equal(t, 1, results[0].Attempts)
	require.Error(t, results[0].Err)
	assert.ErrorIs(t, err, results[0].Err)
}

func TestCanceledWait(t *testing.T) {
	runner, err := waitfor.New(mongodb.Use())
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	results, err := runner.Check(ctx, []string{"mongodb://localhost/db"})
	require.ErrorIs(t, err, context.Canceled)
	require.Len(t, results, 1)
	assert.Zero(t, results[0].Attempts)
}
