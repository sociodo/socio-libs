package nitro

import (
	"net/http"
	"net/url"
	"testing"
)

// Building a list's query: parse the request, apply search, filters and sort,
// render the SQL.
func BenchmarkApply(b *testing.B) {
	r := &http.Request{Method: "GET", URL: &url.URL{Path: "/x", RawQuery: "q=ana%20maria&sort=-created&status=active&active=true&page=3"}}
	b.ReportAllocs()
	for b.Loop() {
		p := ParseParams(r, cfg())
		_ = Apply(testDB.NewSelect().TableExpr("users u").ColumnExpr("u.id"), cfg(), p).String()
	}
}
