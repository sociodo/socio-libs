// Package session holds the schema-free half of a browser session: the random
// token, the hash that is stored instead of it, the cookie that carries it,
// the CSRF check and the same-origin check for the login form.
//
// The other half — the table, the user it points to, the tenant it has
// selected — depends on each database, and stays in the application. That is
// the line the rest of package auth draws too: no middleware, no store
// interface.
//
// The shape it assumes:
//
//	token, hash := session.NewToken()
//	// INSERT INTO session (token_hash, user_id, csrf, expires_at) VALUES (hash, …)
//	cookie.Set(w, token)
//
//	// on each request
//	token := cookie.Read(r)
//	// SELECT … WHERE token_hash = session.Hash(token) AND expires_at > now()
//	if r.Method != "GET" && !session.CSRFOK(r, row.CSRF) { 403 }
package session

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"
	"time"
)

// CSRFHeader is where the page sends the session's CSRF token on every
// request that changes something.
const CSRFHeader = "X-CSRF-Token"

// Random returns n random bytes, URL-safe base64 encoded. It panics if the
// system has no randomness: there is nothing safe to do without it.
func Random(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// NewToken returns a fresh session token for the cookie and the hash to store.
// Only the hash goes in the database: a copy of the table does not let anyone
// in.
func NewToken() (token, hash string) {
	token = Random(32)
	return token, Hash(token)
}

// NewCSRF returns a fresh CSRF token, stored with the session and handed to
// the page.
func NewCSRF() string { return Random(24) }

// Hash is the SHA-256 of a token, hex encoded (64 characters). A session token
// already carries 256 random bits, so a slow hash adds nothing.
func Hash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Cookie describes the session cookie. It is always HttpOnly, SameSite=Lax,
// Path=/ and without Domain, so it also qualifies for the __Host- prefix:
// naming it "__Host-session" makes the browser refuse a cookie of that name
// set by a subdomain or over plain http.
type Cookie struct {
	// Name is required: an empty one would make http.SetCookie drop the
	// cookie without a word, so Set and Clear panic instead.
	Name string
	// TTL is the cookie's lifetime; it should match the stored expiry. Zero
	// makes a browser-session cookie, gone when the browser closes.
	TTL time.Duration
	// Insecure drops the Secure flag. Only for http://localhost.
	Insecure bool
}

// Set writes the cookie carrying the token.
func (c Cookie) Set(w http.ResponseWriter, token string) {
	c.write(w, token, int(c.TTL/time.Second))
}

// Clear removes the cookie from the browser.
func (c Cookie) Clear(w http.ResponseWriter) { c.write(w, "", -1) }

// Read returns the token in the request's cookie, or "" if there is none.
func (c Cookie) Read(r *http.Request) string {
	k, err := r.Cookie(c.Name)
	if err != nil {
		return ""
	}
	return k.Value
}

func (c Cookie) write(w http.ResponseWriter, value string, maxAge int) {
	if c.Name == "" {
		panic("session: Cookie.Name is empty; the cookie would be dropped silently")
	}
	// Secure unless the application asked for Insecure, which exists for
	// http://localhost; HttpOnly and SameSite are fixed.
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure is !c.Insecure, on purpose (see Cookie.Insecure)
		Name:     c.Name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   !c.Insecure,
		SameSite: http.SameSiteLaxMode,
	})
}

// CSRFOK reports whether the request carries the session's CSRF token in
// CSRFHeader. Another site can neither read the token nor set the header, so
// a request that has it came from the application's own page. An empty
// expected token never matches.
//
// It reads the header only. That fits pages that send their requests with
// htmx or fetch; a plain HTML form cannot set a header and never passes.
func CSRFOK(r *http.Request, expected string) bool {
	got := r.Header.Get(CSRFHeader)
	if got == "" || expected == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(expected)) == 1
}

// SameOrigin is the check for the login form, which has no session yet and so
// no CSRF token: it is enough that the request does not come from another
// site. It trusts Sec-Fetch-Site when the browser sends it, and otherwise
// compares Origin's host with the Host the request arrived at, ignoring case
// and the default port.
//
// It does not compare the scheme: behind a proxy that terminates TLS the
// application cannot tell from the request whether the page was https.
// Sec-Fetch-Site, which every current browser sends, already covers that.
// Go 1.25's http.CrossOriginProtection implements the same idea as
// middleware.
func SameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	if origin == "null" {
		return false
	}
	scheme, host, ok := strings.Cut(origin, "://")
	if !ok {
		return false
	}
	return strings.EqualFold(canonicalHost(host, scheme), canonicalHost(r.Host, scheme))
}

// canonicalHost drops the port that is the default for scheme.
func canonicalHost(host, scheme string) string {
	switch {
	case scheme == "https" && strings.HasSuffix(host, ":443"):
		return strings.TrimSuffix(host, ":443")
	case scheme == "http" && strings.HasSuffix(host, ":80"):
		return strings.TrimSuffix(host, ":80")
	}
	return host
}
