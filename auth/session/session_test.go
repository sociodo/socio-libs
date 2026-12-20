package session

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTokenAndHash(t *testing.T) {
	token, hash := NewToken()
	if len(hash) != 64 || Hash(token) != hash {
		t.Fatalf("hash %q does not match the token", hash)
	}
	other, _ := NewToken()
	if other == token {
		t.Fatal("two tokens came out equal")
	}
	if len(token) < 40 {
		t.Fatalf("token too short: %d characters", len(token))
	}
}

func TestCookieRoundTrip(t *testing.T) {
	c := Cookie{Name: "app_session", TTL: 12 * time.Hour}
	w := httptest.NewRecorder()
	c.Set(w, "abc")
	got := w.Result().Cookies()[0]
	if got.Value != "abc" || !got.HttpOnly || !got.Secure || got.SameSite != http.SameSiteLaxMode || got.MaxAge != 43200 {
		t.Fatalf("cookie: %+v", got)
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(got)
	if c.Read(r) != "abc" {
		t.Fatal("Read does not return the token")
	}
	if c.Read(httptest.NewRequest("GET", "/", nil)) != "" {
		t.Fatal("Read without a cookie must be empty")
	}

	w = httptest.NewRecorder()
	Cookie{Name: "app_session", Insecure: true}.Clear(w)
	gone := w.Result().Cookies()[0]
	if gone.MaxAge >= 0 || gone.Secure {
		t.Fatalf("Clear: %+v", gone)
	}
}

func TestCSRF(t *testing.T) {
	r := httptest.NewRequest("POST", "/", nil)
	if CSRFOK(r, "tok") {
		t.Fatal("no header must fail")
	}
	r.Header.Set(CSRFHeader, "tok")
	if !CSRFOK(r, "tok") {
		t.Fatal("matching token must pass")
	}
	if CSRFOK(r, "other") {
		t.Fatal("a different token must fail")
	}
	r.Header.Set(CSRFHeader, "")
	if CSRFOK(r, "") {
		t.Fatal("empty against empty must fail")
	}
}

func TestSameOrigin(t *testing.T) {
	cases := []struct {
		name   string
		site   string
		origin string
		want   bool
	}{
		{"no headers (old browser, curl)", "", "", true},
		{"same-origin fetch", "same-origin", "https://app.example", true},
		{"typed URL", "none", "", true},
		{"cross-site", "cross-site", "https://evil.example", false},
		{"same-site but another subdomain", "same-site", "https://other.example", false},
		{"origin of another host", "", "https://evil.example", false},
		{"origin null", "", "null", false},
		{"origin of this host", "", "https://app.example", true},
	}
	for _, c := range cases {
		r := httptest.NewRequest("POST", "https://app.example/login", nil)
		r.Host = "app.example"
		if c.site != "" {
			r.Header.Set("Sec-Fetch-Site", c.site)
		}
		if c.origin != "" {
			r.Header.Set("Origin", c.origin)
		}
		if got := SameOrigin(r); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSameOriginIgnoresCaseAndTheDefaultPort(t *testing.T) {
	for _, c := range []struct {
		origin, host string
		want         bool
	}{
		{"https://app.example.com", "app.example.com:443", true},
		{"https://App.Example.com", "app.example.com", true},
		{"http://localhost:8080", "localhost:8080", true},
		{"https://evil.example", "app.example.com", false},
		{"app.example.com", "app.example.com", false}, // no scheme: not an origin
	} {
		r := httptest.NewRequest("POST", "/login", nil)
		r.Host = c.host
		r.Header.Set("Origin", c.origin)
		if got := SameOrigin(r); got != c.want {
			t.Errorf("Origin %q, Host %q: got %v", c.origin, c.host, got)
		}
	}
}

// An empty cookie name would be dropped by net/http without a word, and
// nobody could log in. It panics, so the first test finds it.
func TestACookieWithoutANamePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("Set with an empty Name did not panic")
		}
	}()
	Cookie{}.Set(httptest.NewRecorder(), "token")
}
