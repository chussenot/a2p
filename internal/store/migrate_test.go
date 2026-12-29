package store_test

import (
	"context"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/store/storetest"
)

// with returns the program's migrations and, after them, those of a later release.
func with(t *testing.T, later ...string) fstest.MapFS {
	t.Helper()
	files := fstest.MapFS{}
	names, err := fs.Glob(store.Embedded, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		content, err := fs.ReadFile(store.Embedded, name)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = &fstest.MapFile{Data: content}
	}
	for i, sql := range later {
		files[fmt.Sprintf("migrations/%04d_later.sql", len(names)+i+1)] = &fstest.MapFile{Data: []byte(sql)}
	}
	return files
}

func migrate(t *testing.T, pool *pgxpool.Pool, files fs.FS) []string {
	t.Helper()
	applied, err := store.MigrateFrom(t.Context(), pool, files)
	if err != nil {
		t.Fatal(err)
	}
	return applied
}

// list reads one text per row.
func list(t *testing.T, pool *pgxpool.Pool, sql string) []string {
	t.Helper()
	rows, _ := pool.Query(t.Context(), sql)
	all, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return all
}

// definition is the schema: columns, constraints, indexes, rights, and what was applied.
func definition(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	return strings.Join(list(t, pool, `
		SELECT format('%s.%s %s %s %s', table_name, column_name, data_type, is_nullable, column_default)
		  FROM information_schema.columns WHERE table_schema = 'public'
		UNION ALL SELECT conrelid::regclass || ' ' || pg_get_constraintdef(oid) FROM pg_constraint WHERE connamespace = 'public'::regnamespace
		UNION ALL SELECT indexdef FROM pg_indexes WHERE schemaname = 'public'
		UNION ALL SELECT relname || ' ' || relacl::text FROM pg_class WHERE relnamespace = 'public'::regnamespace AND relacl IS NOT NULL
		UNION ALL SELECT format('%s %s %s', version, name, sha256) FROM schema_migration
		ORDER BY 1`), "\n")
}

// The process that migrates is this test, started again with the database in the environment.
func TestInterrupted(t *testing.T) {
	files := with(t,
		"CREATE TABLE a (id int)",
		"CREATE TABLE b (id int); SELECT pg_advisory_xact_lock(1); CREATE TABLE c (id int)",
		"CREATE TABLE d (id int)")
	const variable = "A2P_TEST_INTERRUPTED"
	if file := os.Getenv(variable); file != "" {
		migrate(t, openAdmin(t, file), files)
		return
	}
	db, uninterrupted := storetest.New(t), storetest.New(t)
	pool := openAdmin(t, db.AdminFile)
	gate, err := pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Release()
	if _, err := gate.Exec(t.Context(), "SELECT pg_advisory_lock(1)"); err != nil {
		t.Fatal(err)
	}
	child := exec.Command(os.Args[0], "-test.run=^TestInterrupted$")
	child.Env = append(os.Environ(), variable+"="+db.AdminFile)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	waiting := "SELECT count(*)::text FROM pg_locks WHERE locktype = 'advisory' AND NOT granted AND database = (SELECT oid FROM pg_database WHERE datname = current_database())"
	for deadline := time.Now().Add(30 * time.Second); value(t, pool, waiting) == "0"; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Error("the migration did not reach the lock")
			break
		}
	}
	_ = child.Process.Kill()
	_ = child.Wait()
	if _, err := gate.Exec(t.Context(), "SELECT pg_advisory_unlock(1)"); err != nil {
		t.Fatal(err)
	}

	if applied := migrate(t, pool, files); len(applied) != 2 {
		t.Errorf("the second run applied %v, want the one that was cut off and the next", applied)
	}
	other := openAdmin(t, uninterrupted.AdminFile)
	migrate(t, other, files)
	if got, want := definition(t, pool), definition(t, other); got != want {
		t.Errorf("schema after the interruption:\n%s\nwant\n%s", got, want)
	}
}

func TestFailedMigration(t *testing.T) {
	pool := openAdmin(t, storetest.New(t).AdminFile)
	applied, err := store.MigrateFrom(t.Context(), pool, with(t, "CREATE TABLE a (id int)", "CREATE TABLE b (id int); SELECT 1/0"))
	if err == nil || !strings.Contains(err.Error(), "_later: ") || !strings.Contains(err.Error(), "division by zero") {
		t.Errorf("error = %v", err)
	}
	if got := list(t, pool, "SELECT name FROM schema_migration ORDER BY version"); !slices.Equal(got, applied) {
		t.Errorf("applied %v, recorded %v", applied, got)
	}
	if got := value(t, pool, "SELECT concat(to_regclass('a'), to_regclass('b'))"); got != "a" {
		t.Errorf("tables %q, want a alone", got)
	}
}

func TestMigrationHasNoTimeLimit(t *testing.T) {
	pool := openAdmin(t, storetest.New(t).AdminFile)
	migrate(t, pool, with(t, `DO $$ BEGIN
		ASSERT current_setting('statement_timeout') = '0' AND current_setting('lock_timeout') = '0';
	END $$`))
}

func TestChangedFile(t *testing.T) {
	pool := openAdmin(t, storetest.New(t).AdminFile)
	migrate(t, pool, with(t, "CREATE TABLE a (id int)"))
	before := definition(t, pool)
	files := with(t, "CREATE TABLE a (id bigint)", "CREATE TABLE b (id int)")
	name := strings.TrimSuffix(strings.TrimPrefix(slices.Sorted(maps.Keys(files))[len(files)-2], "migrations/"), ".sql")
	if _, err := store.MigrateFrom(t.Context(), pool, files); err == nil || !strings.Contains(err.Error(), name) {
		t.Errorf("error = %v, want %s in it", err, name)
	}
	if after := definition(t, pool); after != before {
		t.Errorf("the schema changed:\n%s", after)
	}
}

func TestRecordsKept(t *testing.T) {
	all := with(t,
		"CREATE TABLE note (id int PRIMARY KEY, body text); INSERT INTO note VALUES (1, 'one'), (2, NULL)",
		"ALTER TABLE note ADD COLUMN author text NOT NULL DEFAULT 'nobody'; CREATE INDEX ON note (body)")
	names := slices.Sorted(maps.Keys(all))
	for version := 1; version < len(names); version++ {
		t.Run(names[version-1], func(t *testing.T) {
			pool := openAdmin(t, storetest.New(t).AdminFile)
			earlier := fstest.MapFS{}
			for _, name := range names[:version] {
				earlier[name] = all[name]
			}
			migrate(t, pool, earlier)
			if version >= 2 { // the registry
				create(t, pool, "alice")
			}
			if version >= 3 { // the requests
				if _, err := pool.Exec(t.Context(), `WITH a AS (SELECT id FROM agent),
					c AS (INSERT INTO capacity (uid, kind, name, agent_id) SELECT 'cap-1', 'namespace', 'team-a', id FROM a),
					f AS (INSERT INTO follower VALUES (7, now()))
					INSERT INTO request (id, capacity_uid, agent_id, actor_type, actor_id, action, status, branch)
					SELECT 'req-1', 'cap-1', id, 'agent', id, 'release', 'queued', 'a2p/namespace/team-a/req-1' FROM a`); err != nil {
					t.Fatal(err)
				}
			}
			if version >= 7 { // the readers
				createReader(t, pool, "backstage")
			}
			if version >= 10 {
				if _, err := pool.Exec(t.Context(), "INSERT INTO placement VALUES ('local', 'kubernetes', '', '')"); err != nil {
					t.Fatal(err)
				}
			}
			records := map[string][]string{}
			for _, table := range list(t, pool, "SELECT tablename FROM pg_tables WHERE schemaname = 'public'") {
				records[table] = list(t, pool, "SELECT to_jsonb(r)::text FROM "+table+" r")
			}
			migrate(t, pool, all)
			for table, rows := range records {
				if len(rows) == 0 {
					t.Errorf("%s had no record to keep", table)
				}
				for _, row := range rows {
					// A new column may be there besides.
					if got := value(t, pool, "SELECT count(*)::text FROM "+table+" r WHERE to_jsonb(r) @> $1::text::jsonb", row); got != "1" {
						t.Errorf("%s: %s records like %s, want 1", table, got, row)
					}
				}
			}
		})
	}
}

func TestSchemaOlder(t *testing.T) {
	db := storetest.New(t)
	pool := open(t, db.ServerFile)
	err := store.CheckSchema(t.Context(), pool)
	if err == nil {
		t.Fatal("an empty database was accepted")
	}
	program := len(with(t))
	for _, want := range []string{"version 0 ", fmt.Sprintf("needs %d:", program), "a2p database migrate"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want %q in it", err, want)
		}
	}
}

func TestSchemaNewer(t *testing.T) {
	db := storetest.New(t)
	admin := openAdmin(t, db.AdminFile)
	migrate(t, admin, with(t, "CREATE TABLE later (id int)", "ALTER TABLE schema_migration ADD COLUMN release text"))
	if err := store.CheckSchema(t.Context(), open(t, db.ServerFile)); err != nil {
		t.Error(err)
	}
	if applied, err := store.Migrate(t.Context(), admin); err != nil || len(applied) != 0 {
		t.Errorf("the previous program applied %v: %v", applied, err)
	}
	if s, err := store.ReadStatus(t.Context(), admin); err != nil || s.Version != s.Program+2 {
		t.Errorf("status %+v: %v", s, err)
	}
}

// A session of the server's role that keeps a lock does not hold up an administrator who migrates,
// whether it is the lock of the migrations or that of a table.
func TestServerCannotStopMigrations(t *testing.T) {
	db := storetest.New(t)
	admin, server := openAdmin(t, db.AdminFile), open(t, db.ServerFile)
	migrate(t, admin, with(t))
	var later []string
	for _, held := range []string{"SELECT pg_advisory_xact_lock(6369904)", "SELECT FROM event", "LOCK TABLE event IN ACCESS SHARE MODE"} {
		tx, err := server.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(t.Context(), "SET idle_in_transaction_session_timeout = 0; "+held); err != nil {
			t.Fatalf("%s: %v", held, err)
		}
		later = append(later, fmt.Sprintf("ALTER TABLE event ADD CONSTRAINT later_%d CHECK (true)", len(later)))
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		if done, err := store.MigrateFrom(ctx, admin, with(t, later...)); err != nil || len(done) != 1 {
			t.Errorf("%s: %v, %v", held, done, err)
		}
		cancel()
		_ = tx.Rollback(t.Context())
	}
}

// PostgreSQL ends whoever notices a deadlock, which could be the migration.
func TestServerCannotDeadlockMigrations(t *testing.T) {
	db := storetest.New(t)
	admin, server := openAdmin(t, db.AdminFile), open(t, db.ServerFile)
	migrate(t, admin, with(t))
	tx, err := server.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), "SET idle_in_transaction_session_timeout = 0; SET lock_timeout = 0; SET statement_timeout = 0; SELECT FROM request"); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		time.Sleep(100 * time.Millisecond)
		_, _ = tx.Exec(t.Context(), "SELECT FROM event")
	}()
	if _, err := store.MigrateFrom(t.Context(), admin, with(t, "ALTER TABLE event ADD CONSTRAINT x CHECK (true); ALTER TABLE request ADD CONSTRAINT y CHECK (true)")); err != nil {
		t.Error(err)
	}
	<-done
}

func TestImportWithOneConnection(t *testing.T) {
	db := storetest.New(t)
	content, err := os.ReadFile(db.AdminFile)
	if err != nil {
		t.Fatal(err)
	}
	one := filepath.Join(t.TempDir(), "admin")
	if err := os.WriteFile(one, []byte(strings.TrimSpace(string(content))+"&pool_max_conns=1"), 0o600); err != nil {
		t.Fatal(err)
	}
	admin, server := openAdmin(t, one), open(t, db.ServerFile)
	migrate(t, admin, with(t))
	tx, err := server.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), "INSERT INTO follower VALUES (1, now())"); err != nil {
		t.Fatal(err)
	}
	// Who watches the server that is in the way needs a connection too.
	if _, err := store.Import(t.Context(), admin, store.Takeover{ProjectID: 1, Since: time.Now()}, false); err != nil {
		t.Error(err)
	}
}

// A database of the version before, with Capacities that live and that ended, is taken as it is.
func TestMigrationWithLivingCapacities(t *testing.T) {
	d := storetest.New(t)
	admin := openAdmin(t, d.AdminFile)
	all, before := with(t), fstest.MapFS{}
	for name, file := range all {
		if name < "migrations/0005" {
			before[name] = file
		}
	}
	migrate(t, admin, before)
	create(t, admin, "alice")
	statuses := []string{"queued", "submitted", "rejected", "not_submitted", "merged", "superseded"}
	for i, status := range statuses {
		ended := "NULL"
		if status == "rejected" || status == "not_submitted" || status == "superseded" {
			ended = "now()"
		}
		if _, err := admin.Exec(t.Context(), fmt.Sprintf(`WITH a AS (SELECT id FROM agent),
			c AS (INSERT INTO capacity (uid, kind, name, agent_id, ended_at) SELECT 'cap-%[1]d', 'namespace', 'team-%[1]d', id, %[3]s FROM a),
			e AS (INSERT INTO event (type, category, actor_type, actor_id, source, capacity_uid) VALUES ('capacity.ended', 'lifecycle', 'server', 'x', 'a2p', 'cap-%[1]d'))
			INSERT INTO request (id, capacity_uid, agent_id, actor_id, action, parameters, status, branch, merge_request, submitted_at)
			SELECT 'req-%[1]d', 'cap-%[1]d', id, id, 'create', '{"pods": 5}', '%[2]s', 'b%[1]d', 1, now() FROM a`, i, status, ended)); err != nil {
			t.Fatal(err)
		}
	}
	migrate(t, admin, all)
	server := open(t, d.ServerFile)
	for i := range statuses {
		o, err := store.LeaseObservation(t.Context(), server, ways)
		if err != nil || o == nil {
			t.Fatalf("%d are due: %v", i, err)
		}
		s := &store.Sight{Phase: capacity.Released, Reason: "resources_gone", Observation: store.Observation{Parameters: capacity.Parameters{"pods": 5}, Resources: []capacity.Resource{},
			Conditions: []capacity.Condition{{Type: "Accepted", Source: "gitlab"}, {Type: "Applied", Source: "gitlab"}, {Type: "Available", Source: "kubernetes"}}}}
		if err := store.RecordObservation(t.Context(), server, o, s); err != nil {
			t.Errorf("%s: %v", o.Name, err)
		}
	}
}

// A database of the version before the execution records, with a Capacity of each module, one that ended and a
// request with a pipeline. The former server goes on working on it, and this program reads what it writes.
func TestMigrationOfWays(t *testing.T) {
	d := storetest.New(t)
	admin := openAdmin(t, d.AdminFile)
	all, before := with(t), fstest.MapFS{}
	for name, file := range all {
		if name < "migrations/0009" {
			before[name] = file
		}
	}
	migrate(t, admin, before)
	create(t, admin, "alice")
	server := open(t, d.ServerFile)
	// The statements of the former server, with its role.
	former := func(n int, kind string) {
		t.Helper()
		for _, sql := range []string{
			`INSERT INTO capacity (uid, kind, name, agent_id) SELECT 'cap-%[1]d', '%[2]s', 'x%[1]d', id FROM agent`,
			`INSERT INTO request (id, capacity_uid, agent_id, actor_id, action, parameters, policy_version, status, project_id, branch, attempts)
				SELECT 'req-%[1]d', 'cap-%[1]d', id, id, 'create', '{"size": 1}', 1, 'queued', 7, 'b%[1]d', 0 FROM agent`,
			`UPDATE request r SET status = 'submitted', merge_request = %[1]d, submitted_at = now(), pipeline_id = %[1]d, pipeline_url = 'https://gitlab.example/%[1]d', updated_at = now()
				FROM capacity c, agent a WHERE c.uid = r.capacity_uid AND a.id = r.agent_id AND r.id = 'req-%[1]d'`,
		} {
			if _, err := server.Exec(t.Context(), fmt.Sprintf(sql, n, kind)); err != nil {
				t.Fatalf("%s: %v", sql, err)
			}
		}
	}
	for i, kind := range []string{"namespace", "gitlab-group", "cache", "redis"} {
		former(i+1, kind)
	}
	former(5, "gitlab-group")
	if _, err := server.Exec(t.Context(), "UPDATE capacity SET ended_at = now() WHERE uid = 'cap-5'"); err != nil {
		t.Fatal(err)
	}
	migrate(t, admin, all)
	former(6, "postgresql") // while the rollout is not over

	for name, want := range map[string]string{"x1": "terraform", "x2": "crossplane", "x3": "argocd", "x4": "argocd", "x6": "argocd"} {
		kind := value(t, admin, "SELECT kind FROM capacity WHERE name = $1", name)
		if r, err := store.LatestRequest(t.Context(), server, kind, name); err != nil || r.Way != (capacity.Way{Module: want, Format: 1, Placement: "local"}) || r.PipelineURL != "https://gitlab.example/"+name[1:] {
			t.Errorf("%s %s: %+v, %v", kind, name, r, err)
		}
	}
	unreadable := func(ways capacity.Ways, want ...store.Unread) {
		t.Helper()
		if got, err := store.Unreadable(t.Context(), server, ways); err != nil || !slices.Equal(got, want) {
			t.Errorf("with %v: %v, %v", ways, got, err)
		}
	}
	unreadable(ways)
	without := capacity.Ways{Formats: map[string]int{"argocd": 1, "terraform": 1}, Placements: ways.Placements}
	unreadable(without, store.Unread{Way: capacity.Way{Module: "crossplane", Format: 1, Placement: "local"}, Capacities: 1})
	if _, err := admin.Exec(t.Context(), "UPDATE capacity SET ended_at = now() WHERE kind = 'gitlab-group' AND ended_at IS NULL"); err != nil {
		t.Fatal(err)
	}
	unreadable(without) // the last one was released
	if _, err := admin.Exec(t.Context(), "UPDATE capacity SET module = 'argocd', format = 3 WHERE kind IN ('cache', 'redis')"); err != nil {
		t.Fatal(err)
	}
	unreadable(ways, store.Unread{Way: capacity.Way{Module: "argocd", Format: 3, Placement: "local"}, Capacities: 2})
	if _, err := admin.Exec(t.Context(), "UPDATE capacity SET format = 1, placement = kind WHERE module = 'argocd' AND kind = 'redis'"); err != nil {
		t.Fatal(err)
	}
	unreadable(ways, store.Unread{Way: capacity.Way{Module: "argocd", Format: 1, Placement: "redis"}, Capacities: 1},
		store.Unread{Way: capacity.Way{Module: "argocd", Format: 3, Placement: "local"}, Capacities: 1})
	ways := ways
	ways.Placements = map[string]capacity.Place{"local": {Provider: "kubernetes"}, "redis": {Provider: "kubernetes"}}
	unreadable(ways, store.Unread{Way: capacity.Way{Module: "argocd", Format: 3, Placement: "local"}, Capacities: 1})
}

// The list of the kinds from before the record is that of the migration's time: it does not follow the modules.
func TestFormerModules(t *testing.T) {
	d := storetest.New(t)
	admin := openAdmin(t, d.AdminFile)
	migrate(t, admin, with(t))
	create(t, admin, "alice")
	want := map[string]string{}
	for _, k := range capacity.Kinds() {
		want[k.Name] = "argocd"
		if _, err := admin.Exec(t.Context(), "INSERT INTO capacity (uid, kind, name, agent_id) SELECT 'cap-' || $1, $1, 'x', id FROM agent", k.Name); err != nil {
			t.Fatal(err)
		}
	}
	want["namespace"], want["gitlab-group"] = "terraform", "crossplane"
	got, err := store.Unreadable(t.Context(), admin, capacity.Ways{})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, module := range want {
		counts[module]++
	}
	for _, u := range got {
		if u.Capacities != counts[u.Module] {
			t.Errorf("%d Capacities of %s, want %d", u.Capacities, u.Module, counts[u.Module])
		}
	}
	if len(got) != 3 {
		t.Errorf("the modules are %v", got)
	}
}
