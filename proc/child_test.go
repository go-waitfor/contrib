package proc_test

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/go-waitfor/contrib/proc"
	"github.com/go-waitfor/waitfor/v2"
	"github.com/mitchellh/go-ps"
	"github.com/stretchr/testify/require"
)

func TestExactProcessName(t *testing.T) {
	if os.Getenv("WAITFOR_PROC_CHILD") == "1" {
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	// Launch this test under a unique name longer than the Linux comm limit.
	name := fmt.Sprintf("wf%x-long-name", rand.Text()[:6])
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(t.TempDir(), name)
	image, err := os.Executable()
	require.NoError(t, err)
	data, err := os.ReadFile(image)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0700))
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, path, "-test.run=^TestExactProcessName$")
	child.Env = append(os.Environ(), "WAITFOR_PROC_CHILD=1")
	stdin, err := child.StdinPipe()
	require.NoError(t, err)
	require.NoError(t, child.Start())
	defer func() { _ = stdin.Close(); require.NoError(t, child.Wait()) }()
	current, err := ps.FindProcess(child.Process.Pid)
	require.NoError(t, err)
	require.NotNil(t, current)
	reported := current.Executable()
	require.NotEmpty(t, reported)
	if runtime.GOOS == "linux" {
		require.Equal(t, name[:15], reported)
	}
	runner, err := waitfor.New(proc.Use())
	require.NoError(t, err)
	check := func(n string) error { return runner.Test(ctx, []string{"proc://" + n}, waitfor.WithAttempts(1)) }
	require.NoError(t, check(reported))
	require.ErrorIs(t, check(reported[:len(reported)-1]), waitfor.ErrWait)
	if name != reported {
		require.ErrorIs(t, check(name), waitfor.ErrWait)
	}
}
