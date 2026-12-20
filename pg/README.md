# pg

The PostgreSQL ground the other packages stand on.

```
go get github.com/sociodo/socio-libs/pg
```

## One contract, two drivers

A package that touches the database must not choose the driver for you, and
it must be able to run inside **your** transaction — enqueueing an email in
the same transaction as the order that triggered it is the whole point of an
outbox.

So every package in socio-libs declares a small interface with only the
methods it calls, written in terms of `pg.Rows`, `pg.Row` and `pg.Result`.
You wrap what you have:

```go
pg.Pgx(pool)         // *pgxpool.Pool, *pgx.Conn, pgx.Tx
pg.SQLDB(db)         // *sql.DB
pg.SQLConn(conn)     // *sql.Conn
pg.PgxTx(tx)         // pgx.Tx, as a pg.Tx
pg.SQLTx(tx)         // *sql.Tx, as a pg.Tx
```

SQL uses `$n` placeholders, and "no rows" is `pg.ErrNoRows` with either
driver. `pg.Tx` is a `pg.DB` known to be a transaction, for the functions that
need one.

Scan into what both drivers agree on: strings, bytes, bools, numbers,
`time.Time`, their `sql.Null*` forms. Past that they differ (pgx scans `text[]`
into `[]string` and `jsonb` into a map; `database/sql` does neither, and
converts text into an int where pgx refuses), so a package that scans
anything else tests both adapters. Scan a uuid into a string.

### Bun

Pass what is underneath, never the Bun value:

```go
pg.SQLDB(bunDB.DB)
pg.SQLTx(bunTx.Tx)
```

Bun's `QueryContext` formats the arguments into the SQL text itself, with its
own `?` placeholders, and sends the driver none: a `$1` query through a
`*bun.DB` fails. The adapters take the concrete `database/sql` types, so
passing a `*bun.DB` does not compile. The `database/sql` adapters are tested
with pgx's `stdlib` driver.

## Tenants, with row-level security as the net

```go
err := pg.WithTenant(ctx, pool, tenantID, func(ctx context.Context, tx pgx.Tx) error {
    // every query here runs with app.tenant_id = tenantID
})
```

`WithTenantSQL` does the same for `database/sql`. Inside a transaction you
already have — a Bun `RunInTx` — call `pg.SetTenant(ctx, pg.SQLTx(tx.Tx), id)`
first.

- **One tenant per transaction.** Setting the same one again is a no-op;
  another one returns `ErrTenantAlreadySet` and changes nothing. A savepoint
  does not scope the setting, so without this a nested `WithTenant` for
  another tenant would switch the outer transaction for everything after it.
- The setting is **local to the transaction**. It is gone at COMMIT or
  ROLLBACK, so the next request that borrows the connection starts without a
  tenant. It is safe behind a pooler in transaction mode.
- `SetTenant` **takes a `pg.Tx`**, so passing a pool does not compile: outside
  a transaction a local setting lasts one statement, and the queries after it
  would run with no tenant.
- An empty tenant is refused (`ErrNoTenant`), never treated as "none".
- The tenant is a query parameter, never part of the SQL text.

Row-level security is the safety net, not the filter: your queries still
filter by tenant. A policy that works with this package:

```sql
ALTER TABLE invoice ENABLE ROW LEVEL SECURITY;
ALTER TABLE invoice FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON invoice
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);
```

- `current_setting(name, true)` gives NULL instead of an error when the
  setting was never defined on the connection.
- `NULLIF(…, '')`: after any transaction on a connection has set the value
  locally, the setting stays defined there, **empty**. Without `NULLIF`,
  `''::uuid` fails every query made outside a tenant.
- `FORCE`: without it, the table owner skips the policy.
- `WITH CHECK`: without it, a tenant can write rows that belong to another.

Connect the application with a role that neither owns the tables nor has
`BYPASSRLS`; superusers always bypass row-level security. Migrations run with
the owner.

The tests prove the parts that matter on a real server: a tenant sees only its
rows, the same pooled connection sees nothing afterwards (also after a
rollback and after a panic), and writing or moving a row into another tenant
is refused.

## A pool with a ceiling

```go
pool, err := pg.Open(ctx, pg.Config{URL: url, MaxConns: 8})
```

- `MaxConns` is a **ceiling**. When the URL sets `pool_max_conns`, it can only
  lower it: that URL is your share of the server's connections, and every
  process of the application has to fit inside it together.
- Idle connections close after 5 minutes (`DefaultMaxConnIdleTime`), before a
  server with `idle_session_timeout` cuts them and the next query through a
  dead connection fails with 57P05.
- `Open` pings, so a wrong URL fails at start-up.
- No error repeats the password, and printing or logging a `Config` never
  prints the URL.

pgx fills in what the URL leaves out from the `PG*` environment variables,
`~/.pgpass` and the service file, and `sslmode` defaults to `prefer`, which an
attacker on the network can downgrade to plaintext. Use a complete URL, with
`sslmode=verify-full` across any network you do not control.

`pg.SQL(pool)` is the same pool as a `*sql.DB` for Bun or goose. Use it instead
of `sql.Open(url)`, which forwards `pool_max_conns` to the server as a runtime
parameter and gets the connection refused.

## Migrations

```go
//go:embed *.sql
var files embed.FS

m, err := pg.NewMigrator(pg.SQL(pool), pg.Migrations{FS: files})
err = m.Up(ctx)                 // under an advisory lock: one instance migrates
pending, err := m.Pending(ctx)  // for /readyz; no lock, read-only
```

- `Up` takes a Postgres advisory lock, so two instances starting at once do not
  run the same migration twice (tested with four at once, and with eight
  creating the version table's schema on a fresh database). The lock belongs to
  the session: migrate over a direct connection, not through a pooler in
  transaction mode.
- `Pending` takes no lock and only reads the version table, so it works with
  the application's role and never waits behind a running migration. A
  database **ahead** of the binary — the previous release still running after
  a new one migrated — is not pending.
- A schema-qualified `Table` (`"core.goose_db_version"`) makes `Up` create the
  schema first.
- `UpTo` and `DownTo` exist for tests: every `Down` deserves to be run once.
  Never wire `DownTo` to anything production can reach; `DownTo(ctx, 0)` drops
  everything.

## What it does not do

No query builder, no ORM, no repository layer. It does not know your tables,
your roles or your tenants; it gives every package the same way in, and makes
the safe way the easy one.
