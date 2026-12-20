package pg_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"

	"github.com/sociodo/socio-libs/pg"
)

// Every adapter must behave the same: a package written against pg.DB cannot
// know which one it was given.
func TestEveryAdapterBehavesTheSame(t *testing.T) {
	pool := openPool(t, pg.Config{})
	ctx := testCtx(t)
	schema := tempSchema(t, pool)
	table := pgx.Identifier{schema, "item"}.Sanitize()
	if _, err := pool.Exec(ctx, "CREATE TABLE "+table+" (id int PRIMARY KEY, name text NOT NULL)"); err != nil {
		t.Fatal(err)
	}

	sqldb := pg.SQL(pool)
	t.Cleanup(func() { _ = sqldb.Close() })
	bunDB := bun.NewDB(pg.SQL(pool), pgdialect.New())
	t.Cleanup(func() { _ = bunDB.Close() })

	// Each case gets a database and, when it opened a transaction, a way to
	// end it.
	cases := []struct {
		name string
		open func(t *testing.T) (pg.DB, func())
	}{
		{"pgx pool", func(t *testing.T) (pg.DB, func()) { return pg.Pgx(pool), func() {} }},
		{"pgx tx", func(t *testing.T) (pg.DB, func()) {
			tx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return pg.PgxTx(tx), func() { _ = tx.Rollback(ctx) }
		}},
		{"database/sql pool", func(t *testing.T) (pg.DB, func()) { return pg.SQLDB(sqldb), func() {} }},
		{"database/sql tx", func(t *testing.T) (pg.DB, func()) {
			tx, err := sqldb.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			return pg.SQLTx(tx), func() { _ = tx.Rollback() }
		}},
		{"database/sql conn", func(t *testing.T) (pg.DB, func()) {
			c, err := sqldb.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return pg.SQLConn(c), func() { _ = c.Close() }
		}},
		// Bun, the way the package doc says: the *sql.DB / *sql.Tx underneath.
		{"bun db", func(t *testing.T) (pg.DB, func()) { return pg.SQLDB(bunDB.DB), func() {} }},
		{"bun tx", func(t *testing.T) (pg.DB, func()) {
			tx, err := bunDB.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			return pg.SQLTx(tx.Tx), func() { _ = tx.Rollback() }
		}},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			db, done := c.open(t)
			defer done()
			base := (i + 1) * 100

			res, err := db.Exec(ctx, "INSERT INTO "+table+" (id, name) VALUES ($1, $2), ($3, $4)",
				base+1, "ana", base+2, "luis")
			if err != nil {
				t.Fatal(err)
			}
			if res.RowsAffected() != 2 {
				t.Errorf("RowsAffected = %d, want 2", res.RowsAffected())
			}

			// A Go slice for ANY($1): the argument type packages lean on.
			rows, err := db.Query(ctx, "SELECT name FROM "+table+" WHERE id = ANY($1) ORDER BY id",
				[]int{base + 1, base + 2})
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for rows.Next() {
				var n string
				if err := rows.Scan(&n); err != nil {
					t.Fatal(err)
				}
				names = append(names, n)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			if err := rows.Close(); err != nil {
				t.Fatal(err)
			}
			if err := rows.Close(); err != nil {
				t.Errorf("closing twice: %v", err)
			}
			if len(names) != 2 || names[0] != "ana" || names[1] != "luis" {
				t.Errorf("names = %v", names)
			}

			var n string
			err = db.QueryRow(ctx, "SELECT name FROM "+table+" WHERE id = $1", -1).Scan(&n)
			if !errors.Is(err, pg.ErrNoRows) {
				t.Errorf("no row: got %v, want pg.ErrNoRows", err)
			}
		})
	}
}

// A query error surfaces from Query itself or from Err, never as a silently
// short result.
func TestQueryErrorsSurface(t *testing.T) {
	pool := openPool(t, pg.Config{})
	ctx := testCtx(t)
	sqldb := pg.SQL(pool)
	t.Cleanup(func() { _ = sqldb.Close() })
	for name, db := range map[string]pg.DB{"pgx": pg.Pgx(pool), "database/sql": pg.SQLDB(sqldb)} {
		t.Run(name, func(t *testing.T) {
			rows, err := db.Query(ctx, "SELECT 1/(3 - g) FROM generate_series(1, 5) g")
			if err == nil {
				for rows.Next() {
				}
				err = rows.Err()
				_ = rows.Close()
			}
			if err == nil {
				t.Fatal("a division by zero halfway through the rows went unnoticed")
			}
			if _, err := db.Exec(ctx, "SELECT * FROM no_such_table"); err == nil {
				t.Error("Exec on a missing table returned no error")
			}
		})
	}
}

// The database/sql adapters take the concrete types on purpose: a *bun.DB
// formats the arguments itself and would break every $1 query. This test
// documents the trap the signature avoids.
func TestBunFormatsArgumentsItself(t *testing.T) {
	pool := openPool(t, pg.Config{})
	ctx := testCtx(t)
	bunDB := bun.NewDB(pg.SQL(pool), pgdialect.New())
	t.Cleanup(func() { _ = bunDB.Close() })

	var viaBun sql.NullInt64
	err := bunDB.QueryRowContext(ctx, "SELECT $1::int", 7).Scan(&viaBun)
	if err == nil && viaBun.Int64 == 7 {
		t.Skip("this Bun version passes arguments through; the adapters still take *sql.DB")
	}
	var viaAdapter int
	if err := pg.SQLDB(bunDB.DB).QueryRow(ctx, "SELECT $1::int", 7).Scan(&viaAdapter); err != nil || viaAdapter != 7 {
		t.Fatalf("through bunDB.DB: %d, %v", viaAdapter, err)
	}
}

var _ = context.Background
