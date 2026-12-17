// Modified from go-waitfor/waitfor-http v2.0.0 to use the contrib import.

package http_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/stretchr/testify/require"

	waithttp "github.com/go-waitfor/contrib/http"
	"github.com/go-waitfor/waitfor/v2"
)

func TestUse(t *testing.T) {
	httpmock.Activate()
	defer httpmock.DeactivateAndReset()

	runner, err := waitfor.New(waithttp.Use())
	require.NoError(t, err)
	require.Equal(t, []string{"http", "https"}, runner.Resources().List())

	endpoints := []string{"http://api.test/", "https://api.test/"}
	for _, endpoint := range endpoints {
		httpmock.RegisterResponder(http.MethodGet, endpoint, httpmock.NewStringResponder(http.StatusOK, "OK"))
	}

	require.NoError(t, runner.Test(t.Context(), endpoints, waitfor.WithAttempts(1)))
}

func TestNewNilURL(t *testing.T) {
	resource, err := waithttp.New(nil)
	require.Nil(t, resource)
	require.ErrorIs(t, err, waitfor.ErrInvalidArgument)
}

func TestHTTPStatus(t *testing.T) {
	for _, code := range []int{200, 301, 399, 400, 404, 500} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			httpmock.Activate()
			defer httpmock.DeactivateAndReset()

			u := &url.URL{Scheme: "https", Host: "api.test", Path: "/health"}
			httpmock.RegisterResponder(http.MethodGet, u.String(), httpmock.NewStringResponder(code, ""))
			resource, err := waithttp.New(u)
			require.NoError(t, err)

			err = resource.Test(t.Context())
			if code < http.StatusBadRequest {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, http.StatusText(code))
			}
		})
	}
}

func TestNetworkError(t *testing.T) {
	httpmock.Activate()
	defer httpmock.DeactivateAndReset()

	endpoint := "http://unreachable.test/"
	failure := errors.New("network error")
	httpmock.RegisterResponder(http.MethodGet, endpoint, httpmock.NewErrorResponder(failure))

	runner, err := waitfor.New(waithttp.Use())
	require.NoError(t, err)
	err = runner.Test(t.Context(), []string{endpoint}, waitfor.WithAttempts(1))
	require.ErrorIs(t, err, waitfor.ErrWait)
	require.ErrorIs(t, err, failure)
}

func TestRequestCancellation(t *testing.T) {
	httpmock.Activate()
	defer httpmock.DeactivateAndReset()

	u := &url.URL{Scheme: "http", Host: "api.test", Path: "/"}
	resource, err := waithttp.New(u)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	httpmock.RegisterResponder(http.MethodGet, u.String(), func(req *http.Request) (*http.Response, error) {
		cancel()
		return nil, req.Context().Err()
	})
	require.ErrorIs(t, resource.Test(ctx), context.Canceled)
}
