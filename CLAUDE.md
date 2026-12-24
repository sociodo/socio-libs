# socio-libs — rules for working in this repository

This file is the source of truth for how this repository is built. If a task
clashes with something here, ask before doing it. If a rule changes, change it
here first.

## Language: English, everywhere

**Everything in this repository is in English**: identifiers, comments,
package docs, READMEs, test names, test data, error strings and commit
messages.

This repository is the exception to the maintainer's usual convention (code
in English, comments and commits in Spanish). It is public and open source,
and English is what its readers share. The exception applies to this
repository only; the applications that consume it keep their own rules.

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
  the test harness, not the library.) `internal/policy` enforces it: library
  code may not import `os`.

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
- Never commit with a red test. Run the tests with `-count=1` (as `make test`
  and CI do): the policy tests read files outside their package, which the
  test cache does not notice.
- Code that takes input from outside (query strings, headers, connection
  strings) has a fuzz target; `make fuzz-short` runs them all briefly, and
  the inputs a fuzzer found stay in `testdata/fuzz` as regression seeds.
- Hot paths have benchmarks (`make bench`), and where memory matters a
  `testing.AllocsPerRun` budget, so a regression breaks a test.
- Before tagging a version: `bin/check-consumers` builds, vets and tests every
  application that uses these packages against the code here. The list of
  applications lives in `.consumers`, which is not committed; when an
  application starts using the module, add it there.

## Dependencies and license

- MIT (see `LICENSE`).
- Dependencies must be MIT, BSD, Apache-2.0, ISC or MPL-2.0. Anything else
  needs the maintainer's approval.

## Contributing

- Every change goes through a pull request reviewed by the maintainer, with
  CI green. Nobody pushes to `main` directly, and commits are signed.
- Only the maintainer creates version tags, and a tag is never moved: a bad
  release is retracted in `go.mod` and replaced by a new version.
- A new dependency, or a change to `internal/policy`, `.github/` or
  `.golangci.yml`, needs the maintainer's explicit approval in the pull
  request.
- Changes to `auth`, `pg` and `nitro`'s `Scope` get an independent security
  review (by someone who did not write the code), and its result goes in the
  pull request.
- Never mark something done without having run it.

## Security

- How to report a vulnerability, and how changes get in: `SECURITY.md`.
- The rules library code lives by are tests in `internal/policy`: which
  packages each directory may import, no `init`, no `//go:linkname`, no call
  that reaches the network on its own, and no invisible or bidirectional
  Unicode anywhere in the repository (`make policy`). Changing them is
  changing the security policy.
- `.claude/hooks/guard.sh` stops an agent from pushing to `main`, touching
  tags, merging, skipping signatures or editing those files. It guards only
  this repository (any worktree or clone of it): the same commands pass when
  they name another one (`git -C <path>`, `gh --repo`). Its cases are in
  `.claude/hooks/guard_test.sh`. It is a guardrail; the lock is the
  repository's rulesets on GitHub.
