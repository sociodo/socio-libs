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
