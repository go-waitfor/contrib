# Waitfor integrations

Independently installable resource checks for
[Waitfor v2](https://github.com/go-waitfor/waitfor). The first release is pending.

| Integration | Scheme | Go import path | Documentation | License |
| --- | --- | --- | --- | --- |
| Filesystem | `file` | `github.com/go-waitfor/contrib/fs` | [Usage](fs/README.md) | [Apache 2.0](fs/LICENSE) |

Each integration owns a top-level Go module. Import only the probes you need
and pass their `Use()` configurations to `waitfor.New(...)`. The runner
resolves registered schemes. The [CLI](https://github.com/go-waitfor/cli)
chooses and documents its own compiled-in integrations.

Go modules handle installation. Stable integrations share a release version
independent of core and the CLI.

The repository uses the [MIT license](LICENSE) except where a module lists
its own license above.

[Development](CONTRIBUTING.md) · [Releases](RELEASING.md)
