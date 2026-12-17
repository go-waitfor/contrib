// Modified from go-waitfor/waitfor-postgres v2.0.0 to explicitly ignore cleanup errors.

// Package postgres checks PostgreSQL readiness with waitfor.
package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"

	"github.com/go-waitfor/waitfor/v2"
	_ "github.com/lib/pq"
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
	// lib/pq needs the scheme to recognize a URL instead of a key-value DSN.
	db, err := sql.Open(Scheme, s.url.String())
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	return db.PingContext(ctx)
}
