package pg_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"

	"github.com/sociodo/socio-libs/pg"
)

func TestSetTenantRefusesAnEmptyTenant(t *testing.T) {
	pool := openPool(t, pg.Config{})
	ctx := testCtx(t)
	sqldb := pg.SQL(pool)
	t.Cleanup(func() { _ = sqldb.Close() })

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := pg.SetTenant(ctx, pg.PgxTx(tx), ""); !errors.Is(err, pg.ErrNoTenant) {
		t.Errorf("empty tenant: got %v, want ErrNoTenant", err)
	}
	if err := pg.WithTenant(ctx, pool, "", func(context.Context, pgx.Tx) error { return nil }); !errors.Is(err, pg.ErrNoTenant) {
		t.Errorf("WithTenant, empty tenant: got %v", err)
	}
	if err := pg.WithTenantSQL(ctx, sqldb, "", func(context.Context, *sql.Tx) error { return nil }); !errors.Is(err, pg.ErrNoTenant) {
		t.Errorf("WithTenantSQL, empty tenant: got %v", err)
	}
	// Passing a pool where a transaction is needed does not compile:
	//	pg.SetTenant(ctx, pg.Pgx(pool), "a") // pg.DB does not implement pg.Tx
}

// A transaction has one tenant. A savepoint does not scope set_config, so a
// nested WithTenant for another tenant must be refused, and the outer
// transaction must keep its tenant.
func TestOneTenantPerTransaction(t *testing.T) {
	pool := openPool(t, pg.Config{})
	ctx := testCtx(t)
	current := func(tx pgx.Tx) string {
		var v string
		if err := tx.QueryRow(ctx, "SELECT current_setting('app.tenant_id')").Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	err := pg.WithTenant(ctx, pool, "tenant-a", func(ctx context.Context, tx pgx.Tx) error {
		// Same tenant again, directly or through a savepoint: fine.
		if err := pg.SetTenant(ctx, pg.PgxTx(tx), "tenant-a"); err != nil {
			t.Errorf("same tenant again: %v", err)
		}
		if err := pg.WithTenant(ctx, tx, "tenant-a", func(context.Context, pgx.Tx) error { return nil }); err != nil {
			t.Errorf("nested, same tenant: %v", err)
		}
		// Another tenant, nested: refused.
		inner := pg.WithTenant(ctx, tx, "tenant-b", func(context.Context, pgx.Tx) error {
			t.Error("the nested function ran as another tenant")
			return nil
		})
		if !errors.Is(inner, pg.ErrTenantAlreadySet) {
			t.Errorf("nested, other tenant: got %v, want ErrTenantAlreadySet", inner)
		}
		if err := pg.SetTenant(ctx, pg.PgxTx(tx), "tenant-c"); !errors.Is(err, pg.ErrTenantAlreadySet) {
			t.Errorf("second SetTenant: got %v, want ErrTenantAlreadySet", err)
		}
		if got := current(tx); got != "tenant-a" {
			t.Errorf("the outer transaction now runs as %q", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// rlsFixture builds a table under row-level security, exactly as the package
// doc recommends, and an application pool that connects as a role that
// neither owns the table nor bypasses RLS.
//
// The application pool has ONE connection, so every transaction reuses the
// connection the previous one used: if the tenant leaked from one
// transaction into the next, these tests would see it.
type rlsFixture struct {
	app          *pgxpool.Pool
	table        string
	tenantA      string
	tenantB      string
	rowsA, rowsB int
}

func newRLS(t *testing.T) rlsFixture {
	t.Helper()
	admin := openPool(t, pg.Config{})
	ctx := testCtx(t)
	schema := tempSchema(t, admin)
	role := "app_" + suffix()
	qs := pgx.Identifier{schema}.Sanitize()
	qr := pgx.Identifier{role}.Sanitize()
	table := pgx.Identifier{schema, "invoice"}.Sanitize()

	stmts := []string{
		"CREATE ROLE " + qr + " NOLOGIN NOSUPERUSER NOBYPASSRLS",
		"CREATE TABLE " + table + " (id serial PRIMARY KEY, tenant_id uuid NOT NULL, total int NOT NULL)",
		"ALTER TABLE " + table + " ENABLE ROW LEVEL SECURITY",
		"ALTER TABLE " + table + " FORCE ROW LEVEL SECURITY",
		`CREATE POLICY tenant_isolation ON ` + table + `
		    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
		    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)`,
		"GRANT USAGE ON SCHEMA " + qs + " TO " + qr,
		"GRANT SELECT, INSERT, UPDATE, DELETE ON " + table + " TO " + qr,
		"GRANT USAGE ON ALL SEQUENCES IN SCHEMA " + qs + " TO " + qr,
	}
	for _, s := range stmts {
		if _, err := admin.Exec(ctx, s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+qs+" CASCADE")
		_, _ = admin.Exec(context.Background(), "DROP ROLE IF EXISTS "+qr)
	})

	f := rlsFixture{table: table, tenantA: "0b0a4e4e-0000-4000-8000-00000000000a",
		tenantB: "0b0a4e4e-0000-4000-8000-00000000000b", rowsA: 2, rowsB: 3}
	// The owner seeds the rows with the tenant set, because FORCE applies to
	// the owner too.
	for tenant, n := range map[string]int{f.tenantA: f.rowsA, f.tenantB: f.rowsB} {
		err := pg.WithTenant(ctx, admin, tenant, func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "INSERT INTO "+table+" (tenant_id, total) SELECT $1, g FROM generate_series(1, $2) g", tenant, n)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	cfg, err := pg.ParseConfig(pg.Config{URL: testURL(t), MaxConns: 1})
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns, cfg.MinConns = 1, 0
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET ROLE "+qr)
		return err
	}
	f.app, err = pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.app.Close)
	return f
}

func countIn(t *testing.T, ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, table string) int {
	t.Helper()
	var n int
	// No WHERE on purpose: this is the query that "forgot the filter".
	if err := q.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRowLevelSecurityWithPgx(t *testing.T) {
	f := newRLS(t)
	ctx := testCtx(t)

	t.Run("inside WithTenant, only the tenant's rows", func(t *testing.T) {
		for tenant, want := range map[string]int{f.tenantA: f.rowsA, f.tenantB: f.rowsB} {
			err := pg.WithTenant(ctx, f.app, tenant, func(ctx context.Context, tx pgx.Tx) error {
				if got := countIn(t, ctx, tx, f.table); got != want {
					t.Errorf("tenant %s sees %d rows, want %d", tenant, got, want)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		}
	})

	t.Run("after WithTenant, the same connection sees nothing", func(t *testing.T) {
		// The pool has one connection, already used by a tenant above: the
		// setting is now defined there, empty. This is the case NULLIF covers.
		for range 3 {
			if got := countIn(t, ctx, f.app, f.table); got != 0 {
				t.Fatalf("outside a tenant: %d rows, want 0 (the tenant leaked)", got)
			}
		}
	})

	t.Run("writing into another tenant is refused", func(t *testing.T) {
		err := pg.WithTenant(ctx, f.app, f.tenantA, func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "INSERT INTO "+f.table+" (tenant_id, total) VALUES ($1, 1)", f.tenantB)
			return err
		})
		if err == nil || !strings.Contains(err.Error(), "row-level security") {
			t.Fatalf("want a row-level security violation, got %v", err)
		}
	})

	t.Run("moving a row to another tenant is refused", func(t *testing.T) {
		err := pg.WithTenant(ctx, f.app, f.tenantA, func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE "+f.table+" SET tenant_id = $1", f.tenantB)
			return err
		})
		if err == nil || !strings.Contains(err.Error(), "row-level security") {
			t.Fatalf("want a row-level security violation, got %v", err)
		}
	})

	t.Run("a failed transaction leaves no tenant behind", func(t *testing.T) {
		boom := errors.New("boom")
		err := pg.WithTenant(ctx, f.app, f.tenantA, func(ctx context.Context, tx pgx.Tx) error { return boom })
		if !errors.Is(err, boom) {
			t.Fatalf("got %v", err)
		}
		if got := countIn(t, ctx, f.app, f.table); got != 0 {
			t.Fatalf("after a rollback: %d rows visible without a tenant", got)
		}
	})
}

func TestRowLevelSecurityWithDatabaseSQLAndBun(t *testing.T) {
	f := newRLS(t)
	ctx := testCtx(t)
	sqldb := pg.SQL(f.app)
	t.Cleanup(func() { _ = sqldb.Close() })

	countSQL := func(q interface {
		QueryRowContext(context.Context, string, ...any) *sql.Row
	}) int {
		var n int
		if err := q.QueryRowContext(ctx, "SELECT count(*) FROM "+f.table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	err := pg.WithTenantSQL(ctx, sqldb, f.tenantB, func(ctx context.Context, tx *sql.Tx) error {
		if got := countSQL(tx); got != f.rowsB {
			t.Errorf("WithTenantSQL: %d rows, want %d", got, f.rowsB)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := countSQL(sqldb); got != 0 {
		t.Errorf("after WithTenantSQL: %d rows visible", got)
	}

	// Bun keeps its RunInTx and calls SetTenant on the *sql.Tx underneath.
	bunDB := bun.NewDB(sqldb, pgdialect.New())
	err = bunDB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := pg.SetTenant(ctx, pg.SQLTx(tx.Tx), f.tenantA); err != nil {
			return err
		}
		var n int
		if err := tx.NewRaw("SELECT count(*) FROM "+f.table).Scan(ctx, &n); err != nil {
			return err
		}
		if n != f.rowsA {
			t.Errorf("Bun RunInTx: %d rows, want %d", n, f.rowsA)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := countSQL(sqldb); got != 0 {
		t.Errorf("after Bun's transaction: %d rows visible", got)
	}

	t.Run("a panic rolls back and leaves no tenant", func(t *testing.T) {
		func() {
			defer func() { _ = recover() }()
			_ = pg.WithTenantSQL(ctx, sqldb, f.tenantA, func(ctx context.Context, tx *sql.Tx) error {
				panic("boom")
			})
		}()
		if got := countSQL(sqldb); got != 0 {
			t.Fatalf("after a panic: %d rows visible", got)
		}
	})
}

// The tenant is passed as a parameter, never spliced into SQL: a hostile value
// is just a string that matches no tenant (and fails the uuid cast).
func TestTheTenantIsNeverSQL(t *testing.T) {
	f := newRLS(t)
	ctx := testCtx(t)
	hostile := "x', true); DROP TABLE invoice; --"
	err := pg.WithTenant(ctx, f.app, hostile, func(ctx context.Context, tx pgx.Tx) error {
		var got string
		if err := tx.QueryRow(ctx, "SELECT current_setting('app.tenant_id')").Scan(&got); err != nil {
			return err
		}
		if got != hostile {
			t.Errorf("setting = %q", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = pg.WithTenant(ctx, f.app, f.tenantA, func(ctx context.Context, tx pgx.Tx) error {
		if got := countIn(t, ctx, tx, f.table); got != f.rowsA {
			t.Errorf("the table changed: %d rows", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
