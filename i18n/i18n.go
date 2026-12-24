// Package i18n translates the text a user sees, with the text in the source
// language as the key.
//
// The application writes its words once, in its own language, right where
// they are shown:
//
//	i18n.T(ctx, "Guardar")
//	i18n.T(ctx, "Hola, {name}", "name", user.Name)
//	i18n.N(ctx, "{n} paciente", "{n} pacientes", len(patients))
//	i18n.C(ctx, "agenda", "Cita") // the same word, another meaning elsewhere
//
// The source language needs no catalog: its text is already there. Every
// other language is a JSON catalog (see Catalog) that the application embeds
// and passes in Config. A text without a translation comes out in the source
// language: a sentence the reader may not expect, never a raw key or a blank.
//
// The language travels in the context. Bundle.Middleware (or Bundle.Context,
// for jobs and tests) puts it there, choosing in this order: the ?lang query
// parameter, the signed-in user's saved preference, a cookie (anonymous
// visitors only), the browser's Accept-Language, and finally the source
// language. Without a language in the context the functions still work: T,
// N and C return the source text, and Date and Money use neutral formats.
//
// Variables are named, {name}, because word order changes with the language
// and a translator has to see what goes where. Plurals follow the CLDR rules
// of each language (golang.org/x/text): Russian has four forms and Japanese
// one, and two strings do not cover them. The source language is written with
// two, singular and plural.
//
// cmd/i18n extracts the marked texts into the catalogs and, in CI, keeps the
// number of unmarked texts in .templ files from growing.
package i18n

import (
	"context"
	"errors"
	"fmt"
	"math"

	"golang.org/x/text/feature/plural"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
	"golang.org/x/text/number"
)

// Config describes the languages an application speaks.
type Config struct {
	// Source is the language the texts are written in, as a BCP 47 tag
	// ("es-DO"). It is also the last resort when nothing else picks one.
	// Required.
	Source string
	// Catalogs translate the source texts into the other languages, one per
	// language (see ParseCatalog).
	Catalogs []Catalog
	// Param is the query parameter that chooses the language. Default
	// "lang".
	Param string
	// Cookie is the name of the cookie that remembers an anonymous visitor's
	// choice. Default "lang".
	Cookie string
	// InsecureCookie drops the Secure flag from that cookie. Only for
	// http://localhost.
	InsecureCookie bool
}

// Bundle holds the languages of an application. It is safe for concurrent
// use and is built once, at start-up.
type Bundle struct {
	langs   []*localizer // the source first, then the catalogs in order
	matcher language.Matcher
	param   string
	cookie  string
	secure  bool
}

// localizer is one language, ready to use: what the context carries.
type localizer struct {
	name     string
	tag      language.Tag
	source   language.Tag     // whose plural rules pick the source text
	messages map[key]*Message // nil for the source language
	printer  *message.Printer
}

type key struct{ context, source string }

// New validates the configuration and builds the bundle.
func New(cfg Config) (*Bundle, error) {
	if cfg.Source == "" {
		return nil, errors.New("i18n: Config.Source is required")
	}
	src, err := language.Parse(cfg.Source)
	if err != nil {
		return nil, fmt.Errorf("i18n: Config.Source %q: %w", cfg.Source, err)
	}
	b := &Bundle{param: or(cfg.Param, "lang"), cookie: or(cfg.Cookie, "lang"), secure: !cfg.InsecureCookie}
	b.langs = append(b.langs, newLocalizer(src, src, nil))
	tags := []language.Tag{src}
	for _, c := range cfg.Catalogs {
		tag, err := language.Parse(c.Language)
		if err != nil {
			return nil, fmt.Errorf("i18n: catalog %q: %w", c.Language, err)
		}
		for _, have := range tags {
			if have == tag {
				return nil, fmt.Errorf("i18n: catalog %q: that language is already the source or another catalog", c.Language)
			}
		}
		messages, err := c.index()
		if err != nil {
			return nil, err
		}
		b.langs = append(b.langs, newLocalizer(tag, src, messages))
		tags = append(tags, tag)
	}
	b.matcher = language.NewMatcher(tags)
	return b, nil
}

// MustNew is New for package-level variables and main: it panics on an
// invalid configuration.
func MustNew(cfg Config) *Bundle {
	b, err := New(cfg)
	if err != nil {
		panic(err)
	}
	return b
}

func newLocalizer(tag, source language.Tag, messages map[key]*Message) *localizer {
	return &localizer{name: tag.String(), tag: tag, source: source, messages: messages, printer: message.NewPrinter(tag)}
}

func or(s, fallback string) string {
	if s != "" {
		return s
	}
	return fallback
}

// Languages returns the tags the bundle speaks, the source first.
func (b *Bundle) Languages() []string {
	out := make([]string, len(b.langs))
	for i, l := range b.langs {
		out[i] = l.name
	}
	return out
}

// Source returns the source language's tag.
func (b *Bundle) Source() string { return b.langs[0].name }

// Match returns the language of the bundle that serves s, which may come from
// a form, a saved preference or an old column: "en-US" is served by "en".
// It reports false when s is not a tag or no language of the bundle is close
// enough.
func (b *Bundle) Match(s string) (string, bool) {
	i, ok := b.match(s)
	if !ok {
		return "", false
	}
	return b.langs[i].name, true
}

func (b *Bundle) match(s string) (int, bool) {
	if s == "" || len(s) > maxTag {
		return 0, false
	}
	tag, err := language.Parse(s)
	if err != nil {
		return 0, false
	}
	return b.best(tag)
}

// maxTag bounds what is parsed as a single tag: real ones are a few
// characters long.
const maxTag = 64

func (b *Bundle) best(tags ...language.Tag) (int, bool) {
	_, i, conf := b.matcher.Match(tags...)
	if conf == language.No {
		return 0, false
	}
	return i, true
}

type ctxKey struct{}

// Context returns a copy of ctx in which T, N, C, Date and Money speak lang.
// A language the bundle does not have is matched as in Match, and falls back
// to the source language.
func (b *Bundle) Context(ctx context.Context, lang string) context.Context {
	i, _ := b.match(lang)
	return context.WithValue(ctx, ctxKey{}, b.langs[i])
}

func (b *Bundle) context(ctx context.Context, i int) context.Context {
	return context.WithValue(ctx, ctxKey{}, b.langs[i])
}

func from(ctx context.Context) *localizer {
	l, _ := ctx.Value(ctxKey{}).(*localizer)
	return l
}

// Language returns the tag of the language in ctx, or "" if there is none.
// It is what goes in <html lang="…">.
func Language(ctx context.Context) string {
	if l := from(ctx); l != nil {
		return l.name
	}
	return ""
}

// T translates s. args are name, value pairs for the variables in it:
//
//	i18n.T(ctx, "Hola, {name}", "name", user.Name)
//
// A variable without a value stays as written, braces included, so a mistake
// shows on the screen instead of disappearing. Values are written as they
// are: 2026 stays 2026, not "2,026"; counts go through N, money through
// Money.
func T(ctx context.Context, s string, args ...any) string {
	return C(ctx, "", s, args...)
}

// C is T with a context, for the same text with different meanings: "Cita"
// in the agenda is an appointment, in a document a quotation. Each pair of
// context and text is translated on its own.
func C(ctx context.Context, context, s string, args ...any) string {
	if l := from(ctx); l != nil && l.messages != nil {
		if m := l.messages[key{context, s}]; m != nil && m.Text != "" {
			s = m.Text
		}
	}
	return fill(s, "", args)
}

// N chooses between the singular and the plural by n, following the plural
// rules of the language in ctx, and puts n, formatted for that language, in
// the variable {n}. args are more name, value pairs, as in T.
//
//	i18n.N(ctx, "{n} paciente", "{n} pacientes", len(patients))
//
// The translation is looked up by the singular.
func N(ctx context.Context, one, other string, n int, args ...any) string {
	abs := n
	switch {
	case n == math.MinInt:
		abs = math.MaxInt
	case n < 0:
		abs = -n
	}
	l := from(ctx)
	if l == nil {
		s := other
		if abs == 1 {
			s = one
		}
		return fill(s, itoa(n), args)
	}
	s := other
	if plural.Cardinal.MatchPlural(l.source, abs, 0, 0, 0, 0) == plural.One {
		s = one
	}
	if l.messages != nil {
		if m := l.messages[key{"", one}]; m != nil {
			form := formName(plural.Cardinal.MatchPlural(l.tag, abs, 0, 0, 0, 0))
			if t := m.Forms[form]; t != "" {
				s = t
			} else if t := m.Forms["other"]; t != "" {
				s = t
			}
		}
	}
	return fill(s, l.printer.Sprint(number.Decimal(n)), args)
}

// Mark returns s unchanged. It marks a text that is translated later, with T
// on a variable, so that cmd/i18n finds it:
//
//	var menu = []Item{{Label: i18n.Mark("Propiedades")}, …}
//	… i18n.T(ctx, item.Label) …
func Mark(s string) string { return s }
