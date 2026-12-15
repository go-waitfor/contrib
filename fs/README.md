# Filesystem probe for Waitfor

Wait for files or directories to exist using Go 1.26 or later. Each attempt
checks the context before calling `os.Stat`. Waitfor controls retries.

## Migrate from waitfor-fs v2

Change the probe import and keep your existing Waitfor v2 calls.

```diff
- "github.com/go-waitfor/waitfor-fs/v2"
+ "github.com/go-waitfor/contrib/fs"
```

The new module starts at v1, so its path has no major version suffix.
Core stays at `github.com/go-waitfor/waitfor/v2`.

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
	if err := runner.Test(ctx, []string{"file://" + file.Name()}, waitfor.WithAttempts(1)); err != nil {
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
The implementation is unchanged. The module path, tests and documentation
were adapted for contrib. This module uses the [Apache License 2.0](LICENSE).
