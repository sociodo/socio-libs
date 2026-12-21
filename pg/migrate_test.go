package pg_test

import (
	"sync"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"

	"github.com/sociodo/socio-libs/pg"
)

// migrationsIn writes two migrations that create tables inside schema.
func migrationsIn(schema string) fstest.MapFS {
	q := pgx.Identifier{schema}.Sanitize()
	return fstest.MapFS{
		"00001_customer.sql": {Data: []byte(`-- +goose Up
CREATE TABLE ` + q + `.customer (id serial PRIMARY KEY, name text NOT NULL);
-- +goose Down
DROP TABLE ` + q + `.customer;
`)},
		"00002_invoice.sql": {Data: []byte(`-- +goose Up
CREATE TABLE ` + q + `.invoice (id serial PRIMARY KEY, customer_id int REFERENCES ` + q + `.customer);
-- +goose Down
DROP TABLE ` + q + `.invoice;
`)},
		"README.md": {Data: []byte("not a migration")},
	}
}

func TestMigrationsUpDownAndReadiness(t *testing.T) {
	pool := openPool(t, pg.Config{})
	ctx := testCtx(t)
	schema := tempSchema(t, pool)
	db := pg.SQL(pool)
	t.Cleanup(func() { _ = db.Close() })

	// A schema-qualified version table that does not exist yet: Up creates
	// the schema it lives in.
	versions := "v_" + suffix()
	t.Cleanup(func() { _, _ = pool.Exec(ctx, "DROP SCHEMA IF EXISTS "+pgx.Identifier{versions}.Sanitize()+" CASCADE") })
	m, err := pg.NewMigrator(db, pg.Migrations{FS: migrationsIn(schema), Table: versions + ".goose_db_version"})
	if err != nil {
		t.Fatal(err)
	}
	if m.Latest() != 2 {
		t.Fatalf("Latest = %d, want 2", m.Latest())
	}
	if _, err := m.Pending(ctx); err == nil {
		t.Error("a never-migrated database must not look ready")
	}

	for i := range 2 { // running it again is a no-op
		if err := m.Up(ctx); err != nil {
			t.Fatalf("Up #%d: %v", i+1, err)
		}
	}
	if pending, err := m.Pending(ctx); err != nil || pending {
		t.Fatalf("after Up: pending=%v err=%v", pending, err)
	}
	if v, err := m.Applied(ctx); err != nil || v != 2 {
		t.Fatalf("Applied = %d, %v", v, err)
	}

	if err := m.DownTo(ctx, 0); err != nil {
		t.Fatalf("every Down must work: %v", err)
	}
	if pending, _ := m.Pending(ctx); !pending {
		t.Error("after DownTo(0) the database should be pending")
	}
	if err := m.UpTo(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if v, _ := m.Applied(ctx); v != 1 {
		t.Errorf("UpTo(1): applied %d", v)
	}
}

// Two instances starting at the same time: both succeed, and each migration
// runs once (a second run would fail on CREATE TABLE).
func TestConcurrentUpRunsEachMigrationOnce(t *testing.T) {
	pool := openPool(t, pg.Config{})
	ctx := testCtx(t)
	schema := tempSchema(t, pool)
	table := schema + ".goose_db_version"

	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for range 4 {
		wg.Go(func() {
			db := pg.SQL(pool)
			defer func() { _ = db.Close() }()
			m, err := pg.NewMigrator(db, pg.Migrations{FS: migrationsIn(schema), Table: table})
			if err == nil {
				err = m.Up(ctx)
			}
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var applied int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM "+pgx.Identifier{schema, "goose_db_version"}.Sanitize()+
		" WHERE version_id > 0 AND is_applied").Scan(&applied); err != nil {
		t.Fatal(err)
	}
	if applied != 2 {
		t.Fatalf("%d applied rows, want 2", applied)
	}
}

func TestNewMigratorNeedsItsInputs(t *testing.T) {
	if _, err := pg.NewMigrator(nil, pg.Migrations{FS: fstest.MapFS{}}); err == nil {
		t.Error("nil database accepted")
	}
}

// On a fresh database, several instances create the version table's schema at
// once. CREATE SCHEMA IF NOT EXISTS is not safe against itself; Up must be.
func TestConcurrentUpCreatesTheSchemaOnce(t *testing.T) {
	pool := openPool(t, pg.Config{})
	ctx := testCtx(t)
	for round := range 4 {
		data := tempSchema(t, pool) // where the migrations create their tables
		versions := "v_" + suffix() // the version table's schema: not created yet
		t.Cleanup(func() { _, _ = pool.Exec(ctx, "DROP SCHEMA IF EXISTS "+pgx.Identifier{versions}.Sanitize()+" CASCADE") })
		var wg sync.WaitGroup
		errs := make(chan error, 8)
		for range 8 {
			wg.Go(func() {
				db := pg.SQL(pool)
				defer func() { _ = db.Close() }()
				m, err := pg.NewMigrator(db, pg.Migrations{FS: migrationsIn(data), Table: versions + ".goose_db_version"})
				if err == nil {
					err = m.Up(ctx)
				}
				errs <- err
			})
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("round %d: %v", round, err)
			}
		}
	}
}
