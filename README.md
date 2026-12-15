# Waitfor integrations

This repository will host independently installable resource checks for
[Waitfor v2](https://github.com/go-waitfor/waitfor). **No contrib modules have
shipped yet.** This page will list each integration, its URL schemes, Go
import path and documentation as it lands.

Each integration owns a top-level Go module. Import only the probes you need
and pass their `Use()` configurations to `waitfor.New(...)`. The runner
resolves registered schemes. The [CLI](https://github.com/go-waitfor/cli)
chooses and documents its own compiled-in integrations.

Go modules handle installation. Stable integrations share a release version
independent of core and the CLI.

[Development](CONTRIBUTING.md) · [Releases](RELEASING.md) · [MIT license](LICENSE)
