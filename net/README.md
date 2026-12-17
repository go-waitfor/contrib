# Network probe for Waitfor

Check TCP, Unix stream sockets or verified TLS connections. Use Go 1.26.1 or later.

Migrated from [waitfor-net draft PR #1](https://github.com/go-waitfor/waitfor-net/tree/a3bb58b572b6efa328ecf788ff9efddf80198be5)
at `a3bb58b572b6efa328ecf788ff9efddf80198be5`. Replace
`github.com/go-waitfor/waitfor-net` with `github.com/go-waitfor/contrib/net`.
Original work by Tim Voronov under the
[MIT license](LICENSE). Contrib adapted the module path, tests and
documentation and added the standalone command. See [NOTICE](NOTICE).

Keep the Waitfor v2 calls and register the probe explicitly.

```go
package main

import (
    "context"
    "log"
    "time"

    waitnet "github.com/go-waitfor/contrib/net"
    "github.com/go-waitfor/waitfor/v2"
)

func main() {
    runner, err := waitfor.New(waitnet.Use())
    if err != nil {
        log.Fatal(err)
    }
    err = runner.Test(context.Background(), []string{"tcp://localhost:5432?timeout=2s"},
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
GOWORK=off go -C net build -mod=readonly -o "$bin/waitfor-net" ./cmd/waitfor-net
"$bin/waitfor-net" --timeout 20s --interval 250ms 'tcp://localhost:5432?timeout=2s'
```

Installation is pending the first release. After publication use

```sh
go get github.com/go-waitfor/contrib/net@v1.0.0
go install github.com/go-waitfor/contrib/net/cmd/waitfor-net@v1.0.0
```

Pass one URL after the [common flags](../CLI.md). For example, try
`waitfor-net unix:///tmp/application.sock` or
`waitfor-net 'tls://127.0.0.1:8443?server_name=api.internal'`.
Minimal images have no bundled trust roots. Mount a trusted PEM bundle
read-only and set `SSL_CERT_FILE` to its path on Linux. A successful dial
establishes transport readiness only.

For a single attempt, pass a parsed `*url.URL` to `waitnet.New(u)`, check the
error and call `resource.Test(ctx)`. Construction copies the configuration
without resolving names, checking interfaces or dialing. A resource can be
tested concurrently. Each attempt dials afresh and closes any connection
before returning, including on failure or cancellation.

## URL reference

| Scheme | Example | Success | Platforms |
| --- | --- | --- | --- |
| `tcp` | `tcp://[::1]:6379` | TCP connection established | Linux, macOS, Windows |
| `unix` | `unix:///tmp/my%20app.sock` | Unix stream connection established | Linux, macOS |
| `tls` | `tls://api.internal:443` | TCP connection and verified TLS handshake completed | Linux, macOS, Windows |

DNS resolution or a socket file alone cannot establish readiness. No probe
sends application data, checks an application response or retains a session.

| Query key | Allowed on | Meaning |
| --- | --- | --- |
| `timeout` | All schemes | Positive Go duration per attempt, default `5s` |
| `server_name` | TLS | Certificate identity override, default derived from the host |

Use standard URL encoding and separate keys with `&`. Keys are case-sensitive.
Unknown, repeated, malformed or empty parameters are rejected, including
duplicates after decoding. Credentials, nonempty fragments and opaque URLs
are invalid.

### TCP and TLS addresses

Use `scheme://host:port` with a decimal port from 1 through 65535 and no
path, including no trailing slash.

- Single and multi-label ASCII names accept letters, digits, underscores
  and hyphens. A hyphen cannot start or end a label. Labels are 1–63 bytes,
  with at most 253 bytes total excluding one optional final dot. Case and the final
  dot are preserved when dialing so the resolver can apply its normal rules.
  Examples include `Db_01`, `api.internal.` and `xn--bcher-kva.example`.
- Use standard dotted-decimal IPv4 or bracketed IPv6, including
  `[::ffff:192.0.2.1]`. Names consisting only of digits and dots must be
  valid IPv4 literals. Shorthand, leading-zero IPv4 octets, malformed
  literals, misplaced brackets, unspecified addresses (including mapped
  forms), wildcards, whitespace, control characters and raw Unicode are invalid.
- A zone is optional on IPv6. Write the separator as `%25` in raw URLs, as
  in `tcp://[fe80::1%25En0]:8080` or `tcp://[fe80::1%253]:8080`. The decoded
  zone must contain one or more ASCII letters, digits, underscores, hyphens,
  dots or tildes. Spelling and case are preserved. In a constructed
  `url.URL`, set `Host` to the decoded value, such as `[fe80::1%En0]:8080`.
  The operating system determines whether the zone is usable at dial time.

### Unix paths

Use `unix:///absolute/path` with an empty authority. Escape path characters
once. For example, `/tmp/a%2520b.sock` in the URL names the literal filesystem
path `/tmp/a%20b.sock`. A constructed URL uses the decoded `Path`. Empty or
relative paths, NUL bytes and abstract sockets are unsupported. The decoded
path can occupy up to 107 bytes on Linux and 103 bytes on macOS. The probe
only dials the path. It never creates, removes or takes ownership of it.

### TLS verification

The client requires TLS 1.2 or newer. Go verifies the certificate chain
against system trust roots and checks the expected DNS or IP identity.
The default identity omits IPv6 brackets, any zone and the final DNS dot.
For example, `tls://[fe80::1%25En0]:443` dials `[fe80::1%En0]:443` and
verifies `fe80::1`.

An explicit `server_name` accepts a DNS name under the same rules or an
unbracketed IP, without a zone, port or wildcard. A final DNS dot is
removed. The override changes verification and DNS SNI while leaving the
dial address intact. IP identities require matching IP certificate entries
and send no SNI. There is no verification bypass, custom CA option, client
certificate, STARTTLS or application protocol check.

## Timeouts, retries and errors

The earlier of the caller deadline and the attempt timeout bounds dialing
and TLS negotiation together. Waitfor alone schedules retries.
`WithAttempts` includes the initial attempt. `WithMaxElapsedTime` imposes
one shared limit across the entire wait, including retry delays.

- Invalid configuration from `New` wraps `waitfor.ErrInvalidArgument` and
  costs zero attempts. Waitfor can also reject a raw URL before dispatching
  to the factory, preserving its own parse or registration error.
- A valid Unix URL on an unsupported platform returns a permanent
  `errors.ErrUnsupported` on the first attempt.
- Connection refusal, DNS errors, missing sockets, TLS failures and individual
  attempt timeouts remain retryable while the caller context allows it.
  Use `errors.Is` to check `context.Canceled` or `context.DeadlineExceeded`
  and `errors.As` to inspect network or certificate errors.

Use `runner.Check` for ordered per-resource results, attempt counts and
durations. An aggregate failure matches `waitfor.ErrWait`. Treat raw result
URLs, observer fields and unwrapped causes as potentially sensitive.
