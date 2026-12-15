# Filesystem probe for Waitfor

Wait for files or directories to exist using Go 1.26 or later. Each attempt
checks the context before calling `os.Stat`. Waitfor controls retries.

## Standalone command

Build and run from the contrib repository root with Go 1.26 or later.

```sh
bin=$(mktemp -d)
GOWORK=off go -C fs build -mod=readonly -o "$bin/waitfor-fs" ./cmd/waitfor-fs
"$bin/waitfor-fs" --attempts 1 fs/README.md
```

**Installation pending the first release.** Once published, install with

```sh
go install github.com/go-waitfor/contrib/fs/cmd/waitfor-fs@v1.0.0
```

With `waitfor-fs` on your PATH, pass one nonempty native path after flags.

```sh
waitfor-fs --timeout 20s --interval 250ms /run/app.ready
waitfor-fs --attempts 1 'build/output file'
waitfor-fs --quiet -- -ready
```

The command treats the path literally. Quote shell metacharacters to pass
them unchanged. For example, `'a b'` and `'a%20b'` check different names.
No URL decoding or shell expansion is applied to the argument. Dot segments
and trailing separators reach the filesystem unchanged. Relative paths
start in the working directory. On Windows use a relative path or a full
drive path such as `C:\data\ready`. Drive-relative paths (`C:ready`),
rooted paths without a drive, UNC paths and device paths are unsupported.

Success is silent (exit 0). A failed wait exits 1 and invalid input exits 2.
See the [command contract](../CLI.md) for defaults, output and cancellation.

## Migrate from waitfor-fs v2

Change the probe import and keep your existing Waitfor v2 calls.

```diff
- "github.com/go-waitfor/waitfor-fs/v2"
+ "github.com/go-waitfor/contrib/fs"
```

The new module starts at v1, so its path has no major version suffix.
Core stays at `github.com/go-waitfor/waitfor/v2`.

Local file URLs now use the path decoded once by Go. In waitfor-fs v2,
both `file://./a b` and `file://./a%20b` checked the literal filename
`a%20b`. In contrib both check `a b`. To check a file named `a%20b`,
escape the percent sign and use `file://./a%2520b`.

**Installation pending the first release.** Once published, run

```sh
go get github.com/go-waitfor/contrib/fs@v1.0.0
```

## Check a file

This example creates a temporary file and explicitly registers the `file`
scheme with the runner.

```go
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/go-waitfor/contrib/fs"
	"github.com/go-waitfor/waitfor/v2"
)

func main() {
	file, err := os.CreateTemp(".", "ready-*")
	if err != nil {
		panic(err)
	}
	defer os.Remove(file.Name())
	if err := file.Close(); err != nil {
		panic(err)
	}

	runner, err := waitfor.New(fs.Use())
	if err != nil {
		panic(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	location := "file://" + filepath.ToSlash(file.Name())
	if err := runner.Test(ctx, []string{location}, waitfor.WithAttempts(1)); err != nil {
		panic(err)
	}
	fmt.Println("File is ready")
}
```

Use `file:///var/run/ready` for an absolute path or `file://./data/` for
a directory relative to the working directory. Both files and directories
are ready when `os.Stat` succeeds.

Use `runner.Check` for results in input order. For a missing file, you can
inspect the result with `errors.Is(result.Err, os.ErrNotExist)` and the
aggregate error with `errors.Is(err, waitfor.ErrWait)`.

## Source and license

Migrated from [go-waitfor/waitfor-fs v2.0.0](https://github.com/go-waitfor/waitfor-fs/tree/98d842ebd6a4a77aea6d1f5500683019e77483e1)
at commit `98d842ebd6a4a77aea6d1f5500683019e77483e1`. Original work by
Tim Voronov and [contributors](https://github.com/go-waitfor/waitfor-fs/commits/98d842ebd6a4a77aea6d1f5500683019e77483e1/).
Contrib changed local URL handling and adapted the module path, tests and
documentation. This module uses the [Apache License 2.0](LICENSE).
