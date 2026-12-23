package i18n

import (
	"net/http"

	"golang.org/x/text/language"
)

// User is who is asking, as far as the language goes. The zero value is an
// anonymous visitor.
type User struct {
	// SignedIn is true for a signed-in user, with or without a preference.
	SignedIn bool
	// Language is the user's saved preference, as stored: "en", "en-US" or
	// empty for none.
	Language string
}

// Resolve chooses the language of a request, in this order:
//
//  1. the query parameter (Config.Param, "lang"): a link that says the
//     language wins, for everyone;
//  2. the signed-in user's saved preference: someone can have the phone in
//     English and want the application in Spanish;
//  3. the cookie (Config.Cookie, "lang"), for anonymous visitors only: a
//     signed-in user's preference is in the database, and a cookie left by
//     whoever used the browser before must not override it;
//  4. the browser's Accept-Language, weighed by q;
//  5. the source language.
//
// A value that names no language of the bundle is skipped, never an error:
// a mistyped column or an odd header shows the next choice, not a broken page.
func (b *Bundle) Resolve(r *http.Request, u User) string {
	i, _ := b.resolve(r, u)
	return b.langs[i].name
}

// resolve returns the index of the language and whether it came from the
// query parameter.
func (b *Bundle) resolve(r *http.Request, u User) (int, bool) {
	if v := r.URL.Query().Get(b.param); v != "" {
		if i, ok := b.match(v); ok {
			return i, true
		}
	}
	if u.SignedIn {
		if i, ok := b.match(u.Language); ok {
			return i, false
		}
	} else if c, err := r.Cookie(b.cookie); err == nil {
		if i, ok := b.match(c.Value); ok {
			return i, false
		}
	}
	if i, ok := b.acceptLanguage(r.Header.Get("Accept-Language")); ok {
		return i, false
	}
	return 0, false
}

// maxAcceptLanguage bounds the header that is parsed. Browsers send a few
// dozen bytes; a longer one is ignored rather than parsed.
const maxAcceptLanguage = 512

func (b *Bundle) acceptLanguage(h string) (int, bool) {
	if h == "" || len(h) > maxAcceptLanguage {
		return 0, false
	}
	tags, _, err := language.ParseAcceptLanguage(h)
	if err != nil || len(tags) == 0 {
		return 0, false
	}
	return b.best(tags...)
}

// Middleware puts the language of each request in its context (see Resolve).
// user says who is asking; nil treats every request as anonymous. It goes
// after the middleware that loads the user.
//
// When an anonymous visitor chooses a language with the query parameter, it
// is remembered in the cookie, so the next pages keep it without the
// parameter. A signed-in user's choice is the application's to save.
func (b *Bundle) Middleware(user func(*http.Request) User) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var u User
			if user != nil {
				u = user(r)
			}
			i, fromParam := b.resolve(r, u)
			if fromParam && !u.SignedIn {
				b.remember(w, r, b.langs[i].name)
			}
			next.ServeHTTP(w, r.WithContext(b.context(r.Context(), i)))
		})
	}
}

// remember sets the language cookie, unless it already says lang.
func (b *Bundle) remember(w http.ResponseWriter, r *http.Request, lang string) {
	if c, err := r.Cookie(b.cookie); err == nil && c.Value == lang {
		return
	}
	// HttpOnly and SameSite=Lax always; Secure unless the application asked
	// for InsecureCookie, which exists for http://localhost.
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure is !InsecureCookie, on purpose (see Config.InsecureCookie)
		Name:     b.cookie,
		Value:    lang,
		Path:     "/",
		MaxAge:   365 * 24 * 60 * 60,
		HttpOnly: true,
		Secure:   b.secure,
		SameSite: http.SameSiteLaxMode,
	})
}
