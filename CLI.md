# Standalone integration commands

Every integration ships one command in its existing Go module. Use the
directory name for both the package directory and executable. For example,
`fs/cmd/waitfor-fs` builds `waitfor-fs`, even though its scheme is `file`.

After publication, install a single command with
`go install github.com/go-waitfor/contrib/<module>/cmd/waitfor-<module>@<version>`.
Use the module version (for example, `v1.0.0`). See the
[filesystem example](fs/README.md#standalone-command) for a local build.

## Usage

Each command accepts one resource in the integration's native form. Its
README and help describe the operands, any integration-specific flags and
platform limitations. Put flags first. Use `--` before an operand starting
with a dash. For example, `waitfor-fs --quiet -- -ready` checks the literal
filename `-ready`.

| Flag | Default | Meaning |
| --- | --- | --- |
| `--timeout` | `30s` | Positive Go duration for the entire wait. |
| `--interval` | `1s` | Positive Go duration for the initial retry interval. Core controls backoff, jitter, the cap and option validation. |
| `--attempts` | `0` | Nonnegative total attempts including the first. Zero allows retries until the deadline. |
| `--quiet` | false | Suppress wait diagnostics. Help, version and usage errors remain visible. |
| `-h`, `--help` | | Print usage and defaults to stdout and exit 0 without a target or probe. |
| `--version` | | Print the command name and version to stdout and exit 0 without probing. |

## Results

| Exit | Meaning | Output |
| --- | --- | --- |
| 0 | Ready | Silent |
| 1 | Unsuccessful wait, timeout or cancellation | Concise stderr diagnostic unless quiet |
| 2 | Invalid arguments or configuration, including invalid core options | Stderr diagnostic before probing |

Diagnostics must omit raw arguments, credentials and sensitive URLs.
SIGINT and SIGTERM cancel the wait where supported. Cancellation is
cooperative. An in-progress operation may need to return before the
command exits.

## Version reporting

Declare a private `var releaseVersion string` in each command's main package.
Use it when nonempty. The [archive builder](RELEASING.md#prepare-cli-archives)
sets `-X main.releaseVersion=<validated-version>` before any tag is needed.
For example, the packaged command prints `waitfor-fs v1.0.0`.

Otherwise use `Main.Version` from `debug.ReadBuildInfo` for a versioned
`go install`. Fall back to `dev` if build information is missing
or the version is empty or `(devel)`. Never hardcode the release version
or read release metadata at runtime. Test the actual executable with an
injected version and without injection.

## Implementation

Keep the wrapper private to the module. Use the Go standard library, the
integration's own `Use()` and Waitfor v2. Pass one location to
`runner.Test` with `WithAttempts`, `WithInterval` and `WithMaxElapsedTime`.
Let core own the deadline and retries. Release signal handlers on return.
Keep probe logic in the library. Commands do not launch child commands,
load configuration files or orchestrate multiple resources.
