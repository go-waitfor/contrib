// Modified from go-waitfor/waitfor-proc v2.0.0 to use the contrib import.

package proc_test

import (
	"context"
	"net/url"
	"os"
	"testing"

	"github.com/mitchellh/go-ps"
	"github.com/stretchr/testify/require"

	"github.com/go-waitfor/contrib/proc"
	"github.com/go-waitfor/waitfor/v2"
)

func TestUse(t *testing.T) {
	runner, err := waitfor.New(proc.Use())
	require.NoError(t, err)
	require.Equal(t, []string{"proc"}, runner.Resources().List())

	// The test process stays alive throughout the check. Use the name the OS
	// reports because executable names can be truncated or include .exe.
	current, err := ps.FindProcess(os.Getpid())
	require.NoError(t, err)
	require.NotNil(t, current)
	require.NotEmpty(t, current.Executable())

	location := "proc://" + current.Executable()
	require.NoError(t, runner.Test(t.Context(), []string{location}, waitfor.WithAttempts(1)))
}

func TestNewNilURL(t *testing.T) {
	resource, err := proc.New(nil)
	require.Nil(t, resource)
	require.ErrorIs(t, err, waitfor.ErrInvalidArgument)
}

func TestProcessMissing(t *testing.T) {
	runner, err := waitfor.New(proc.Use())
	require.NoError(t, err)
	err = runner.Test(t.Context(), []string{"proc://waitfor-missing-test-process"}, waitfor.WithAttempts(1))
	require.ErrorIs(t, err, waitfor.ErrWait)
	require.ErrorContains(t, err, "process not found: waitfor-missing-test-process")
}

func TestProcessCanceled(t *testing.T) {
	resource, err := proc.New(&url.URL{Scheme: "proc", Host: "test"})
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, resource.Test(ctx), context.Canceled)
}
