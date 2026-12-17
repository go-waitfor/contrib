package mysql_test

import (
	"testing"

	"github.com/go-waitfor/contrib/mysql"
	"github.com/go-waitfor/waitfor/v2"
	"github.com/stretchr/testify/require"
)

func TestInvalidConfigurationBeforeAttempts(t *testing.T) {
	runner, err := waitfor.New(mysql.Use())
	require.NoError(t, err)
	results, err := runner.Check(t.Context(), []string{"mysql://user:secret@localhost/app?timeout=private"}, waitfor.WithAttempts(1))
	require.ErrorIs(t, err, waitfor.ErrInvalidArgument)
	require.Zero(t, results[0].Attempts)
	require.NotContains(t, err.Error(), "secret")
	require.NotContains(t, err.Error(), "private")
}
