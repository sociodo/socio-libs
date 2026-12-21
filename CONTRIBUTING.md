# Contributing to socio-libs

Thank you for looking. The full rules for working in this repository are in
[CLAUDE.md](CLAUDE.md); this page is the short version.

## How a change gets in

- Through a pull request, with CI green, reviewed by the maintainer. Nobody
  pushes to `main`, and every commit is signed.
- A new dependency, or a change to `internal/policy`, `.github/` or
  `.golangci.yml`, needs the maintainer's explicit approval in the pull
  request.
- Only code that already works in a real application gets in, and it gets in
  as it is: improvements come with the consumer that needs them.

## Tests

```
export SOCIOLIBS_TEST_DATABASE_URL=postgres://user:pass@localhost:5432/sociolibs_test?sslmode=disable
make test     # vet and every test, against a real PostgreSQL
make policy   # the rules library code lives by
```

Run tests with `-count=1` (as `make test` does): the policy tests read files
outside their package, which the test cache does not notice.

## Dependency versions

**We raise the minimum version of a dependency only when we have to**: to
fix a vulnerability that affects us, or because we use a feature that only
the newer version has.

The reason is that this is a library. The version in our `go.mod` is a
minimum that Go imposes on every application that imports socio-libs:
raising it to keep up forces every one of them to upgrade too, whether they
wanted to or not. An application is free to use a newer version than ours;
it should never have to because of us.

In practice:

- Dependabot opens one grouped pull request a month for Go modules and one
  for GitHub Actions. Most Go module bumps in it are declined; say in the
  pull request which ones are kept and why.
- Security updates arrive on their own, as soon as they are published, and
  are reviewed first.
- GitHub Actions only run our CI, they are not imposed on anyone: keeping
  them current is fine, pinned by commit SHA.

## Reporting a vulnerability

See [SECURITY.md](SECURITY.md). Please do not open a public issue for it.
