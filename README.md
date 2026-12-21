# socio-libs

Go packages extracted from applications that already run in production. None
was written "just in case": each one exists because the same problem got
solved twice, and the second time it was cheaper to share than to copy.

```
go get github.com/sociodo/socio-libs
```

| Package | What it solves |
|---|---|
| [`pg`](pg) | The database contract every package uses (pgx **and** `database/sql`/Bun), tenant isolation with row-level security, a capped pool, embedded migrations. |
| [`auth/rbac`](auth) | Role permissions that **explain the refusal**: "You can't void a document. Management can." |
| [`auth/throttle`](auth) | Login brute-force brake keyed on email **and** the IP your own proxies saw. |
| [`auth/session`](auth) | The schema-free half of a session: token, stored hash, cookie, CSRF, same-origin. |
| [`auth`](auth) | Password hashing with bcrypt, compared in constant time. |
| [`nitro`](nitro) | List views over Bun: search, filters, sort and pagination from an **allowlist**, plus mandatory row-level scope. |
| [`nitro/ui`](nitro) | templ + htmx components for those lists, with a neutral stylesheet. |

## What these packages have in common

- **They know nothing about your schema.** No middleware resolves session →
  user → tenant: that depends on how each database is shaped, and making it
  generic with interfaces costs more than the two hundred lines each
  application writes once. A package that needs tables documents their DDL,
  and your migration creates them.
- **Configuration is passed in, never read.** No package reads environment
  variables, files or flags. You build a `Config`; where its values come from
  is up to you.
- **Your words, not ours.** Packages that produce text a user sees take the
  phrases from you. The zero value is plain English.
- **pgx or `database/sql`, including Bun.** Packages that touch the database
  ask for a small interface and come with adapters for both; see `pg`.
- **Tested against a real PostgreSQL.** Locks, constraints and row-level
  security are behaviour, and an in-memory fake does not have them.

## Versions

The module is `v0`: the API may change between minor versions while the
packages find their final shape. Pin a version and read the release notes
before upgrading.

## Development

```
export SOCIOLIBS_TEST_DATABASE_URL=postgres://user:pass@localhost:5432/sociolibs_test?sslmode=disable
make test
```

The test database must allow creating roles and tables: the row-level
security tests create a role without `BYPASSRLS` and switch to it.

| Target | What it does |
|---|---|
| `make test` | vet, and every test against the database |
| `make policy` | the rules library code lives by (`internal/policy`) |
| `make fuzz-short` | every fuzz target, 15 seconds each |
| `make bench` | the benchmarks of the hot paths |
| `make vuln` | `govulncheck` |
| `make generate` | regenerate the templ components |

Contributions go through pull requests; see [SECURITY.md](SECURITY.md) for
how changes get in and how to report a vulnerability.

## License

MIT. See [LICENSE](LICENSE).
