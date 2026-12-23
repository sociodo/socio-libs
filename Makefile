.PHONY: test generate vet vuln

# The tests need a real PostgreSQL; see README.md.
test:
	@test -n "$$SOCIOLIBS_TEST_DATABASE_URL" || { echo "SOCIOLIBS_TEST_DATABASE_URL is not set: the tests need a real PostgreSQL" >&2; exit 1; }
	go vet ./...
	go test -count=1 ./...

generate:
	go run github.com/a-h/templ/cmd/templ@v0.3.1020 generate

# v1.1.4 panics on Linux ("unexpected expr: *ast.KeyValueExpr") building SSA
# for Go 1.27 code; v1.11.0 does not. Dependabot does not update this pin
# (it is a `go run …@version`, not a go.mod requirement): review it by hand.
vuln:
	go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...

.PHONY: fuzz-short bench policy

# Runs every Fuzz* target briefly. Seeds live in testdata/fuzz.
FUZZTIME ?= 15s
fuzz-short:
	@for pkg in $$(go list ./...); do \
	  for f in $$(go test -list '^Fuzz' $$pkg | grep '^Fuzz' || true); do \
	    echo "fuzz $$pkg $$f"; \
	    go test -run='^$$' -fuzz="^$$f$$" -fuzztime=$(FUZZTIME) $$pkg || exit 1; \
	  done; \
	done

bench:
	go test -run='^$$' -bench=. -benchmem -count=6 ./...

# The rules library code lives by (imports, no init, no hidden Unicode).
policy:
	go test -count=1 ./internal/policy/
