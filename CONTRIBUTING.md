# Development

Use Go 1.26 or newer, Make and Git. Run commands from the repository root.
CI checks Go 1.26 and the current stable Go release on Linux. Make uses the
installed toolchain and disables workspace resolution during validation.

## Commands

```sh
make modules                 # sorted integration directories
make workspace               # optional, refresh the ignored go.work
make check                   # repository checks and all integrations
make check MODULE=fs         # repository checks and filesystem integration
make -s release-review       # release state of versions.yaml against origin
```

`make check` validates membership and command layout repository-wide.
For each selected module it verifies command identity and ownership, then
checks formatting and runs `go mod tidy -diff`, vet, build and tests.
Unknown selections fail. Integration go.mod files must contain no `replace`
directives, including version overrides and forks. Go ignores a dependency's
replacements when building a consumer. Put local overrides in the ignored
`go.work` instead.

`make workspace` adds discovered integrations and removes stale direct
entries whose go.mod is missing. It preserves valid symlinked checkouts,
external and nested uses, tools and workspace overrides. A symlinked
checkout stays local and never joins the release set.

For the complete CI pass on Linux amd64, install Git, curl, tar, sha256sum
and a C compiler for the race detector.

```sh
export PATH="$HOME/.local/bin:$PATH"
make install-tools FULL=1
make check FULL=1
make test-foundation FULL=1
```

`make install-tools` builds Multimod v0.32.0 from its pinned upstream commit,
including the parent module its go.mod replaces. `FULL=1` also installs the
checksum-verified golangci-lint v2.16.0 binary and adds lint and race checks.
Set `BINDIR` to an absolute directory on PATH to change the destination.

Foundation tests rehearse the [release workflows](RELEASING.md) in
temporary repositories with local Git remotes, fake GitHub and a loopback
registry. The full suite builds the entire current batch twice. No release
credentials or signing keys are needed. Public Go dependencies require
access to the Go proxy.

## Add one integration

- Record the source repository and revision. Preserve original authorship,
  licenses, copyright and notices in the module, including modification
  notices where required. Commit the integration's `LICENSE` and any `NOTICE`
  or `NOTICES` files (optionally with extensions) as regular files at the
  module root. Archives take these files from the reviewed commit.
  Keep the root MIT license intact.
- Create `<name>/` with its own go.mod declaring
  `github.com/go-waitfor/contrib/<name>`, dependency checksums, tests and
  README. Require published `github.com/go-waitfor/waitfor/v2` directly,
  initially v2.0.0. Keep drivers private to the module that uses them.
- Export `Use() waitfor.ResourceConfig`. Test through the public package
  with `runner, err := waitfor.New(probe.Use())`. Cover scheme registration,
  successful and unavailable resources, invalid input, cancellation and
  errors callers can inspect. Prefer controlled resources and bounded waits.
- Ship `<name>/cmd/waitfor-<name>` in the same module, using the directory
  name even when the scheme differs. Follow [CLI.md](CLI.md), including
  the [private releaseVersion convention](CLI.md#version-reporting).
  Test parsing and option mapping directly. Run the executable with bounded
  waits and assert exit codes and both streams for readiness, failure,
  cancellation, quiet mode, help, version, invalid input and native argument
  edge cases.
  Document local builds, installation and working examples in the module
  README. The general-purpose CLI manages its own compiled-in integrations.
- Add the full import path once under `module-sets.stable-v1.modules` in
  [versions.yaml](versions.yaml). Add a README entry with name, schemes,
  import path and a link to the module README. Document installation,
  explicit use and behavior there. Keep versions in release metadata.
- Run the selected and full checks above. Verify an independent consumer
  against a local tagged rehearsal or a published version as described below.
  No build, CI or release definitions need a new module name.

## Update core deliberately

Dependabot groups weekly core version updates across top-level modules.
Review the dependency and checksum diffs. For a manual update, set
`MODULE` and `CORE` to the selected directory and reviewed v2 tag, then
repeat for other affected modules.

```sh
GOWORK=off go -C "$MODULE" get "github.com/go-waitfor/waitfor/v2@$CORE"
GOWORK=off go -C "$MODULE" mod tidy
make check
```

## Verify a consumer

The foundation rehearsal resolves an annotated fixture tag through a local bare
remote in a fresh module cache. For a published module, set `MODULE` to its
directory and `VERSION` to the Go version (for example, `v1.0.0`). Check the
graph for unexpected drivers, sibling modules or replacements.

```sh
(
  set -eu
  cd "$(mktemp -d)"
  export GOWORK=off GOTOOLCHAIN=local
  go mod init example.org/consumer
  go get "github.com/go-waitfor/contrib/$MODULE@$VERSION"
  cat > main.go <<EOF_GO
package main
import (
    probe "github.com/go-waitfor/contrib/$MODULE"
    "github.com/go-waitfor/waitfor/v2"
)
func main() {
    _, err := waitfor.New(probe.Use())
    if err != nil { panic(err) }
}
EOF_GO
  go mod tidy
  go build -mod=readonly ./...
  ./consumer
  go list -m all
)
```
