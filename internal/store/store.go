// Package store is a2p's PostgreSQL: how it is reached, with which rights, and how its schema changes.
package store

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/capacity"
)

// Roles is the SQL that prepares a new database, run in it by the owner of the PostgreSQL server.
//
//go:embed roles.sql
var Roles string

// Sources says whose word the conditions Applied and Available of a Capacity are that was made in this way,
// and whether this program can read it. The store needs it where it records a phase without a look at the
// Capacity.
type Sources func(capacity.Way) (applied, available string, readable bool)

const sourcesKey = "a2p.sources"

// sourcesOf asks the function that the pool of this transaction was opened with.
func sourcesOf(tx pgx.Tx, w capacity.Way) (applied, available string, readable bool) {
	return tx.Conn().PgConn().CustomData()[sourcesKey].(Sources)(w)
}

// Open connects with the server's role: the file has its connection string.
func Open(ctx context.Context, file string, sources Sources) (*pgxpool.Pool, error) {
	return open(ctx, file, func(_ context.Context, conn *pgx.Conn) error {
		conn.PgConn().CustomData()[sourcesKey] = sources
		return nil
	})
}

// OpenAdmin connects as an administrator. What it creates belongs to a2p_admin, while
// session_user still names the person.
func OpenAdmin(ctx context.Context, file string, sources Sources) (*pgxpool.Pool, error) {
	return open(ctx, file, func(ctx context.Context, conn *pgx.Conn) error {
		conn.PgConn().CustomData()[sourcesKey] = sources
		if _, err := conn.Exec(ctx, "SET ROLE a2p_admin"); err != nil {
			return fmt.Errorf("%s is not an administrator of a2p: %w", conn.Config().User, err)
		}
		return nil
	})
}

func open(ctx context.Context, file string, afterConnect func(context.Context, *pgx.Conn) error) (*pgxpool.Pool, error) {
	config, err := readConfig(file)
	if err != nil {
		return nil, err
	}
	config.AfterConnect = afterConnect
	config.MaxConns = max(config.MaxConns, 2) // one watches what the other waits for
	// Read again for each connection: a new password needs no restart.
	config.BeforeConnect = func(_ context.Context, c *pgx.ConnConfig) error {
		current, err := readConfig(file)
		if err != nil {
			return err
		}
		*c = *current.ConnConfig
		return nil
	}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// readConfig reads a connection string and adds a2p's limits, unless the string has its own.
// No error repeats the string.
func readConfig(file string) (*pgxpool.Config, error) {
	content, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	address, err := url.Parse(strings.TrimSpace(string(content)))
	var settings url.Values
	if err == nil {
		settings, err = url.ParseQuery(address.RawQuery)
	}
	// A password with a /, a ? or a # that is not encoded ends up after the host, and pgx quotes that.
	if err != nil || !slices.Contains([]string{"postgres", "postgresql"}, address.Scheme) ||
		strings.Contains(address.EscapedPath()+address.RawQuery, "@") || address.Fragment != "" {
		// The cause is left out: it quotes the string.
		return nil, fmt.Errorf("%s: must have one address, postgres://user:password@host:port/database?sslmode=verify-full, with special characters percent-encoded", file)
	}
	if !slices.Contains([]string{"verify-full", "disable"}, settings.Get("sslmode")) {
		return nil, fmt.Errorf("%s: sslmode must be written, as verify-full or disable", file)
	}
	for name, value := range map[string]string{
		"application_name":                    "a2p",
		"connect_timeout":                     "5",
		"idle_in_transaction_session_timeout": "15s",
		"lock_timeout":                        "5s",
		"pool_max_conns":                      "10",
		"statement_timeout":                   "5s",
	} {
		if !settings.Has(name) {
			settings.Set(name, value)
		}
	}
	address.RawQuery = settings.Encode()
	config, err := pgxpool.ParseConfig(address.String())
	if invalid, ok := errors.AsType[*pgconn.ParseConfigError](err); ok {
		invalid.ConnString = file // its message quotes this field
	}
	if err != nil {
		return nil, err
	}
	config.ConnConfig.Tracer = timed{}
	return config, nil
}
