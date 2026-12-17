# Waitfor integrations

Independently installable resource checks for
[Waitfor v2](https://github.com/go-waitfor/waitfor). The first release is pending.

| Integration | Scheme | Go import path | Documentation | License |
| --- | --- | --- | --- | --- |
| Filesystem | `file` | `github.com/go-waitfor/contrib/fs` | [Usage](fs/README.md) | [Apache 2.0](fs/LICENSE) |
| HTTP | `http`, `https` | `github.com/go-waitfor/contrib/http` | [Usage](http/README.md) | [Apache 2.0](http/LICENSE) |
| MongoDB | `mongodb`, `mongodb+srv` | `github.com/go-waitfor/contrib/mongodb` | [Usage](mongodb/README.md) | [Apache 2.0](mongodb/LICENSE) |
| MySQL | `mysql` | `github.com/go-waitfor/contrib/mysql` | [Usage](mysql/README.md) | [Apache 2.0](mysql/LICENSE) |
| Network | `tcp`, `unix`, `tls` | `github.com/go-waitfor/contrib/net` | [Usage](net/README.md) | [MIT](net/LICENSE) |
| PostgreSQL | `postgres`, `postgresql` | `github.com/go-waitfor/contrib/postgres` | [Usage](postgres/README.md) | [Apache 2.0](postgres/LICENSE) |
| Process | `proc` | `github.com/go-waitfor/contrib/proc` | [Usage](proc/README.md) | [Apache 2.0](proc/LICENSE) |

Each integration provides a [standalone command](CLI.md) in its own Go
module. For example, [waitfor-fs](fs/README.md#standalone-command) accepts a
local path directly. The [general-purpose CLI](https://github.com/go-waitfor/cli)
chooses and documents its own compiled-in integrations.

## Install one command without Go

The first release is pending. These Linux amd64 URLs are examples for
v1.0.0. Download only your archive and the shared checksum file into a fresh
directory. Select exactly one matching entry and verify it before extraction.

```sh
set -eu
cd "$(mktemp -d)"
url=https://github.com/go-waitfor/contrib/releases/download/contrib-v1.0.0
archive=waitfor-fs_1.0.0_linux_amd64.tar.gz
curl -fLO "$url/$archive"
curl -fLO "$url/checksums.txt"
awk -v name="$archive" '$2 == name { print; n++ } END { exit n != 1 }' \
  checksums.txt > selected.txt
sha256sum -c selected.txt
tar -xzf "$archive"
./waitfor-fs --version  # waitfor-fs v1.0.0
```

Linux and macOS use `.tar.gz`, Windows uses `.zip`. Each supports amd64 and
arm64. Extract each command separately to keep its license and notices.

## Install with Go

After the module tag is published, install independently of GitHub Releases.

```sh
go install github.com/go-waitfor/contrib/fs/cmd/waitfor-fs@v1.0.0
```

For Go applications, import only the probes you need
and pass their `Use()` configurations to `waitfor.New(...)`. The runner
resolves registered schemes.

Stable integrations share a release version
independent of core and the CLI.

The repository uses the [MIT license](LICENSE) except where a module lists
its own license above.

[Development](CONTRIBUTING.md) · [Releases](RELEASING.md)
