// Modified from go-waitfor/waitfor-postgres v2.0.0 for cancellation, cleanup and driver configuration.

// Package postgres checks PostgreSQL readiness with waitfor.
package postgres

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"time"

	"github.com/go-waitfor/waitfor/v2"
	"github.com/lib/pq"
)

// Scheme is the default PostgreSQL URL scheme and driver name.
const Scheme = "postgres"

// Postgres checks whether a database accepts connections.
type Postgres struct {
	url *url.URL
}

// Use registers both URL schemes supported by lib/pq.
func Use() waitfor.ResourceConfig {
	return waitfor.ResourceConfig{
		Scheme:  []string{Scheme, "postgresql"},
		Factory: New,
	}
}

// New constructs a PostgreSQL resource without opening a connection.
func New(u *url.URL) (waitfor.Resource, error) {
	if u == nil {
		return nil, fmt.Errorf("%q: %w", "url", waitfor.ErrInvalidArgument)
	}

	return &Postgres{u}, nil
}

// Test opens a connection and pings the database.
func (s *Postgres) Test(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	connector, err := newConnector(s.url.String())
	if err != nil {
		return err
	}

	err = ping(ctx, connector)
	if ctx.Err() != nil {
		return errors.Join(ctx.Err(), err)
	}
	return err
}

// lib/pq v1.10.9 panics on the presence of any of these settings, even
// when empty. Check on each attempt because the environment can change.
func newConnector(dsn string) (_ *pq.Connector, err error) {
	unsupported := [...]string{
		"PGHOSTADDR", "PGSERVICE", "PGSERVICEFILE", "PGREALM", "PGREQUIRESSL",
		"PGSSLCRL", "PGREQUIREPEER", "PGKRBSRVNAME", "PGGSSLIB", "PGSYSCONFDIR", "PGLOCALEDIR",
	}
	invalid := func(key string) error {
		return waitfor.Permanent(fmt.Errorf("%w: unsupported PostgreSQL setting %s", waitfor.ErrInvalidArgument, key))
	}
	for _, key := range unsupported {
		if _, present := os.LookupEnv(key); present {
			return nil, invalid(key)
		}
	}

	// A concurrent Setenv can race the driver's own environment snapshot.
	// Translate only its exact parseEnviron panics, only during construction.
	defer func() {
		if v := recover(); v != nil {
			for _, key := range unsupported {
				if v == "setting "+key+" not supported" {
					err = invalid(key)
					return
				}
			}
			panic(v)
		}
	}()
	return pq.NewConnector(dsn)
}

func ping(ctx context.Context, connector *pq.Connector) error {
	// One connection per attempt. Leave retries to Waitfor.
	d := &attemptDialer{ctx: ctx}
	connector.Dialer(d)
	defer d.close()

	conn, err := connector.Connect(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	// The socket already follows ctx. Avoid lib/pq's asynchronous cancel
	// request, which opens a second connection with its own timeout.
	return conn.(driver.Pinger).Ping(context.WithoutCancel(ctx))
}

// lib/pq v1.10.9 uses DialTimeout for connect_timeout and clears the
// socket deadline after startup. Keep cancellation active through Close.
type attemptDialer struct {
	ctx     context.Context
	cleanup func()
}

func (d *attemptDialer) Dial(network, address string) (net.Conn, error) {
	return d.DialTimeout(network, address, 0)
}

func (d *attemptDialer) DialTimeout(network, address string, timeout time.Duration) (net.Conn, error) {
	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(d.ctx, network, address)
	if err != nil {
		return nil, err
	}

	done := make(chan struct{})
	stop := context.AfterFunc(d.ctx, func() {
		_ = conn.Close()
		close(done)
	})
	d.cleanup = func() {
		if stop() {
			// Also covers failures before Connect hands us a driver.Conn.
			_ = conn.Close()
		} else {
			<-done
		}
	}
	return conn, nil
}

func (d *attemptDialer) close() {
	if d.cleanup != nil {
		d.cleanup()
	}
}
