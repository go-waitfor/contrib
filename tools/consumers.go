package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Resolve the public versions outside the checkout. Share one fresh module
// cache across the batch, but give each consumer its own dependency graph.
func (r release) consumers(work string) error {
	for _, dir := range r.dirs {
		if err := r.consumer(work, dir); err != nil {
			return fmt.Errorf("verify %s@%s (tags are public, rerun Prepare release): %w", dir, r.version, err)
		}
		fmt.Fprintf(os.Stderr, "verified consumer %s@%s and waitfor-%s --version\n", prefix+dir, r.version, dir)
	}
	return nil
}

func (r release) consumer(work, dir string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	path, err := os.MkdirTemp(work, "consumer-")
	if err != nil {
		return err
	}
	mod := prefix + dir
	manifest := "module example.org/consumer\n\ngo 1.26.0\n\nrequire " + mod + " " + r.version + "\n"
	source := fmt.Sprintf(`package main
import (
	probe %q
	"github.com/go-waitfor/waitfor/v2"
)
func main() {
	if _, err := waitfor.New(probe.Use()); err != nil { panic(err) }
}
`, mod)
	for file, data := range map[string]string{"go.mod": manifest, "main.go": source} {
		if err := os.WriteFile(filepath.Join(path, file), []byte(data), 0600); err != nil {
			return err
		}
	}
	run := func(name string, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir = path
		cmd.Env = append(cmd.Environ(), "GOBIN="+path, "GOMODCACHE="+filepath.Join(work, "cache"),
			"GOFLAGS=-modcacherw", "GH_TOKEN=", "GITHUB_TOKEN=")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("%s: %w\n%s", cmd, err, out)
		}
		return string(out), nil
	}
	// Both @version lookups can race Go proxy propagation. Share the
	// deadline, and never retry a consumer or command behavior failure.
	resolve := func(args ...string) error {
		for attempt := 0; ; attempt++ {
			_, err := run("go", args...)
			if err == nil || attempt == 5 {
				return err
			}
			fmt.Fprintf(os.Stderr, "waiting for %s@%s: %v\n", mod, r.version, err)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second << attempt):
			}
		}
	}
	if err := resolve("mod", "download", mod+"@"+r.version); err != nil {
		return err
	}
	if _, err := run("go", "mod", "tidy"); err != nil {
		return err
	}
	graph, err := run("go", "list", "-m", "all")
	if err != nil {
		return err
	}
	if !slices.Contains(strings.Split(graph, "\n"), mod+" "+r.version) ||
		strings.Count(graph, prefix) != 1 || strings.Contains(graph, "=>") {
		return fmt.Errorf("unexpected consumer graph:\n%s", graph)
	}
	if _, err := run("go", "run", "-mod=readonly", "."); err != nil {
		return err
	}
	if err := resolve("install", mod+"/"+commandPath(dir)+"@"+r.version); err != nil {
		return err
	}
	name := filepath.Base(commandPath(dir))
	out, err := run(filepath.Join(path, name), "--version")
	if err != nil {
		return err
	}
	if out != name+" "+r.version+"\n" {
		return fmt.Errorf("unexpected --version output %q", out)
	}
	return nil
}
