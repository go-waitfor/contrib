package mysql

import (
	"context"
	"database/sql/driver"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type connector struct {
	driver.Connector
	conn *connection
}

func (c connector) Connect(context.Context) (driver.Conn, error) { return c.conn, nil }

type connection struct {
	driver.Conn
	failure        error
	pinged, closed int
}

func (c *connection) Ping(context.Context) error { c.pinged++; return c.failure }
func (c *connection) Close() error               { c.closed++; return nil }

func TestPingClosesConnection(t *testing.T) {
	for _, failure := range []error{nil, errors.New("ping failed")} {
		conn := &connection{failure: failure}
		probe := &MySQL{connector: connector{conn: conn}}
		require.ErrorIs(t, probe.Test(t.Context()), failure)
		require.Equal(t, 1, conn.pinged)
		require.Equal(t, 1, conn.closed)
	}
}
