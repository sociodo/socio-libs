package i18n

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// Catalogs are files a translator edits by hand.
func FuzzParseCatalog(f *testing.F) {
	f.Add([]byte(englishJSON))
	f.Add([]byte(`{"language":"en","messages":[{"source":"{n} a","source_plural":"{n} as","forms":{"one":"{n}","other":"{x}"}}]}`))
	f.Add([]byte(`{"language":"x-y-z","messages":null}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		c, err := ParseCatalog(data)
		if err != nil {
			return
		}
		// What parses builds a bundle (unless it is the source language)
		// and translates without panicking.
		b, err := New(Config{Source: "und-x-source", Catalogs: []Catalog{c}})
		if err != nil {
			return
		}
		ctx := b.Context(context.Background(), c.Language)
		for _, m := range c.Messages {
			_ = C(ctx, m.Context, m.Source, "n", 1)
			_ = N(ctx, m.Source, m.SourcePlural, 2)
		}
	})
}

// The query string, the cookie and Accept-Language come from the browser.
func FuzzResolve(f *testing.F) {
	f.Add("en", "es", "en-US,en;q=0.9,es;q=0.8", "en", true)
	f.Add("", "", "*;q=0.1, x-klingon", "", false)
	f.Add("zh-Hant-TW-u-nu-hanidec", "en-u-rg-gbzzzz", "es-419;q=abc", "es-DO", true)
	b := testBundle(f)
	f.Fuzz(func(t *testing.T, query, cookie, accept, pref string, signedIn bool) {
		r := httptest.NewRequest(http.MethodGet, "/?lang="+url.QueryEscape(query), nil)
		r.Header.Set("Accept-Language", accept)
		r.Header.Set("Cookie", "lang="+cookie)
		got := b.Resolve(r, User{SignedIn: signedIn, Language: pref})
		if got != "es-DO" && got != "en" {
			t.Fatalf("Resolve returned %q", got)
		}
	})
}

// Texts and their variables come from catalogs and from whatever the
// application passes as values.
func FuzzFill(f *testing.F) {
	f.Add("Hola, {name}", "name", "Ana")
	f.Add("{{a}} {a {} {_1}", "a", "{a}")
	f.Fuzz(func(t *testing.T, s, name, value string) {
		got := fill(s, "1", []any{name, value})
		if len(s) > 0 && got == "" && value != "" {
			t.Fatalf("fill(%q) lost everything", s)
		}
		for _, v := range variables(s) {
			if v == "" {
				t.Fatalf("empty variable name in %q", s)
			}
		}
	})
}
