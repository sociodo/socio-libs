.PHONY: test generate vet vuln

# The tests need a real PostgreSQL; see README.md.
test:
	@test -n "$$SOCIOLIBS_TEST_DATABASE_URL" || { echo "SOCIOLIBS_TEST_DATABASE_URL is not set: the tests need a real PostgreSQL" >&2; exit 1; }
	go vet ./...
	go test -count=1 ./...

generate:
	go run github.com/a-h/templ/cmd/templ@v0.3.1020 generate

vuln:
	go run golang.org/x/vuln/cmd/govulncheck@v1.1.4 ./...

.PHONY: fuzz-short bench policy

# Runs every Fuzz* target briefly. Seeds live in testdata/fuzz.
fuzz-short:
	@for pkg in $$(go list ./...); do \
	  for f in $$(go test -list '^Fuzz' $$pkg | grep '^Fuzz' || true); do \
	    echo "fuzz $$pkg $$f"; \
	    go test -run='^$$' -fuzz="^$$f$$" -fuzztime=15s $$pkg || exit 1; \
	  done; \
	done

bench:
	go test -run='^$$' -bench=. -benchmem -count=6 ./...

# The rules library code lives by (imports, no init, no hidden Unicode).
policy:
	go test -count=1 ./internal/policy/
