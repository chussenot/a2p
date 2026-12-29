package store_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/store/storetest"

	"github.com/chussenot/a2p/internal/capacity"
)

// ways are those of the program that these tests are.
var ways = capacity.Ways{Formats: map[string]int{"argocd": 1, "crossplane": 1, "terraform": 1}, Placements: map[string]capacity.Place{"local": {Provider: "kubernetes"}}}

var local = capacity.Placement{Name: "local", Provider: "kubernetes"}

// sources stands for the modules: any two systems.
func sources(capacity.Way) (applied, available string, readable bool) {
	return "gitlab", "kubernetes", true
}

func open(t *testing.T, file string) *pgxpool.Pool {
	t.Helper()
	return opened(t)(store.Open(t.Context(), file, sources))
}

func openAdmin(t *testing.T, file string) *pgxpool.Pool {
	t.Helper()
	return opened(t)(store.OpenAdmin(t.Context(), file, sources))
}

func opened(t *testing.T) func(*pgxpool.Pool, error) *pgxpool.Pool {
	return func(pool *pgxpool.Pool, err error) *pgxpool.Pool {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		return pool
	}
}

// value reads one text.
func value(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) string {
	t.Helper()
	var v string
	if err := pool.QueryRow(t.Context(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func TestConnectionStringRefused(t *testing.T) {
	const wantMode = "sslmode must be written, as verify-full or disable"
	for name, tt := range map[string]struct{ content, want string }{
		"no sslmode":           {"postgres://u:s3cret@127.0.0.1/a2p", wantMode},
		"prefer":               {"postgres://u:s3cret@127.0.0.1/a2p?sslmode=prefer", wantMode},
		"require":              {"postgres://u:s3cret@127.0.0.1/a2p?sslmode=require", wantMode},
		"verify-ca":            {"postgres://u:s3cret@127.0.0.1/a2p?sslmode=verify-ca", wantMode},
		"empty":                {"", "must have one address"},
		"keywords":             {"host=127.0.0.1 password=s3cret sslmode=disable", "must have one address"},
		"password not encoded": {"postgres://u:s3cret#/%@127.0.0.1/a2p?sslmode=disable", "must have one address"},
		"slash not encoded":    {"postgres://u:1/s3cret@127.0.0.1/a2p?sslmode=disable", "must have one address"},
		"question mark too":    {"postgres://u:1/s3cret?x@127.0.0.1/a2p?connect_timeout=1&sslmode=disable", "must have one address"},
		"hash not encoded":     {"postgres://u:1#s3cret@127.0.0.1/a2p?sslmode=disable", "must have one address"},
		"setting not encoded":  {"postgres://u:s3cret@127.0.0.1/a2p?sslmode=disable&sslrootcert=%", "must have one address"},
		"wrong limit":          {"postgres://u:s3cret@127.0.0.1/a2p?sslmode=disable&pool_max_conns=many", "pool_max_conns"},
		"wrong port":           {"postgres://u:s3cret@127.0.0.1:99999/a2p?sslmode=disable", "invalid port"},
		"password as option":   {"postgres://127.0.0.1/a2p?sslmode=disable&password=s3cret&connect_timeout=x", "connect_timeout"},
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "url")
			if err := os.WriteFile(file, []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := store.Open(t.Context(), file, sources)
			if err == nil {
				t.Fatal("accepted")
			}
			if !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), file) {
				t.Errorf("error = %q, want the file and %q", err, tt.want)
			}
			if strings.Contains(err.Error(), "s3cret") || strings.Contains(err.Error(), "127.0.0.1") {
				t.Errorf("the error repeats the string: %q", err)
			}
		})
	}
}

// verify-full is accepted, and means it: PostgreSQL without TLS is refused.
func TestVerifyFull(t *testing.T) {
	db := storetest.New(t)
	content, err := os.ReadFile(db.ServerFile)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "url")
	if err := os.WriteFile(file, []byte(strings.Replace(string(content), "sslmode=disable", "sslmode=verify-full", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Open(t.Context(), file, sources); err == nil || !strings.Contains(err.Error(), "TLS") {
		t.Errorf("error = %v, want that the server has no TLS", err)
	}
}

func TestLimits(t *testing.T) {
	db := storetest.New(t)
	content, err := os.ReadFile(db.ServerFile)
	if err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(t.TempDir(), "url")
	if err := os.WriteFile(own, []byte(strings.TrimSpace(string(content))+"&lock_timeout=2s&pool_max_conns=3"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		file, lock string
		conns      int32
	}{{db.ServerFile, "5s", 10}, {own, "2s", 3}} {
		pool := open(t, tt.file)
		if got := pool.Config().MaxConns; got != tt.conns {
			t.Errorf("%d connections, want %d", got, tt.conns)
		}
		for name, want := range map[string]string{
			"lock_timeout": tt.lock, "statement_timeout": "5s",
			"idle_in_transaction_session_timeout": "15s", "application_name": "a2p",
		} {
			if got := value(t, pool, "SELECT current_setting($1)", name); got != want {
				t.Errorf("%s = %q, want %q", name, got, want)
			}
		}
	}
}

func TestWrongPassword(t *testing.T) {
	db := storetest.New(t)
	_, err := store.Open(t.Context(), db.File(t, "a2p_server", "wr0ng-one"), sources)
	if err == nil {
		t.Fatal("accepted")
	}
	for _, want := range []string{db.URL.Hostname(), strings.TrimPrefix(db.URL.Path, "/"), "a2p_server", "password authentication failed"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want %q in it", err, want)
		}
	}
	if strings.Contains(err.Error(), "wr0ng-one") {
		t.Errorf("the error has the password: %q", err)
	}
}

func TestPasswordReplaced(t *testing.T) {
	db := storetest.New(t)
	pool := openAdmin(t, db.AdminFile)
	storetest.Exec(t, db.URL, "ALTER ROLE "+db.AdminName+" PASSWORD 'another-one'")
	pool.Reset()
	if err := pool.Ping(t.Context()); err == nil {
		t.Fatal("the former password still works")
	}
	content, err := os.ReadFile(db.File(t, db.AdminName, "another-one"))
	if err == nil {
		err = os.WriteFile(db.AdminFile, content, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.Ping(t.Context()); err != nil {
		t.Errorf("the new password is not used: %v", err)
	}
}

func TestAdministrator(t *testing.T) {
	db := storetest.New(t)
	pool := openAdmin(t, db.AdminFile)
	if _, err := store.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	if got := value(t, pool, "SELECT tableowner FROM pg_tables WHERE tablename = 'schema_migration'"); got != "a2p_admin" {
		t.Errorf("the table belongs to %s", got)
	}
	if got := value(t, pool, "SELECT applied_by FROM schema_migration WHERE version = 1"); got != db.AdminName {
		t.Errorf("applied by %s, want %s", got, db.AdminName)
	}
	if _, err := store.OpenAdmin(t.Context(), db.ServerFile, sources); err == nil || !strings.Contains(err.Error(), "a2p_server is not an administrator") {
		t.Errorf("the server's role as an administrator: %v", err)
	}
}

func TestServerRights(t *testing.T) {
	db := storetest.New(t)
	if _, err := store.Migrate(t.Context(), openAdmin(t, db.AdminFile)); err != nil {
		t.Fatal(err)
	}
	pool := open(t, db.ServerFile)
	statements := []string{"CREATE TABLE mine (id int)", "CREATE TEMPORARY TABLE mine (id int)", "SET ROLE a2p_admin"}
	rows, _ := pool.Query(t.Context(), "SELECT tablename FROM pg_tables WHERE schemaname = 'public'")
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(tables) == 0 {
		t.Fatalf("tables %v: %v", tables, err)
	}
	for _, table := range tables {
		statements = append(statements, "DELETE FROM "+table, "TRUNCATE "+table, "DROP TABLE "+table, "ALTER TABLE "+table+" ADD COLUMN x int")
	}
	for _, sql := range statements {
		_, err := pool.Exec(t.Context(), sql)
		if refused, ok := errors.AsType[*pgconn.PgError](err); !ok || refused.Code != "42501" {
			t.Errorf("%s: %v, want insufficient_privilege", sql, err)
		}
	}
}

// A managed service gives no superuser. Its user has CREATEDB and CREATEROLE, owns the database,
// and has of a role it made what PostgreSQL 16 gives: the right to grant it, and nothing more.
func TestManagedService(t *testing.T) {
	db := storetest.New(t)
	user := db.AdminName + "_managed"
	name := strings.TrimPrefix(db.URL.Path, "/")
	storetest.Exec(t, db.URL, "CREATE ROLE "+user+" LOGIN CREATEDB CREATEROLE PASSWORD 'managed'")
	t.Cleanup(func() {
		storetest.Exec(t, db.URL, "DROP OWNED BY "+user)
		storetest.Exec(t, db.URL, "DROP ROLE "+user)
	})
	storetest.Exec(t, db.URL, "GRANT a2p_admin TO "+user+" WITH ADMIN TRUE, INHERIT FALSE, SET FALSE")
	storetest.Exec(t, db.URL, "ALTER DATABASE "+name+" OWNER TO "+user)

	managed := open(t, db.File(t, user, "managed"))
	for range 2 {
		if _, err := managed.Exec(t.Context(), store.Roles); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Migrate(t.Context(), openAdmin(t, db.AdminFile)); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckSchema(t.Context(), open(t, db.ServerFile)); err != nil {
		t.Error(err)
	}
}
