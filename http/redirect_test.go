package http_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	waithttp "github.com/go-waitfor/contrib/http"
	"github.com/go-waitfor/waitfor/v2"
	"github.com/stretchr/testify/require"
)

func TestRedirectAndRetry(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method: %s", r.Method)
		}
		switch r.URL.RequestURI() {
		case "/start":
			http.Redirect(w, r, "/ready?id=a%2Fb", http.StatusFound)
		case "/ready?id=a%2Fb":
			if hits.Add(1) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.WriteHeader(399)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	runner, err := waitfor.New(waithttp.Use())
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	results, err := runner.Check(ctx, []string{server.URL + "/start"}, waitfor.WithAttempts(2), waitfor.WithInterval(time.Millisecond))
	require.NoError(t, err)
	require.Equal(t, 2, results[0].Attempts)
	require.EqualValues(t, 2, hits.Load())
	require.ErrorIs(t, runner.Test(ctx, []string{server.URL + "/missing"}, waitfor.WithAttempts(1)), waitfor.ErrWait)
	results, err = runner.Check(ctx, []string{"http://127.0.0.1:bad"})
	require.ErrorIs(t, err, waitfor.ErrWait)
	require.Zero(t, results[0].Attempts)
}
