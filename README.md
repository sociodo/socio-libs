# socio-libs

[![ci](https://github.com/sociodo/socio-libs/actions/workflows/ci.yml/badge.svg)](https://github.com/sociodo/socio-libs/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/sociodo/socio-libs.svg)](https://pkg.go.dev/github.com/sociodo/socio-libs)

Go packages for multi-tenant web applications on PostgreSQL — permissions,
login brakes, sessions, list views — extracted from applications that already
ran them in production.

Requires Go 1.26.3 or newer. MIT licensed.

## Install

Take only the packages you use; they share one module.

```
go get github.com/sociodo/socio-libs/auth/rbac
go get github.com/sociodo/socio-libs/auth/throttle
go get github.com/sociodo/socio-libs/nitro
```

## Example: a refusal that says who to ask

Checking a permission is a map lookup. `auth/rbac` also answers the question
that comes right after "no": who *can* do it. The sentence comes out of the
permission matrix, so it cannot fall out of sync with it.

```go
m := rbac.MustNew(rbac.Config{
	Roles: []rbac.Role{
		{Key: "admin", Label: "Admins", Rank: 0},
		{Key: "manager", Label: "Managers", Rank: 1},
		{Key: "viewer", Label: "Viewers", Rank: 2},
	},
	Actions: map[string]string{
		"invoices.view": "see invoices",
		"invoices.void": "void an invoice",
		"keys.create":   "create API keys",
	},
	Grants: map[string][]string{
		"admin":   {"invoices.view", "invoices.void", "keys.create"},
		"manager": {"invoices.view", "invoices.void"},
		"viewer":  {"invoices.view"},
	},
})

if !m.Can("viewer", "invoices.void") {
	fmt.Println(m.Explain("invoices.void"))
}
if !m.Can("manager", "keys.create") {
	fmt.Println(m.Explain("keys.create"))
}
// Output:
// You can't void an invoice. Admins or Managers can.
// You can't create API keys. Admins can.
```

This is `ExampleMatrix_Explain` in
[`auth/rbac/example_test.go`](auth/rbac/example_test.go): `go test` compiles
it and checks its output. `MustNew` validates the catalog at start-up, and the
wording is yours to replace (`rbac.Phrases`).

## Packages

All packages are v0: the API may still change between minor versions. "Used
by" counts the applications that import the package today.

| Package | What it solves | Used by |
|---|---|---|
| [`auth`](auth) | Password hashing with bcrypt, compared in constant time. | 3 apps |
| [`auth/throttle`](auth/throttle) | Login brute-force brake keyed on email **and** the client IP your own proxies saw. | 3 apps |
| [`auth/rbac`](auth/rbac) | Role permissions that explain the refusal. | 2 apps |
| [`auth/session`](auth/session) | The schema-free half of a session: token, stored hash, cookie, CSRF, same-origin. | 1 app |
| [`envelope`](envelope) | Encryption at rest: a data key per record or value, master keys that rotate, and a keyed hash to search by. | 1 app |
| [`fail`](fail) | Errors that never show the client what went wrong inside: the user's sentence, or a fixed one with a reference while the detail goes to the log. | 0 apps |
| [`i18n`](i18n) | Translation with the source text as the key, CLDR plurals, dates and money, the language of each request, and a CI check that keeps unmarked texts from growing. | 0 apps |
| [`nitro`](nitro) | List views: search, filters, sort and pagination from an allowlist, plus a mandatory row scope. | 2 apps |
| [`nitro/ui`](nitro/ui) | templ + htmx components for those lists. | 1 app |
| [`comms`](comms) | Links that open WhatsApp, a call, an SMS, an email or Instagram with the text written; it sends nothing itself. | 2 apps |
| [`notify`](notify) | A bell with what needs attention, opened and closed by what is true, and messages to people through any channel (Web Push first), with urgency and expiry per message, retries that back off and many recipients in parallel. | 2 apps |
| [`pg`](pg) | The database contract the packages share (pgx and `database/sql`), tenant isolation with row-level security, embedded migrations. | 3 apps |

## Principles

- **No knowledge of your schema.** A package that needs tables documents
  their DDL; your migrations create them.
- **Configuration is passed in.** No package reads environment variables,
  files or flags (`internal/policy` enforces it).
- **Your words.** Text a user sees comes from you; the default is plain
  English.
- **pgx or `database/sql`.** Database packages ask for a small interface,
  with adapters for both, Bun included (see [`pg`](pg)).
- **Tested against real PostgreSQL**, with fuzz targets on the code that
  parses outside input.

## Development

```
export SOCIOLIBS_TEST_DATABASE_URL=postgres://user:pass@localhost:5432/sociolibs_test?sslmode=disable
make test     # vet and every test, against the database
make policy   # the rules library code lives by
```

The test database must allow creating roles and tables: the row-level
security tests switch to a role without `BYPASSRLS`. Other targets:
`make fuzz-short`, `make bench`, `make vuln`, `make generate`.

Changes go through pull requests with signed commits, and dependency versions
are raised only when needed: see [CONTRIBUTING.md](CONTRIBUTING.md). To
report a vulnerability: [SECURITY.md](SECURITY.md).

## License

MIT. See [LICENSE](LICENSE).
