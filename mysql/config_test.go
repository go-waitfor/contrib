package mysql

import (
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDriverConfig(t *testing.T) {
	for _, tc := range []struct {
		location string
		addr     string
		database string
		user     string
		password string
	}{
		{"mysql:///db", "localhost:3306", "db", "", ""},
		{"mysql://db.example.com", "db.example.com:3306", "", "", ""},
		{"mysql://root@localhost:3307", "localhost:3307", "", "root", ""},
		{"mysql://[::1]/db", "[::1]:3306", "db", "", ""},
		{"mysql://a%3Ab:p%40ss%2F%23%25@[2001:db8::1]:3308/a%20b%252B", "[2001:db8::1]:3308", "a b%2B", "a:b", "p@ss/#%"},
	} {
		u, err := url.Parse(tc.location)
		require.NoError(t, err)
		cfg, err := driverConfig(u)
		require.NoError(t, err)
		require.Equal(t, "tcp", cfg.Net)
		require.Equal(t, tc.addr, cfg.Addr)
		require.Equal(t, tc.database, cfg.DBName)
		require.Equal(t, tc.user, cfg.User)
		require.Equal(t, tc.password, cfg.Passwd)
	}
}

func TestDriverOptions(t *testing.T) {
	u, err := url.Parse("mysql://db.example.com/db?parseTime=true&timeout=500ms&tls=true&time_zone=%27Etc/UTC%27")
	require.NoError(t, err)
	cfg, err := driverConfig(u)
	require.NoError(t, err)
	require.True(t, cfg.ParseTime)
	require.Equal(t, 500*time.Millisecond, cfg.Timeout)
	require.NotNil(t, cfg.TLS)
	require.Equal(t, "db.example.com", cfg.TLS.ServerName)
	require.Equal(t, "'Etc/UTC'", cfg.Params["time_zone"])
}
