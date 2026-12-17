// Command waitfor-http waits for an HTTP or HTTPS GET to return a final status from 200 through 399.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/go-waitfor/contrib/http"
	"github.com/go-waitfor/waitfor/v2"
)

// Set by the release builder with -X main.releaseVersion.
var releaseVersion string

func version() string {
	if releaseVersion != "" {
		return releaseVersion
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

func main() {
	// net/http may log unsolicited peer data to the standard logger.
	log.SetOutput(io.Discard)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

type config struct {
	timeout, interval time.Duration
	attempts          uint64
	quiet, version    bool
	location          string
}

func parse(args []string, stdout io.Writer) (config, error) {
	var c config
	flags := flag.NewFlagSet("waitfor-http", flag.ContinueOnError)
	// Parser diagnostics can echo arbitrary argument values.
	flags.SetOutput(io.Discard)
	flags.DurationVar(&c.timeout, "timeout", 30*time.Second, "overall readiness deadline")
	flags.DurationVar(&c.interval, "interval", time.Second, "initial retry interval")
	flags.Uint64Var(&c.attempts, "attempts", 0, "total attempts including the first (default 0, unlimited)")
	flags.BoolVar(&c.quiet, "quiet", false, "suppress wait failures")
	flags.BoolVar(&c.version, "version", false, "print the module build version")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = fmt.Fprintln(stdout, "Usage: waitfor-http [flags] [--] URL")
			_, _ = fmt.Fprintln(stdout, "Wait for an HTTP or HTTPS GET to return a final status from 200 through 399.")
			flags.SetOutput(stdout)
			flags.PrintDefaults()
			return c, flag.ErrHelp
		}
		return c, errors.New("invalid flag or value")
	}
	if c.version {
		return c, nil
	}
	if c.timeout <= 0 || c.interval <= 0 {
		return c, errors.New("timeout and interval must be positive")
	}
	if flags.NArg() != 1 || flags.Arg(0) == "" {
		return c, errors.New("expected one nonempty URL")
	}
	c.location = flags.Arg(0)
	scheme, _, ok := strings.Cut(c.location, "://")
	u, err := url.Parse(c.location)
	if !ok || err != nil || !strings.EqualFold(scheme, u.Scheme) || u.Hostname() == "" {
		return c, errors.New("invalid URL")
	}
	return c, nil
}

func (c config) options() []waitfor.Option {
	return []waitfor.Option{
		waitfor.WithAttempts(c.attempts),
		waitfor.WithInterval(c.interval),
		waitfor.WithMaxElapsedTime(c.timeout),
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	c, err := parse(args, stdout)
	switch {
	case errors.Is(err, flag.ErrHelp):
		return 0
	case err != nil:
		_, _ = fmt.Fprintln(stderr, "waitfor-http:", err, "(see --help)")
		return 2
	case c.version:
		_, _ = fmt.Fprintln(stdout, "waitfor-http", version())
		return 0
	}

	runner, err := waitfor.New(http.Use())
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "waitfor-http: invalid probe configuration")
		return 2
	}
	err = runner.Test(ctx, []string{c.location}, c.options()...)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, waitfor.ErrInvalidArgument), errors.Is(err, waitfor.ErrResourceNotFound):
		_, _ = fmt.Fprintln(stderr, "waitfor-http: invalid resource (see --help)")
		return 2
	case errors.Is(err, waitfor.ErrInvalidOption):
		_, _ = fmt.Fprintln(stderr, "waitfor-http: invalid wait options (see --help)")
		return 2
	case c.quiet:
		return 1
	case errors.Is(err, context.Canceled):
		_, _ = fmt.Fprintln(stderr, "waitfor-http: canceled")
	case errors.Is(err, context.DeadlineExceeded):
		_, _ = fmt.Fprintln(stderr, "waitfor-http: timed out")
	default:
		_, _ = fmt.Fprintln(stderr, "waitfor-http: resource unavailable")
	}
	return 1
}
