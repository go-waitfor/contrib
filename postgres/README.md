# PostgreSQL probe for Waitfor

Wait for PostgreSQL to accept a ping. Use Go 1.26 or later.

Migrated from [waitfor-postgres v2.0.0](https://github.com/go-waitfor/waitfor-postgres/tree/7a25d762d034b40464783601d49450c3d448589a)
at `7a25d762d034b40464783601d49450c3d448589a`. Replace
`github.com/go-waitfor/waitfor-postgres/v2` with `github.com/go-waitfor/contrib/postgres`.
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

    postgres "github.com/go-waitfor/contrib/postgres"
    "github.com/go-waitfor/waitfor/v2"
)

func main() {
    runner, err := waitfor.New(postgres.Use())
    if err != nil {
        log.Fatal(err)
    }
    err = runner.Test(context.Background(), []string{"postgresql://user@localhost/app?sslmode=verify-full&connect_timeout=3"},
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
GOWORK=off go -C postgres build -mod=readonly -o "$bin/waitfor-postgres" ./cmd/waitfor-postgres
"$bin/waitfor-postgres" --timeout 20s --interval 250ms 'postgresql://user@localhost/app?sslmode=verify-full&connect_timeout=3'
```

Installation is pending the first release. After publication use

```sh
go get github.com/go-waitfor/contrib/postgres@v1.0.0
go install github.com/go-waitfor/contrib/postgres/cmd/waitfor-postgres@v1.0.0
```

Pass one URL after the [common flags](../CLI.md). Both `postgres://` and
`postgresql://` pass the complete URL to lib/pq. Each attempt opens one
connection, pings and closes it. Cancellation and the overall wait deadline
interrupt dialing, SSL negotiation, startup and ping. A shorter
`connect_timeout` still limits connection setup. For certificate verification,
provide the trusted CA file with `sslrootcert` and use `sslmode=verify-full`.

Avoid putting secrets in process arguments on shared hosts. To exercise
a disposable database, set `WAITFOR_POSTGRES_TEST_URL` to its connection
string and run `GOWORK=off go -C postgres test -count=1 ./...`. The database
`waitfor_missing_database` must be absent.
Driver failures during a probe exit 1. Malformed URLs, unregistered
schemes and unsupported driver environment settings exit 2, even with
`--quiet`. Unset the following variables before probing with lib/pq v1.10.9,
including any set to an empty string.

- `PGHOSTADDR`, `PGSERVICE`, `PGSERVICEFILE`, `PGREALM`
- `PGREQUIRESSL`, `PGSSLCRL`, `PGREQUIREPEER`, `PGKRBSRVNAME`, `PGGSSLIB`
- `PGSYSCONFDIR`, `PGLOCALEDIR`

The probe reports these settings as permanent errors matching
`waitfor.ErrInvalidArgument` before dialing. Supported environment settings
still supply defaults, and explicit URL options take precedence.
