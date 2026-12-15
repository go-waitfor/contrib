// Adapted from go-waitfor/waitfor-fs v2.0.0 for contrib with isolated
// fixtures and additional runner, error and retry coverage.

package fs_test

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/go-waitfor/contrib/fs"
	"github.com/go-waitfor/waitfor/v2"
)

func TestUse(t *testing.T) {
	runner, err := waitfor.New(fs.Use())
	require.NoError(t, err)
	assert.Equal(t, "file", fs.Scheme)
	assert.Equal(t, []string{"file"}, runner.Resources().List())

	dir := t.TempDir()
	name := filepath.Join(dir, "ready")
	locations := []string{"file://" + dir, "file://" + name}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	results, err := runner.Check(ctx, locations, waitfor.WithAttempts(1))
	require.ErrorIs(t, err, waitfor.ErrWait)
	assert.ErrorIs(t, err, os.ErrNotExist)
	require.Len(t, results, 2)
	for i, result := range results {
		assert.Equal(t, locations[i], result.Resource)
		assert.Equal(t, 1, result.Attempts)
	}
	assert.NoError(t, results[0].Err)
	assert.ErrorIs(t, results[1].Err, os.ErrNotExist)

	require.NoError(t, os.WriteFile(name, nil, 0600))
	require.NoError(t, runner.Test(ctx, locations, waitfor.WithAttempts(1)))
}

func TestReadyOnRetry(t *testing.T) {
	t.Chdir(t.TempDir())
	const location = "file://./ready"
	runner, err := waitfor.New(fs.Use())
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	var observed []waitfor.Attempt
	var writeErr error
	results, err := runner.Check(ctx, []string{location},
		waitfor.WithAttempts(2),
		waitfor.WithInterval(time.Millisecond),
		waitfor.WithAttemptObserver(func(attempt waitfor.Attempt) {
			observed = append(observed, attempt)
			writeErr = os.WriteFile("ready", nil, 0600)
		}),
	)

	require.Len(t, observed, 1)
	assert.Equal(t, location, observed[0].Resource)
	assert.Equal(t, 1, observed[0].Number)
	assert.ErrorIs(t, observed[0].Err, os.ErrNotExist)
	require.NoError(t, writeErr)
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, location, results[0].Resource)
	assert.Equal(t, 2, results[0].Attempts)
	assert.NoError(t, results[0].Err)
}

func newFile(t *testing.T, location string) *fs.File {
	t.Helper()
	u, err := url.Parse(location)
	require.NoError(t, err)
	r, err := fs.New(u)
	require.NoError(t, err)
	file, ok := r.(*fs.File)
	require.True(t, ok)
	return file
}

func TestFile(t *testing.T) {
	t.Chdir(t.TempDir())
	file := newFile(t, "file://./ready")
	err := file.Test(t.Context())
	require.ErrorIs(t, err, os.ErrNotExist)
	var pathErr *os.PathError
	require.ErrorAs(t, err, &pathErr)

	require.NoError(t, os.WriteFile("ready", nil, 0600))
	require.NoError(t, file.Test(t.Context()))
	require.NoError(t, newFile(t, "file://./").Test(t.Context()))
}

func TestFileContext(t *testing.T) {
	file := newFile(t, "file://"+filepath.Join(t.TempDir(), "missing"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	assert.Equal(t, context.Canceled, file.Test(ctx))

	expired, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stop()
	assert.Equal(t, context.DeadlineExceeded, file.Test(expired))
}

func TestNew(t *testing.T) {
	_, err := fs.New(nil)
	assert.ErrorIs(t, err, waitfor.ErrInvalidArgument)

	// Direct construction defers the filesystem check even for these URLs.
	t.Chdir(t.TempDir())
	for _, location := range []string{"file://", "http://example.com/test"} {
		file := newFile(t, location)
		var pathErr *os.PathError
		assert.ErrorAs(t, file.Test(t.Context()), &pathErr)
	}
}

func TestUnregisteredScheme(t *testing.T) {
	runner, err := waitfor.New(fs.Use())
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	results, err := runner.Check(ctx, []string{"http://example.com/test"}, waitfor.WithAttempts(1))
	require.ErrorIs(t, err, waitfor.ErrWait)
	require.Len(t, results, 1)
	assert.ErrorIs(t, results[0].Err, waitfor.ErrResourceNotFound)
	assert.Zero(t, results[0].Attempts)
}
