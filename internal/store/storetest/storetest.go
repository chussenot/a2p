// Package storetest gives a test a database of its own, on the PostgreSQL that
// scripts/with-postgres.sh starts.
package storetest

import (
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/chussenot/a2p/internal/store"
)

// Database is an empty database with a2p's roles.
type Database struct {
	URL        *url.URL // the superuser's
	AdminName  string   // an administrator's login, of this test alone
	AdminFile  string   // the administrator's connection string
	ServerFile string   // the server's
}

// New makes a database and removes it at the end of the test.
func New(t *testing.T) *Database {
	t.Helper()
	address := os.Getenv("A2P_TEST_DATABASE_URL")
	if address == "" {
		t.Skip("needs PostgreSQL: scripts/with-postgres.sh go test ./...")
	}
	cluster, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	name := "test_" + strings.ToLower(rand.Text())
	password, _ := cluster.User.Password()
	own := *cluster
	own.Path = "/" + name
	d := &Database{URL: &own, AdminName: name + "_admin"}

	Exec(t, cluster, "CREATE DATABASE "+name)
	Exec(t, cluster, "CREATE ROLE "+d.AdminName+" LOGIN PASSWORD '"+password+"' IN ROLE a2p_admin")
	t.Cleanup(func() {
		Exec(t, cluster, "DROP DATABASE "+name+" WITH (FORCE)")
		Exec(t, cluster, "DROP ROLE "+d.AdminName)
	})
	Exec(t, d.URL, store.Roles)
	d.AdminFile = d.File(t, d.AdminName, password)
	d.ServerFile = d.File(t, "a2p_server", password)
	return d
}

// File writes the connection string of a login to this database.
func (d *Database) File(t *testing.T, user, password string) string {
	t.Helper()
	address := *d.URL
	address.User = url.UserPassword(user, password)
	file := filepath.Join(t.TempDir(), user+".url")
	if err := os.WriteFile(file, []byte(address.String()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// Exec runs SQL on a connection of its own.
func Exec(t *testing.T, address *url.URL, sql string) {
	t.Helper()
	ctx := context.Background() // that of the test has ended when it cleans up
	conn, err := pgx.Connect(ctx, address.String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, sql); err != nil {
		t.Fatal(err)
	}
}
