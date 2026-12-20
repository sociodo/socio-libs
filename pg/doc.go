// Package pg is the PostgreSQL ground every other package in socio-libs stands
// on: the contract for database access, the adapters that let pgx and
// database/sql (Bun included) meet it, a capped connection pool, tenant
// isolation with row-level security, and embedded migrations.
//
// # The contract
//
// A package that touches the database must not force an application onto a
// driver. Some applications use pgx directly; others use Bun, which sits on
// database/sql. And the moments that matter most — enqueueing an email or
// opening a notice in the same transaction as the action that caused it — need
// the package to run inside the application's own transaction, whatever kind
// it is.
//
// So:
//
//   - Each package declares its own minimal interface with only the methods it
//     calls, written in terms of [Rows], [Row] and [Result]. A package that only
//     inserts asks for Exec and nothing else.
//   - The application wraps what it has with an adapter: [Pgx] for a
//     *pgxpool.Pool, *pgx.Conn or pgx.Tx; [SQLDB] or [SQLConn] for
//     database/sql. Every adapter returns a [DB], which satisfies every such
//     interface. [PgxTx] and [SQLTx] return a [Tx]: a DB that is known to be a
//     transaction, for the functions that need one.
//   - SQL uses $n placeholders.
//   - "No rows" is [ErrNoRows] whichever driver is underneath.
//   - Scan into the types both drivers agree on: string, []byte, bool, the
//     integer and float types, time.Time, their sql.Null* forms and pointers
//     to them. Beyond that the drivers differ — pgx scans text[] into
//     []string and jsonb into a map, database/sql does neither; database/sql
//     converts text into an int, pgx refuses — so a package that scans
//     anything else must test both adapters. A uuid is safest scanned into a
//     string.
//
// Why the value types live here instead of in each package: Go matches method
// signatures exactly. If package notify declared its own Rows type, an adapter
// returning pg.Rows would not satisfy notify's interface, and every package
// would need its own adapters. Sharing three tiny interfaces is the price of
// writing the adapters once.
//
// # Bun
//
// Pass the *sql.DB or *sql.Tx underneath, never the Bun value:
//
//	pg.SQLDB(bunDB.DB)
//	pg.SQLTx(bunTx.Tx)
//
// Bun's own ExecContext and QueryContext format the arguments into the SQL
// text themselves, with Bun's ? placeholders, and hand the driver no
// arguments at all: a $1 query through a *bun.DB fails. The adapters take the
// concrete database/sql types, so passing a *bun.DB does not compile.
//
// The database/sql adapters are tested with pgx's stdlib driver
// (github.com/jackc/pgx/v5/stdlib), which accepts the argument types pgx does
// — Go slices for ANY($1), for instance. Another driver must accept whatever
// arguments the calling package passes.
//
// # Tenants and row-level security
//
// [WithTenant] (pgx) and [WithTenantSQL] (database/sql) run a function inside a
// transaction with the tenant setting ([TenantSetting]) applied. Inside a
// transaction the application already has — a Bun RunInTx, for instance — call
// [SetTenant] first:
//
//	err := bunDB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
//	    if err := pg.SetTenant(ctx, pg.SQLTx(tx.Tx), tenantID); err != nil {
//	        return err
//	    }
//	    // ...
//	})
//
// A transaction has one tenant. Setting the same one again is a no-op;
// setting another returns [ErrTenantAlreadySet] and changes nothing. That
// includes a nested WithTenant on a pgx.Tx: a savepoint does not scope
// set_config, and without this check the inner call would switch the outer
// transaction to another tenant for everything after it.
//
// The setting is local to the transaction (set_config with is_local = true).
// It disappears at COMMIT or ROLLBACK and the connection goes back to the pool
// without a tenant, so it cannot leak into the next request that borrows the
// connection, and it is safe behind a pooler in transaction mode. [SetTenant]
// takes a [Tx], so passing a pool does not compile: outside a transaction a
// local setting would vanish at the end of its own statement and the queries
// after it would run with no tenant at all.
//
// Row-level security is the safety net, not the filter. Queries still filter
// by tenant in their own SQL; the policy exists for the query that forgot. A
// policy that works with this package:
//
//	ALTER TABLE invoice ENABLE ROW LEVEL SECURITY;
//	ALTER TABLE invoice FORCE ROW LEVEL SECURITY;
//	CREATE POLICY tenant_isolation ON invoice
//	    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
//	    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);
//
// Three details in it are load-bearing:
//
//   - current_setting(name, true) returns NULL instead of failing when the
//     setting was never defined on the connection.
//   - NULLIF with the empty string: once any transaction on a connection has
//     set the value locally, the setting stays defined on that connection,
//     empty. Without NULLIF, casting the empty string to uuid raises an error
//     on every query made outside a tenant; with it, the comparison is NULL
//     and no row passes.
//   - FORCE: without it, the table owner skips the policy.
//
// The application must connect with a role that does not own the tables and
// does not have BYPASSRLS (superusers always bypass row-level security).
// Migrations run with the owner; the application runs with the other role.
//
// # Pool
//
// [Open] builds a pgxpool from a [Config]: a ceiling on connections that a
// URL cannot exceed, an idle timeout shorter than the server's, and a ping so
// a bad URL fails at start-up instead of on the first request. [SQL] gives the
// same pool as a *sql.DB, for Bun or goose.
//
// Printing or logging a Config never prints the URL, and no error repeats the
// password.
//
// Two things the pool inherits from pgx and the application should know:
//
//   - pgx fills in what the URL leaves out from the PG* environment variables
//     (PGPASSWORD, PGSSLMODE, …), ~/.pgpass and the service file. This
//     package reads no environment itself, but the URL is not the whole story
//     unless it is complete.
//   - sslmode defaults to prefer, which a network attacker can downgrade to
//     plaintext. Across any network you do not control, put
//     sslmode=verify-full (with sslrootcert) in the URL.
//
// # Migrations
//
// [NewMigrator] runs goose migrations embedded in the binary, under a
// Postgres advisory lock so two instances starting at once do not migrate at
// once. Migrations need a direct connection, not a pooler in transaction mode:
// the lock belongs to the session. [Migrator.Pending] answers a readiness probe with the application's
// role, which only needs to read the version table.
package pg
