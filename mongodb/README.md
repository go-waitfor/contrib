# MongoDB probe for Waitfor

Wait for a MongoDB primary to answer a ping. Use Go 1.26 or later.

Migrated from [waitfor-mongodb v2.0.0](https://github.com/go-waitfor/waitfor-mongodb/tree/961b857d70c94ca8c201d2a1ad7b2fc90fb0ef76)
at `961b857d70c94ca8c201d2a1ad7b2fc90fb0ef76`. Replace
`github.com/go-waitfor/waitfor-mongodb/v2` with `github.com/go-waitfor/contrib/mongodb`.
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

    mongodb "github.com/go-waitfor/contrib/mongodb"
    "github.com/go-waitfor/waitfor/v2"
)

func main() {
    runner, err := waitfor.New(mongodb.Use())
    if err != nil {
        log.Fatal(err)
    }
    err = runner.Test(context.Background(), []string{"mongodb://localhost:27017/app?serverSelectionTimeoutMS=2000"},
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
GOWORK=off go -C mongodb build -mod=readonly -o "$bin/waitfor-mongodb" ./cmd/waitfor-mongodb
"$bin/waitfor-mongodb" --timeout 20s --interval 250ms 'mongodb://localhost:27017/app?serverSelectionTimeoutMS=2000'
```

Installation is pending the first release. After publication use

```sh
go get github.com/go-waitfor/contrib/mongodb@v1.0.0
go install github.com/go-waitfor/contrib/mongodb/cmd/waitfor-mongodb@v1.0.0
```

Pass one URI after the [common flags](../CLI.md). Both `mongodb://` and
`mongodb+srv://` retain connection options. Each attempt applies the URI,
connects, pings the primary and disconnects. SRV discovery needs DNS.
Use a trusted CA bundle for TLS in minimal images.

Avoid putting secrets in process arguments on shared hosts. To exercise
a disposable database, set `WAITFOR_MONGODB_TEST_URL` to its connection
string and run `GOWORK=off go -C mongodb test -count=1 ./...`.
Driver validation happens during the attempt. Driver failures exit 1,
while malformed URLs and unregistered schemes exit 2.
