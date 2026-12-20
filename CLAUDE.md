# socio-libs — rules for working in this repository

This file is the source of truth for how this repository is built. If a task
clashes with something here, ask before doing it. If a rule changes, change it
here first.

## Language: English, everywhere

**Everything in this repository is in English**: identifiers, comments,
package docs, READMEs, test names, test data, error strings and commit
messages.

This is a deliberate exception to Jearel's global rule (code in English,
comments and commits in Spanish). The repository is public and open source;
English is what its readers share. The exception applies to this repository
only. The applications that consume it keep their own rules.

Text a user sees is not the library's to write. A library ships the mechanism
and takes its phrases from the application through configuration (like
`auth/rbac.Phrases`). The zero value is English or neutral; an application
that speaks Spanish passes its own words.

## What belongs here

- **Only code that already works in a real application.** Something enters
  when the same problem has been solved twice, or when it exists once and a
  second consumer needs it now. Nothing "just in case".
- **Extract as-is.** Moving code here is not the moment to improve it. New
  features arrive with the consumer that needs them.
- **Keep the comments that explain real incidents.** They are the value of
  this code. Anonymize them: no client names, hosts, internal URLs or people.
  "17 people never got the message" stays; who they were does not.
- **No library knows an application's schema.** No middleware that resolves
  session → user → tenant. A library that needs tables documents them (the
  DDL in its package doc or README) and the application puts them in its own
  migrations.
- **Configuration, never environment variables.** A library takes a `Config`
  struct or plain arguments. Reading the environment, files or flags is the
  application's job. (Tests may read `SOCIOLIBS_TEST_DATABASE_URL`; that is
  the test harness, not the library.)

## Layout

- One module, `github.com/sociodo/socio-libs`, while we are in v0.
- No package at the root; everything lives in subpackages (`pg`, `auth/...`,
  `nitro`, ...).
- If one subpackage ever needs its own version, it gets its own `go.mod` in
  that directory. The import path does not change.

## Database access

Every library that touches the database follows the contract in `pg` (read
its package doc before writing one):

- The library declares its own minimal interface — only the methods it calls
  — in terms of `pg.Rows`, `pg.Row` and `pg.Result`.
- Applications pass `pg.Pgx(poolOrTx)` or `pg.SQLDB(db)` / `pg.SQLTx(tx)`.
  Bun applications pass the `*sql.DB` / `*sql.Tx` underneath (`bunDB.DB`,
  `bunTx.Tx`), never the Bun value itself: Bun rewrites the arguments into
  the SQL text and `$1` placeholders break.
- SQL uses `$n` placeholders and runs on PostgreSQL.
- "No rows" is `pg.ErrNoRows`, whichever driver is underneath.

## Tests

- Against a real PostgreSQL: `SOCIOLIBS_TEST_DATABASE_URL`. Locks, triggers,
  constraints and row-level security are part of the behaviour; an in-memory
  double does not have them. Tests that need the database skip with a message
  when the variable is unset; `make test` refuses to run without it.
- Never commit with a red test.
- Before tagging a version: `bin/check-consumers` builds, vets and tests every
  application that uses these packages against the code here. The list of
  applications lives in `.consumers`, which is not committed; when an
  application starts using the module, add it there.

## Dependencies and license

- MIT, copyright Jearel Alcantara.
- Dependencies must be MIT, BSD, Apache-2.0, ISC or MPL-2.0. Anything else
  needs Jearel's approval.

## Working agreement

- Commits are made when Jearel asks for them.
- **No push until Jearel approves the review** of comments, test data and
  fixtures (hosts, clients, secrets) for the public release.
- Never mark something done without having run it.
