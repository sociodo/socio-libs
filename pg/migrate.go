package pg

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

// DefaultVersionTable is where goose records the applied migrations.
const DefaultVersionTable = "goose_db_version"

// Migrations describes the application's migrations.
type Migrations struct {
	// FS holds the goose SQL files (00001_create_invoice.sql, …) at its root.
	// Usually an embed.FS, so the migrations travel inside the binary and the
	// binary always knows which version of the schema it expects.
	FS fs.FS

	// Table is the version table; DefaultVersionTable when empty. A
	// schema-qualified name ("core.goose_db_version") makes Up create the
	// schema first, because the table has to live somewhere before the first
	// migration runs.
	Table string
}

// Migrator applies migrations and answers whether the database is up to date.
type Migrator struct {
	db     *sql.DB
	table  string
	run    *goose.Provider // with the advisory lock: Up, UpTo, DownTo
	read   *goose.Provider // without it: Pending, Applied
	latest int64
}

// NewMigrator prepares the migrations in m against db (use [SQL] on a pool).
//
// Migrations need a direct connection to the server, not one through a pooler
// in transaction mode: the advisory lock belongs to the session, and a pooler
// can hand the next statement to another session. (Tenants, which live in a
// transaction, are fine behind such a pooler; migrations are not.)
//
// Two providers on purpose: Up takes a session-level advisory lock, so two
// instances starting at once do not run the same migration twice; Pending
// takes no lock at all, so a readiness probe never waits behind a running
// migration and works with a role that can only read the version table.
func NewMigrator(db *sql.DB, m Migrations) (*Migrator, error) {
	if db == nil || m.FS == nil {
		return nil, errors.New("pg: NewMigrator needs a database and the migrations")
	}
	table := m.Table
	if table == "" {
		table = DefaultVersionTable
	}
	// The lock id comes from the version table: two applications sharing a
	// database do not wait for each other, two instances of one do.
	// Probe every second, up to five minutes: goose's default probes every
	// five, which makes every instance after the first wait at least that.
	locker, err := lock.NewPostgresSessionLocker(lock.WithLockID(lockID("goose:"+table)),
		lock.WithLockTimeout(1, 300))
	if err != nil {
		return nil, err
	}
	common := []goose.ProviderOption{goose.WithTableName(table), goose.WithDisableGlobalRegistry(true)}
	run, err := goose.NewProvider(goose.DialectPostgres, db, m.FS,
		append(common, goose.WithSessionLocker(locker))...)
	if err != nil {
		return nil, fmt.Errorf("pg: reading the migrations: %w", err)
	}
	read, err := goose.NewProvider(goose.DialectPostgres, db, m.FS, common...)
	if err != nil {
		return nil, fmt.Errorf("pg: reading the migrations: %w", err)
	}
	var latest int64
	for _, s := range run.ListSources() {
		latest = max(latest, s.Version)
	}
	return &Migrator{db: db, table: table, run: run, read: read, latest: latest}, nil
}

// Up applies every pending migration. Running it again is a no-op.
//
// It needs the role that owns the tables. The application's everyday role
// should not be able to change the schema.
func (m *Migrator) Up(ctx context.Context) error {
	if err := m.ensureSchema(ctx); err != nil {
		return err
	}
	if _, err := m.run.Up(ctx); err != nil {
		return fmt.Errorf("pg: migrating: %w", err)
	}
	return nil
}

// UpTo and DownTo move the schema to a given version. They exist for tests
// that check a migration which moves data from one shape to another, and for
// checking that every Down actually works. Never wire DownTo to anything a
// production process can reach: DownTo(ctx, 0) drops the whole schema.
func (m *Migrator) UpTo(ctx context.Context, version int64) error {
	if err := m.ensureSchema(ctx); err != nil {
		return err
	}
	if _, err := m.run.UpTo(ctx, version); err != nil {
		return fmt.Errorf("pg: migrating up to %d: %w", version, err)
	}
	return nil
}

// DownTo undoes migrations down to version (0 undoes them all).
func (m *Migrator) DownTo(ctx context.Context, version int64) error {
	if _, err := m.run.DownTo(ctx, version); err != nil {
		return fmt.Errorf("pg: migrating down to %d: %w", version, err)
	}
	return nil
}

// Pending reports whether the database lacks a migration this binary
// carries. A database AHEAD of the binary — the previous version still
// running after a newer one migrated — is not pending.
//
// A database that was never migrated has no version table, and that is an
// error: a readiness probe should count it as not ready.
func (m *Migrator) Pending(ctx context.Context) (bool, error) {
	return m.read.HasPending(ctx)
}

// Applied is the highest version applied in the database.
func (m *Migrator) Applied(ctx context.Context) (int64, error) {
	return m.read.GetDBVersion(ctx)
}

// Latest is the highest version among the migrations this binary carries.
func (m *Migrator) Latest() int64 { return m.latest }

// ensureSchema creates the schema of a schema-qualified version table.
//
// Under its own transaction-level advisory lock: CREATE SCHEMA IF NOT EXISTS
// is not safe against itself, and several instances deploying at once onto a
// fresh database fail with a duplicate key on pg_namespace without it.
func (m *Migrator) ensureSchema(ctx context.Context) (err error) {
	schema, _, ok := strings.Cut(m.table, ".")
	if !ok {
		return nil
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1)", lockID("schema:"+schema)); err != nil {
		return fmt.Errorf("pg: locking schema %s: %w", schema, err)
	}
	if _, err = tx.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS "+pgx.Identifier{schema}.Sanitize()); err != nil {
		return fmt.Errorf("pg: creating schema %s: %w", schema, err)
	}
	return tx.Commit()
}

// lockID turns a name into an advisory lock id, stable across processes and
// releases (FNV-1a, 64 bits).
func lockID(name string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("socio-libs/pg:" + name))
	// Wraps on purpose: any int64 is a valid advisory lock key, and the value
	// must stay the same across releases.
	return int64(h.Sum64()) //nolint:gosec // G115: the wrap is the point
}
