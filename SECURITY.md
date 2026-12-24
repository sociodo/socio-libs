# Security policy

## Reporting a vulnerability

Please report vulnerabilities privately through GitHub:
<https://github.com/sociodo/socio-libs/security/advisories/new> (or
**Security → Report a vulnerability** on this repository). Do not open a
public issue.

Include what you found, how to reproduce it and which versions are affected.
You will get an answer within a few days, and credit in the release notes if
you want it.

## Supported versions

The project is in v0. Fixes go to the latest tagged version; there are no
backports.

## How changes get in

- Every change goes through a pull request reviewed by the maintainer, with all
  checks green. Nobody pushes to `main` directly.
- Commits on `main` are signed. Version tags are created only by the
  maintainer and are never moved; a bad release is retracted with `retract` in
  `go.mod` and replaced by a new version.
- Library code may only import an approved set of packages, has no `init`
  functions and never reaches the network on its own. `internal/policy`
  enforces this as tests.
- Dependencies are kept few on purpose. A new one needs the maintainer's
  approval.
