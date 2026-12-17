// Modified from go-waitfor/waitfor-mysql v2.0.0 to explicitly ignore cleanup errors.

// Package mysql checks MySQL readiness for waitfor.
package mysql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/go-waitfor/waitfor/v2"
)

const Scheme = "mysql"

// MySQL checks that the configured server and database can be reached.
type MySQL struct {
	connector driver.Connector
}

// Use registers the mysql URL scheme with a waitfor runner.
func Use() waitfor.ResourceConfig {
	return waitfor.ResourceConfig{
		Scheme:  []string{Scheme},
		Factory: New,
	}
}

// New constructs a readiness check without opening a connection.
func New(u *url.URL) (waitfor.Resource, error) {
	cfg, err := driverConfig(u)
	if err != nil {
		return nil, err
	}

	connector, err := mysqldriver.NewConnector(cfg)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid MySQL configuration", waitfor.ErrInvalidArgument)
	}

	return &MySQL{connector: connector}, nil
}

func driverConfig(u *url.URL) (*mysqldriver.Config, error) {
	if u == nil || u.Opaque != "" {
		return nil, fmt.Errorf("%w: expected a MySQL URL", waitfor.ErrInvalidArgument)
	}

	host := u.Hostname()
	if host == "" {
		host = "localhost"
	}

	port := u.Port()
	if port == "" {
		port = "3306"
	} else if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return nil, fmt.Errorf("%w: invalid MySQL port", waitfor.ErrInvalidArgument)
	}

	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, fmt.Errorf("%w: malformed MySQL query", waitfor.ErrInvalidArgument)
	}
	// The driver panics if asked to parse its removed strict option.
	if query.Has("strict") {
		return nil, fmt.Errorf("%w: unsupported MySQL option strict", waitfor.ErrInvalidArgument)
	}

	// Parse driver options against the actual address so TLS uses the correct
	// host. A literal slash in a query value would change the DSN path boundary.
	params := strings.ReplaceAll(u.RawQuery, "/", "%2F")
	cfg, err := mysqldriver.ParseDSN("tcp(" + net.JoinHostPort(host, port) + ")/?" + params)
	if err != nil {
		// Driver errors can contain private query values.
		return nil, fmt.Errorf("%w: invalid MySQL driver options", waitfor.ErrInvalidArgument)
	}

	// net/url already decoded these fields. Keep delimiters out of the DSN.
	cfg.User = u.User.Username()
	cfg.Passwd, _ = u.User.Password()
	cfg.DBName = strings.TrimPrefix(u.Path, "/")

	return cfg, nil
}

// Test establishes a fresh connection and pings the configured database.
func (s *MySQL) Test(ctx context.Context) error {
	db := sql.OpenDB(s.connector)
	defer func() { _ = db.Close() }()

	return db.PingContext(ctx)
}
