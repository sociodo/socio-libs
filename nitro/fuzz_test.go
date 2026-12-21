package nitro

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// literal is a string literal as bun's PostgreSQL dialect writes it: quotes
// around, a quote inside doubled.
var literal = regexp.MustCompile(`'(?:[^']|'')*'`)

// token splits what is left of the SQL once the literals are gone.
var token = regexp.MustCompile(`"[^"]*"|[A-Za-z_][A-Za-z_0-9]*|\S`)

// allowed is every word and quoted identifier the configured list may put in
// its SQL. Anything else came from the query string.
var allowed = map[string]bool{
	"SELECT": true, "FROM": true, "WHERE": true, "AND": true, "OR": true, "ORDER": true, "BY": true,
	"ASC": true, "DESC": true, "ILIKE": true, "unaccent": true, "TRUE": true, "FALSE": true,
	"users": true, "u": true, "id": true,
	`"u"`: true, `"id"`: true, `"name"`: true, `"created_at"`: true, `"status"`: true, `"is_active"`: true,
	"(": true, ")": true, ",": true, ".": true, "=": true, "?": true,
}

// Whatever the query string holds, the SQL only ever contains the configured
// columns and orders; the user's text appears only inside string literals.
func FuzzParseParamsNeverLeaksIntoSQL(f *testing.F) {
	for _, seed := range []string{
		"", "q=ana", "sort=-created", "sort=name;DROP TABLE users", "status=x' OR '1'='1",
		"active=true&q=%25_%5C", "sort=-name&page=-3", "q=a'b''c", "sort=\"u\".\"secret\"",
		"page=99999999999999999999", "unknown=1&status=a&status=b",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		r := &http.Request{Method: "GET", URL: &url.URL{Path: "/x", RawQuery: raw}}
		p := ParseParams(r, cfg())
		if p.Page < 1 || p.Page > MaxPage {
			t.Fatalf("page %d out of [1, %d]", p.Page, MaxPage)
		}
		if n := len([]rune(p.Q)); n > MaxSearchLen {
			t.Fatalf("search of %d characters kept", n)
		}
		for k := range p.Filters {
			if k != "status" && k != "active" {
				t.Fatalf("undeclared filter %q kept", k)
			}
		}
		q := Apply(testDB.NewSelect().TableExpr("users u").ColumnExpr("u.id"), cfg(), p)
		sql := q.String()
		rest := literal.ReplaceAllString(sql, "?")
		if strings.Contains(rest, "'") {
			t.Fatalf("an unbalanced quote in %q", sql)
		}
		for _, tok := range token.FindAllString(rest, -1) {
			if !allowed[tok] {
				t.Fatalf("%q reached the SQL outside a literal:\n%s", tok, sql)
			}
		}
		if i := strings.Index(sql, "ORDER BY "); i >= 0 {
			order := sql[i:]
			if !regexp.MustCompile(`^ORDER BY "u"\."(name|created_at)" (ASC|DESC)$`).MatchString(order) {
				t.Fatalf("unexpected order: %q", order)
			}
		}
	})
}
