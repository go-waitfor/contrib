# Process probe for Waitfor

Wait for an exact OS-reported executable name (including any extension). Use Go 1.26 or later.

Migrated from [waitfor-proc v2.0.0](https://github.com/go-waitfor/waitfor-proc/tree/cf992c7ce7e0909ce17fbbee49d85e850985e177)
at `cf992c7ce7e0909ce17fbbee49d85e850985e177`. Replace
`github.com/go-waitfor/waitfor-proc/v2` with `github.com/go-waitfor/contrib/proc`.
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

    proc "github.com/go-waitfor/contrib/proc"
    "github.com/go-waitfor/waitfor/v2"
)

func main() {
    runner, err := waitfor.New(proc.Use())
    if err != nil {
        log.Fatal(err)
    }
    err = runner.Test(context.Background(), []string{"proc://worker"},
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
GOWORK=off go -C proc build -mod=readonly -o "$bin/waitfor-proc" ./cmd/waitfor-proc
"$bin/waitfor-proc" --timeout 20s --interval 250ms 'worker'
```

Installation is pending the first release. After publication use

```sh
go get github.com/go-waitfor/contrib/proc@v1.0.0
go install github.com/go-waitfor/contrib/proc/cmd/waitfor-proc@v1.0.0
```

Pass one executable name after the [common flags](../CLI.md). Use `waitfor-proc -- -worker`
for a leading dash. Paths are invalid. A backslash is literal on Unix, so
`waitfor-proc 'wf\worker'` checks that exact name. Windows rejects both
`/` and `\` as path separators. The Go probe
compares the URL host with the executable name from go-ps, case sensitively.
Linux typically reports only the first 15 bytes. Include `.exe` where
Windows reports it. A container sees processes in its PID namespace
subject to permissions. Run the probe alongside the target in the same
PID namespace. A match alone says nothing about service readiness.
