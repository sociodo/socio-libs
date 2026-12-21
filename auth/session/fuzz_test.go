package session

import (
	"net/http"
	"strings"
	"testing"
)

// The header must be present and equal to the expected token; nothing else
// passes, an empty token on either side least of all.
func FuzzCSRFOK(f *testing.F) {
	f.Add("abc", "abc")
	f.Add("", "")
	f.Add("abc", "")
	f.Add("", "abc")
	f.Add("abc", "abd")
	f.Fuzz(func(t *testing.T, got, expected string) {
		r := &http.Request{Header: http.Header{}}
		if got != "" {
			r.Header.Set(CSRFHeader, got)
		}
		sent := r.Header.Get(CSRFHeader) // what survives header canonicalisation
		want := sent != "" && expected != "" && sent == expected
		if CSRFOK(r, expected) != want {
			t.Fatalf("CSRFOK(header %q, expected %q) = %v", sent, expected, !want)
		}
	})
}

// A cross-site request never passes: not when the browser says so, and not
// when Origin names another host.
func FuzzSameOrigin(f *testing.F) {
	f.Add("https://app.example.com", "app.example.com", "")
	f.Add("https://app.example.com:443", "APP.example.com", "same-origin")
	f.Add("https://evil.example", "app.example.com", "")
	f.Add("https://app.example.com@evil.example", "app.example.com", "")
	f.Add("null", "app.example.com", "")
	f.Add("app.example.com", "app.example.com", "")
	f.Add("", "app.example.com", "cross-site")
	f.Fuzz(func(t *testing.T, origin, host, site string) {
		r := &http.Request{Header: http.Header{}, Host: host}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if site != "" {
			r.Header.Set("Sec-Fetch-Site", site)
		}
		if !SameOrigin(r) {
			return
		}
		if s := r.Header.Get("Sec-Fetch-Site"); s != "" && s != "same-origin" && s != "none" {
			t.Fatalf("passed with Sec-Fetch-Site %q", s)
		}
		o := r.Header.Get("Origin")
		if o == "" {
			return
		}
		scheme, oh, ok := strings.Cut(o, "://")
		if !ok || o == "null" {
			t.Fatalf("passed with Origin %q", o)
		}
		if !strings.EqualFold(canonicalHost(oh, scheme), canonicalHost(host, scheme)) {
			t.Fatalf("Origin %q passed for host %q", o, host)
		}
	})
}
