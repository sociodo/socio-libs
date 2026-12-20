package pg

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// TenantSetting is the setting that carries the tenant inside a transaction.
// Row-level security policies read it through current_setting — see the
// package doc for a policy that works.
const TenantSetting = "app.tenant_id"

var (
	// ErrNoTenant: the tenant is empty. An empty tenant is a bug in the
	// caller, never "no tenant": refusing it beats running with whatever the
	// policy does with an empty value.
	ErrNoTenant = errors.New("pg: empty tenant")

	// ErrTenantAlreadySet: the transaction already runs as another tenant.
	//
	// A transaction has ONE tenant. A savepoint does not scope the setting:
	// set_config survives RELEASE SAVEPOINT, so a nested WithTenant for
	// another tenant would switch the outer transaction for everything that
	// follows it, and row-level security would agree with the switch.
	ErrTenantAlreadySet = errors.New("pg: this transaction already runs as another tenant")
)

// SetTenant applies the tenant to the transaction tx (from [PgxTx] or
// [SQLTx]: a pool or a plain connection does not compile, because outside a
// transaction a local setting would last one statement).
//
// Setting the same tenant again is a no-op. Setting a different one returns
// ErrTenantAlreadySet and changes nothing.
func SetTenant(ctx context.Context, tx Tx, tenantID string) error {
	if tenantID == "" {
		return ErrNoTenant
	}
	// One statement checks and sets, so nothing can slip between the two.
	// Parameters, not string building: the value never becomes SQL.
	var got string
	err := tx.QueryRow(ctx, `SELECT set_config($1, $2, true)
		WHERE coalesce(current_setting($1, true), '') IN ('', $2)`, TenantSetting, tenantID).Scan(&got)
	if errors.Is(err, ErrNoRows) {
		return ErrTenantAlreadySet
	}
	if err != nil {
		return fmt.Errorf("pg: setting the tenant: %w", err)
	}
	return nil
}

// Beginner is anything that starts a pgx transaction: *pgxpool.Pool,
// *pgx.Conn, or a pgx.Tx (which starts a savepoint: then the tenant must be
// the one the outer transaction already has, see ErrTenantAlreadySet).
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// WithTenant runs fn in a pgx transaction with the tenant applied. It commits
// when fn returns nil and rolls back when fn returns an error or panics.
func WithTenant(ctx context.Context, db Beginner, tenantID string, fn func(ctx context.Context, tx pgx.Tx) error) error {
	if tenantID == "" {
		return ErrNoTenant
	}
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := SetTenant(ctx, PgxTx(tx), tenantID); err != nil {
			return err
		}
		return fn(ctx, tx)
	})
}

// WithTenantSQL is WithTenant for database/sql. With Bun, either pass
// bunDB.DB here and use the *sql.Tx, or keep RunInTx and call SetTenant with
// SQLTx(tx.Tx) first.
func WithTenantSQL(ctx context.Context, db *sql.DB, tenantID string, fn func(ctx context.Context, tx *sql.Tx) error) (err error) {
	if tenantID == "" {
		return ErrNoTenant
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		// A panic or an early return leaves the transaction open: roll it
		// back so the connection goes back to the pool clean.
		if !committed {
			_ = tx.Rollback()
		}
	}()
	if err := SetTenant(ctx, SQLTx(tx), tenantID); err != nil {
		return err
	}
	if err := fn(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	committed = true
	return nil
}
