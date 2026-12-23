package i18n

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func request(query, cookie, accept string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/"+query, nil)
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: "lang", Value: cookie})
	}
	if accept != "" {
		r.Header.Set("Accept-Language", accept)
	}
	return r
}

func TestResolveOrder(t *testing.T) {
	b := testBundle(t)
	anon := User{}
	es := User{SignedIn: true, Language: "es"}
	none := User{SignedIn: true}
	for _, c := range []struct {
		name                  string
		query, cookie, accept string
		user                  User
		want                  string
	}{
		{"nothing: source", "", "", "", anon, "es-DO"},
		{"accept-language", "", "", "en-US,en;q=0.9", anon, "en"},
		{"accept-language weighed by q", "", "", "fr;q=1, es;q=0.5, en;q=0.8", anon, "en"},
		{"accept-language without a match", "", "", "fr-FR, de", anon, "es-DO"},
		{"cookie beats accept-language", "", "en", "es", anon, "en"},
		{"query beats cookie", "?lang=es", "en", "en", anon, "es-DO"},
		{"preference beats accept-language", "", "", "en", es, "es-DO"},
		{"query beats preference", "?lang=en", "", "", es, "en"},
		{"signed in ignores the cookie", "", "en", "", es, "es-DO"},
		{"signed in without preference ignores the cookie", "", "en", "", none, "es-DO"},
		{"signed in without preference: accept-language", "", "en", "en", none, "en"},
		{"bad query is skipped", "?lang=klingon", "en", "", anon, "en"},
		{"bad cookie is skipped", "", "<script>", "en", anon, "en"},
		{"bad preference is skipped", "", "", "en", User{SignedIn: true, Language: "inglés"}, "en"},
		{"huge accept-language is ignored", "", "", "en," + string(make([]byte, 600)), anon, "es-DO"},
	} {
		if got := b.Resolve(request(c.query, c.cookie, c.accept), c.user); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestMiddleware(t *testing.T) {
	b := testBundle(t)
	var lang, text string
	h := b.Middleware(func(r *http.Request) User {
		return User{SignedIn: r.Header.Get("X-User") != "", Language: r.Header.Get("X-User")}
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lang, text = Language(r.Context()), T(r.Context(), "Guardar")
	}))

	// An anonymous visitor who picks a language keeps it in a cookie.
	w := httptest.NewRecorder()
	h.ServeHTTP(w, request("?lang=en-US", "", ""))
	if lang != "en" || text != "Save" {
		t.Fatalf("got %s %q", lang, text)
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies: %v", cookies)
	}
	c := cookies[0]
	if c.Name != "lang" || c.Value != "en" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.MaxAge <= 0 {
		t.Errorf("cookie: %+v", c)
	}

	// The same choice again does not set it again.
	w = httptest.NewRecorder()
	h.ServeHTTP(w, request("?lang=en", "en", ""))
	if n := len(w.Result().Cookies()); n != 0 {
		t.Errorf("set the cookie again (%d)", n)
	}

	// A signed-in user's choice is the application's to save.
	w = httptest.NewRecorder()
	r := request("?lang=en", "", "")
	r.Header.Set("X-User", "es")
	h.ServeHTTP(w, r)
	if lang != "en" || len(w.Result().Cookies()) != 0 {
		t.Errorf("signed in: %s, cookies %v", lang, w.Result().Cookies())
	}

	// Without the parameter, nothing is written.
	w = httptest.NewRecorder()
	h.ServeHTTP(w, request("", "", "en"))
	if lang != "en" || len(w.Result().Cookies()) != 0 {
		t.Errorf("accept-language: %s, cookies %v", lang, w.Result().Cookies())
	}

	// A nil user function: everyone is anonymous.
	w = httptest.NewRecorder()
	b.Middleware(nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lang = Language(r.Context())
	})).ServeHTTP(w, request("", "en", ""))
	if lang != "en" {
		t.Errorf("nil user: %s", lang)
	}
}

func TestCookieConfig(t *testing.T) {
	en, err := ParseCatalog([]byte(englishJSON))
	if err != nil {
		t.Fatal(err)
	}
	b := MustNew(Config{Source: "es-DO", Catalogs: []Catalog{en}, Param: "idioma", Cookie: "__Host-lang", InsecureCookie: true})
	w := httptest.NewRecorder()
	b.Middleware(nil)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).
		ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/?idioma=en", nil))
	c := w.Result().Cookies()
	if len(c) != 1 || c[0].Name != "__Host-lang" || c[0].Secure {
		t.Fatalf("cookies: %+v", c)
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(&http.Cookie{Name: "__Host-lang", Value: "en"})
	if got := b.Resolve(r, User{}); got != "en" {
		t.Errorf("Resolve with the configured cookie = %s", got)
	}
}
