# HTTP probe for Waitfor

Wait for an HTTP or HTTPS GET to return a final status from 200 through 399. Use Go 1.26 or later.

Migrated from [waitfor-http v2.0.0](https://github.com/go-waitfor/waitfor-http/tree/cf9a8a9ff77c6b5694c3890e79d3b17e251ef7a0)
at `cf9a8a9ff77c6b5694c3890e79d3b17e251ef7a0`. Replace
`github.com/go-waitfor/waitfor-http/v2` with `github.com/go-waitfor/contrib/http`.
Original work by Tim Voronov and upstream contributors under the
[Apache 2.0 license](LICENSE). Contrib adapted the module path, tests and
documentation and added the standalone command. See [NOTICE](NOTICE).

Keep the Waitfor v2 calls and register the probe explicitly.

```go
package main

import (
    "context"
    "log"
    "time"

    waithttp "github.com/go-waitfor/contrib/http"
    "github.com/go-waitfor/waitfor/v2"
)

func main() {
    runner, err := waitfor.New(waithttp.Use())
    if err != nil {
        log.Fatal(err)
    }
    err = runner.Test(context.Background(), []string{"http://127.0.0.1:8080/health?ready=true"},
        waitfor.WithMaxElapsedTime(20*time.Second), waitfor.WithAttempts(5))
    if err != nil {
        log.Fatal("resource unavailable")
    }
}
```

## Standalone command

Build from the repository root and substitute a reachable target.

```sh
bin=$(mktemp -d)
GOWORK=off go -C http build -mod=readonly -o "$bin/waitfor-http" ./cmd/waitfor-http
"$bin/waitfor-http" --timeout 20s --interval 250ms 'http://127.0.0.1:8080/health?ready=true'
```

Installation is pending the first release. After publication use

```sh
go get github.com/go-waitfor/contrib/http@v1.0.0
go install github.com/go-waitfor/contrib/http/cmd/waitfor-http@v1.0.0
```

Pass one URL after the [common flags](../CLI.md). Go follows redirects
with its default client policy. Each attempt sends GET with the caller's
context and closes the response body. Only final status codes from 200 through 399 succeed.
HTTPS needs system trust roots. In a minimal Linux image, mount a trusted
PEM bundle read-only and point `SSL_CERT_FILE` at it.
