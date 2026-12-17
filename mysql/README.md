# MySQL probe for Waitfor

Wait for a MySQL URL to accept a ping (default localhost:3306). Use Go 1.26 or later.

Migrated from [waitfor-mysql v2.0.0](https://github.com/go-waitfor/waitfor-mysql/tree/71f93f8f9d75989a559cfb31d13d3dffc8b05bca)
at `71f93f8f9d75989a559cfb31d13d3dffc8b05bca`. Replace
`github.com/go-waitfor/waitfor-mysql/v2` with `github.com/go-waitfor/contrib/mysql`.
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

    mysql "github.com/go-waitfor/contrib/mysql"
    "github.com/go-waitfor/waitfor/v2"
)

func main() {
    runner, err := waitfor.New(mysql.Use())
    if err != nil {
        log.Fatal(err)
    }
    err = runner.Test(context.Background(), []string{"mysql://user@localhost/app?timeout=2s&parseTime=true"},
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
GOWORK=off go -C mysql build -mod=readonly -o "$bin/waitfor-mysql" ./cmd/waitfor-mysql
"$bin/waitfor-mysql" --timeout 20s --interval 250ms 'mysql://user@localhost/app?timeout=2s&parseTime=true'
```

Installation is pending the first release. After publication use

```sh
go get github.com/go-waitfor/contrib/mysql@v1.0.0
go install github.com/go-waitfor/contrib/mysql/cmd/waitfor-mysql@v1.0.0
```

Pass one URL after the [common flags](../CLI.md). Each attempt pings
with a fresh database handle and closes it on return.

```text
mysql://[username[:password]@][host[:port]][/database][?parameters]
```

The default TCP address is `localhost:3306`. Use brackets around IPv6
addresses. Percent-encode reserved characters in credentials and database
names. The driver receives the decoded values.

```text
mysql://localhost:3306
mysql://user:password@localhost/mydb
mysql://user:p%40ssword@[::1]:3307/mydb?timeout=5s&parseTime=true
```

Use [go-sql-driver/mysql parameters](https://github.com/go-sql-driver/mysql#parameters)
in the query string. The removed `strict` option is unsupported. Invalid
configuration returns an error matching `waitfor.ErrInvalidArgument` before
the first connection attempt. Check readiness errors with `errors.Is(err,
waitfor.ErrWait)`. Avoid logging raw URLs or individual result fields, which
may include credentials. When using TLS in a minimal Linux container,
mount a trusted CA bundle and set `SSL_CERT_FILE` to its path.

Avoid putting secrets in process arguments on shared hosts. To exercise
a disposable database, set `WAITFOR_MYSQL_TEST_URL` to its connection
string and run `GOWORK=off go -C mysql test -count=1 ./...`.
