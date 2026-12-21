package pg

import (
	"context"
	"database/sql"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrNoRows is what Row.Scan returns when the query produced no row, with
// either driver: pgx.ErrNoRows wraps it, so errors.Is(err, pg.ErrNoRows)
// holds for both.
var ErrNoRows = sql.ErrNoRows

// Rows is the result of a query, read one row at a time.
//
// Always Close it (closing twice is fine) and check Err after the loop: a
// connection that breaks halfway ends the loop exactly like the last row does.
type Rows interface {
	Next() bool
	Scan(dest ...any) error
	Close() error
	Err() error
}

// Row is the result of a query expected to return at most one row. Scan
// returns ErrNoRows when there was none.
type Row interface {
	Scan(dest ...any) error
}

// Result is what a statement that returns no rows reports.
type Result interface {
	RowsAffected() int64
}

// DB is what every adapter returns, and what satisfies the minimal interface
// any package in socio-libs declares.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (Result, error)
	Query(ctx context.Context, sql string, args ...any) (Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) Row
}

// Tx is a DB that is a transaction. Only [PgxTx] and [SQLTx] make one, so a
// function that needs a transaction — [SetTenant] — says so in its signature
// and a pool passed by mistake does not compile.
type Tx interface {
	DB
	isTx()
}

// ---------------------------------------------------------------------------
// pgx

// PgxQuerier is the shape shared by *pgxpool.Pool, *pgxpool.Conn, *pgx.Conn
// and pgx.Tx.
type PgxQuerier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Pgx adapts a pgx pool, connection or transaction.
func Pgx(q PgxQuerier) DB { return pgxDB{q: q} }

// PgxTx adapts a pgx transaction as a [Tx].
func PgxTx(tx pgx.Tx) Tx { return pgxTx{pgxDB{q: tx}} }

type pgxDB struct{ q PgxQuerier }

type pgxTx struct{ pgxDB }

func (pgxTx) isTx() {}

func (d pgxDB) Exec(ctx context.Context, sql string, args ...any) (Result, error) {
	tag, err := d.q.Exec(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return affected(tag.RowsAffected()), nil
}

func (d pgxDB) Query(ctx context.Context, sql string, args ...any) (Rows, error) {
	rows, err := d.q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgxRows{rows}, nil
}

func (d pgxDB) QueryRow(ctx context.Context, sql string, args ...any) Row {
	return d.q.QueryRow(ctx, sql, args...)
}

// pgxRows gives pgx.Rows the error-returning Close of the contract. pgx
// reports everything through Err, so Close itself has nothing to say.
type pgxRows struct{ r pgx.Rows }

func (r pgxRows) Next() bool             { return r.r.Next() }
func (r pgxRows) Scan(dest ...any) error { return r.r.Scan(dest...) }
func (r pgxRows) Err() error             { return r.r.Err() }
func (r pgxRows) Close() error           { r.r.Close(); return nil }

// ---------------------------------------------------------------------------
// database/sql

type sqlQuerier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// SQLDB adapts a database/sql pool. With Bun, pass bunDB.DB.
func SQLDB(db *sql.DB) DB { return sqlDB{q: db} }

// SQLTx adapts a database/sql transaction as a [Tx]. With Bun, pass bunTx.Tx.
func SQLTx(tx *sql.Tx) Tx { return sqlTx{sqlDB{q: tx}} }

// SQLConn adapts a single database/sql connection.
func SQLConn(c *sql.Conn) DB { return sqlDB{q: c} }

type sqlDB struct{ q sqlQuerier }

type sqlTx struct{ sqlDB }

func (sqlTx) isTx() {}

func (d sqlDB) Exec(ctx context.Context, query string, args ...any) (Result, error) {
	res, err := d.q.ExecContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	// Read now, while the error can still be returned with the call that
	// caused it.
	n, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	return affected(n), nil
}

func (d sqlDB) Query(ctx context.Context, query string, args ...any) (Rows, error) {
	rows, err := d.q.QueryContext(ctx, query, args...) //nolint:rowserrcheck // the caller iterates the rows and checks Err
	if err != nil {
		return nil, err
	}
	return rows, nil
}

func (d sqlDB) QueryRow(ctx context.Context, query string, args ...any) Row {
	return d.q.QueryRowContext(ctx, query, args...)
}

type affected int64

func (a affected) RowsAffected() int64 { return int64(a) }
