package store

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var embedded embed.FS

// migrationLock is the advisory lock of whoever migrates. Any number does, if it never changes.
const migrationLock = 0x613270

type migration struct {
	version           int
	name, sha256, sql string
}

// readMigrations returns the migrations in order. The numbers have no gap, so that the
// position is the version.
func readMigrations(files fs.FS) ([]migration, error) {
	names, err := fs.Glob(files, "migrations/*.sql")
	if err != nil {
		return nil, err
	}
	var all []migration
	for i, name := range names {
		content, err := fs.ReadFile(files, name)
		if err != nil {
			return nil, err
		}
		m := migration{version: i + 1, name: strings.TrimSuffix(path.Base(name), ".sql"), sql: string(content)}
		if !strings.HasPrefix(m.name, fmt.Sprintf("%04d_", m.version)) {
			return nil, fmt.Errorf("migration %s must have the number %04d", m.name, m.version)
		}
		sum := sha256.Sum256(content)
		m.sha256 = hex.EncodeToString(sum[:])
		all = append(all, m)
	}
	return all, nil
}

// applied returns the checksum of each version the database has: none before the first migration.
func applied(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}) (map[int]string, error) {
	sums := map[int]string{}
	var version int
	var sum string
	rows, err := db.Query(ctx, "SELECT version, sha256 FROM schema_migration")
	if err == nil {
		_, err = pgx.ForEachRow(rows, []any{&version, &sum}, func() error {
			sums[version] = sum
			return nil
		})
	}
	const undefinedTable = "42P01"
	if refused, ok := errors.AsType[*pgconn.PgError](err); ok && refused.Code == undefinedTable {
		return sums, nil
	}
	return sums, err
}

// Migrate applies the missing migrations of this program, each in a transaction, and returns
// the names of those it applied, also when a later one fails. The pool is an administrator's.
func Migrate(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	return migrate(ctx, pool, embedded)
}

func migrate(ctx context.Context, pool *pgxpool.Pool, files fs.FS) ([]string, error) {
	migrations, err := readMigrations(files)
	if err != nil {
		return nil, err
	}
	pooled, err := pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	// Taken out of the pool: closing the connection gives back the lock and the limits.
	conn := pooled.Hijack()
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	// Neither waiting for another run nor building an index has a limit.
	if _, err := conn.Exec(ctx, "SET statement_timeout = 0; SET lock_timeout = 0"); err != nil {
		return nil, err
	}
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrationLock); err != nil {
		return nil, err
	}
	sums, err := applied(ctx, conn)
	if err != nil {
		return nil, err
	}
	for _, m := range migrations {
		if sum, ok := sums[m.version]; ok && sum != m.sha256 {
			return nil, fmt.Errorf("migration %s was applied with other content: this program and the database do not belong together", m.name)
		}
	}
	var done []string
	for _, m := range migrations {
		if _, ok := sums[m.version]; ok {
			continue
		}
		err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, m.sql); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "INSERT INTO schema_migration (version, name, sha256) VALUES ($1, $2, $3)", m.version, m.name, m.sha256)
			return err
		})
		if err != nil {
			return done, fmt.Errorf("migration %s: %w", m.name, err)
		}
		done = append(done, m.name)
	}
	return done, nil
}

// Status is what an administrator sees of the database.
type Status struct {
	Version int      // of the schema
	Program int      // the version this program needs
	Missing []string // migrations of this program that were not applied
	Tables  []Table
}

// Table is the number of records of a table.
type Table struct {
	Name    string
	Records int64
}

// CheckSchema refuses a schema older than this program. A newer one is fine: migrations only add.
func CheckSchema(ctx context.Context, pool *pgxpool.Pool) error {
	s, err := schema(ctx, pool)
	if err != nil {
		return err
	}
	if len(s.Missing) > 0 {
		return fmt.Errorf("the schema has version %d and this program needs %d: run a2p database migrate", s.Version, s.Program)
	}
	return nil
}

// ReadStatus compares the schema with this program and counts the records.
func ReadStatus(ctx context.Context, pool *pgxpool.Pool) (*Status, error) {
	s, err := schema(ctx, pool)
	if err != nil {
		return nil, err
	}
	rows, err := pool.Query(ctx, "SELECT tablename FROM pg_tables WHERE schemaname = 'public' ORDER BY tablename")
	if err != nil {
		return nil, err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		t := Table{Name: name}
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM "+pgx.Identifier{name}.Sanitize()).Scan(&t.Records); err != nil {
			return nil, err
		}
		s.Tables = append(s.Tables, t)
	}
	return s, nil
}

func schema(ctx context.Context, pool *pgxpool.Pool) (*Status, error) {
	migrations, err := readMigrations(embedded)
	if err != nil {
		return nil, err
	}
	sums, err := applied(ctx, pool)
	if err != nil {
		return nil, err
	}
	s := &Status{Program: len(migrations)}
	for version := range sums {
		s.Version = max(s.Version, version)
	}
	for _, m := range migrations {
		if _, ok := sums[m.version]; !ok {
			s.Missing = append(s.Missing, m.name)
		}
	}
	return s, nil
}
