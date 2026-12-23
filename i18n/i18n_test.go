package i18n

import (
	"context"
	"strings"
	"testing"
)

// The texts in these tests are Spanish on purpose: the applications that use
// this package write in Spanish and translate into English, and that is the
// configuration under test.

const englishJSON = `{
  "language": "en",
  "messages": [
    {"source": "Guardar", "text": "Save"},
    {"source": "Hola, {name}", "text": "Hello, {name}"},
    {"source": "{who} pagó {amount}", "text": "{amount} paid by {who}"},
    {"source": "Sin traducir", "text": ""},
    {"context": "agenda", "source": "Cita", "text": "Appointment"},
    {"context": "documento", "source": "Cita", "text": "Quotation"},
    {"source": "{n} paciente", "source_plural": "{n} pacientes",
     "forms": {"one": "{n} patient", "other": "{n} patients"}},
    {"source": "{n} día", "source_plural": "{n} días", "forms": {"one": "", "other": ""}}
  ]
}`

func testBundle(t testing.TB) *Bundle {
	t.Helper()
	en, err := ParseCatalog([]byte(englishJSON))
	if err != nil {
		t.Fatal(err)
	}
	return MustNew(Config{Source: "es-DO", Catalogs: []Catalog{en}})
}

func TestTranslates(t *testing.T) {
	b := testBundle(t)
	es := b.Context(context.Background(), "es-DO")
	en := b.Context(context.Background(), "en")

	cases := []struct {
		name   string
		got    func(context.Context) string
		es, en string
	}{
		{"plain", func(ctx context.Context) string { return T(ctx, "Guardar") }, "Guardar", "Save"},
		{"variable", func(ctx context.Context) string { return T(ctx, "Hola, {name}", "name", "Ana") }, "Hola, Ana", "Hello, Ana"},
		{"word order", func(ctx context.Context) string {
			return T(ctx, "{who} pagó {amount}", "who", "Ana", "amount", "RD$ 20")
		}, "Ana pagó RD$ 20", "RD$ 20 paid by Ana"},
		{"context agenda", func(ctx context.Context) string { return C(ctx, "agenda", "Cita") }, "Cita", "Appointment"},
		{"context document", func(ctx context.Context) string { return C(ctx, "documento", "Cita") }, "Cita", "Quotation"},
		{"plural one", func(ctx context.Context) string { return N(ctx, "{n} paciente", "{n} pacientes", 1) }, "1 paciente", "1 patient"},
		{"plural other", func(ctx context.Context) string { return N(ctx, "{n} paciente", "{n} pacientes", 3) }, "3 pacientes", "3 patients"},
		{"plural zero", func(ctx context.Context) string { return N(ctx, "{n} paciente", "{n} pacientes", 0) }, "0 pacientes", "0 patients"},
		{"plural negative", func(ctx context.Context) string { return N(ctx, "{n} paciente", "{n} pacientes", -1) }, "-1 paciente", "-1 patient"},
		{"plural grouped", func(ctx context.Context) string { return N(ctx, "{n} paciente", "{n} pacientes", 1234) }, "1,234 pacientes", "1,234 patients"},
	}
	for _, c := range cases {
		if got := c.got(es); got != c.es {
			t.Errorf("%s, es-DO: got %q, want %q", c.name, got, c.es)
		}
		if got := c.got(en); got != c.en {
			t.Errorf("%s, en: got %q, want %q", c.name, got, c.en)
		}
	}
}

// A text without a translation comes out in the source language, never as a
// blank or a key: understandable, if not what was asked for.
func TestMissingFallsBackToSource(t *testing.T) {
	en := testBundle(t).Context(context.Background(), "en")
	for _, c := range []struct{ got, want string }{
		{T(en, "Nadie lo ha traducido"), "Nadie lo ha traducido"},
		{T(en, "Sin traducir"), "Sin traducir"},
		{C(en, "otro", "Cita"), "Cita"},
		{N(en, "{n} día", "{n} días", 1), "1 día"},
		{N(en, "{n} día", "{n} días", 2), "2 días"},
		{N(en, "{n} semana", "{n} semanas", 2), "2 semanas"},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
}

// Jobs, tests and code that runs before the middleware have no language in
// the context. The text still comes out, in the source language.
func TestWithoutLanguageInContext(t *testing.T) {
	ctx := context.Background()
	if got := T(ctx, "Hola, {name}", "name", "Ana"); got != "Hola, Ana" {
		t.Errorf("T = %q", got)
	}
	if got := N(ctx, "{n} paciente", "{n} pacientes", 1); got != "1 paciente" {
		t.Errorf("N(1) = %q", got)
	}
	if got := N(ctx, "{n} paciente", "{n} pacientes", 1234); got != "1234 pacientes" {
		t.Errorf("N(1234) = %q", got)
	}
	if got := C(ctx, "agenda", "Cita"); got != "Cita" {
		t.Errorf("C = %q", got)
	}
	if got := Language(ctx); got != "" {
		t.Errorf("Language = %q", got)
	}
}

func TestVariables(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		s    string
		args []any
		want string
	}{
		{"{a} y {b}", []any{"a", 1, "b", "dos"}, "1 y dos"},
		{"{a}{a}", []any{"a", "x"}, "xx"},
		{"falta {b}", []any{"a", 1}, "falta {b}"}, // visible, not silent
		{"impar {a}", []any{"a"}, "impar {a}"},
		{"{ a } {1a} {} {", []any{"a", 1}, "{ a } {1a} {} {"},
		{"{{a}}", []any{"a", "x"}, "{x}"},
		{"año {year}", []any{"year", 2026}, "año 2026"}, // a number is written as is: not "2,026"
		{"{x}", []any{"x", 1.5}, "1.5"},
		{"{x}", []any{"x", true}, "true"},
		{"sin variables", []any{"a", 1}, "sin variables"},
	} {
		if got := T(ctx, c.s, c.args...); got != c.want {
			t.Errorf("T(%q, %v) = %q, want %q", c.s, c.args, got, c.want)
		}
	}
	if got := variables("{a} {b_2} {a} {9} {x"); strings.Join(got, ",") != "a,b_2,a" {
		t.Errorf("variables = %v", got)
	}
}

func TestLanguagesAndMatch(t *testing.T) {
	b := testBundle(t)
	if got := strings.Join(b.Languages(), ","); got != "es-DO,en" {
		t.Errorf("Languages = %s", got)
	}
	if b.Source() != "es-DO" {
		t.Errorf("Source = %s", b.Source())
	}
	for in, want := range map[string]string{
		"en": "en", "en-US": "en", "EN": "en", "en-GB": "en",
		"es": "es-DO", "es-MX": "es-DO", "es-DO": "es-DO",
	} {
		if got, ok := b.Match(in); !ok || got != want {
			t.Errorf("Match(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "fr", "zh-Hant", "basura-9000", "*", strings.Repeat("a", 100)} {
		if got, ok := b.Match(in); ok {
			t.Errorf("Match(%q) = %q, want no match", in, got)
		}
	}
	// A language the bundle does not have falls back to the source.
	if got := Language(b.Context(context.Background(), "fr")); got != "es-DO" {
		t.Errorf("Context(fr) speaks %q", got)
	}
}

func TestConfigErrors(t *testing.T) {
	en, err := ParseCatalog([]byte(englishJSON))
	if err != nil {
		t.Fatal(err)
	}
	for name, cfg := range map[string]Config{
		"no source":        {},
		"bad source":       {Source: "not a tag"},
		"catalog = source": {Source: "en", Catalogs: []Catalog{en}},
		"twice":            {Source: "es-DO", Catalogs: []Catalog{en, en}},
		"bad catalog":      {Source: "es-DO", Catalogs: []Catalog{{Language: "en", Messages: []Message{{Source: ""}}}}},
	} {
		if _, err := New(cfg); err == nil {
			t.Errorf("%s: New accepted %+v", name, cfg)
		}
	}
	defer func() {
		if recover() == nil {
			t.Error("MustNew did not panic")
		}
	}()
	MustNew(Config{})
}

// The bundle keeps its own copy: changing the catalog afterwards does not
// change what users see.
func TestBundleCopiesCatalogs(t *testing.T) {
	en, err := ParseCatalog([]byte(englishJSON))
	if err != nil {
		t.Fatal(err)
	}
	b := MustNew(Config{Source: "es-DO", Catalogs: []Catalog{en}})
	en.Messages[0].Text = "changed"
	en.Messages[6].Forms["one"] = "changed"
	ctx := b.Context(context.Background(), "en")
	if got := T(ctx, "Guardar"); got != "Save" {
		t.Errorf("T = %q", got)
	}
	if got := N(ctx, "{n} paciente", "{n} pacientes", 1); got != "1 patient" {
		t.Errorf("N = %q", got)
	}
}

func TestParseCatalogRejects(t *testing.T) {
	for name, data := range map[string]string{
		"not json":        `{`,
		"trailing data":   `{"language":"en","messages":[]} {}`,
		"unknown field":   `{"language":"en","messages":[],"lang":"en"}`,
		"no language":     `{"messages":[]}`,
		"bad language":    `{"language":"english","messages":[]}`,
		"no source":       `{"language":"en","messages":[{"text":"x"}]}`,
		"twice":           `{"language":"en","messages":[{"source":"a","text":"b"},{"source":"a","text":"c"}]}`,
		"new variable":    `{"language":"en","messages":[{"source":"Hola","text":"Hello, {name}"}]}`,
		"forms on T":      `{"language":"en","messages":[{"source":"a","forms":{"other":"b"}}]}`,
		"text on plural":  `{"language":"en","messages":[{"source":"a","source_plural":"as","text":"b"}]}`,
		"bad category":    `{"language":"en","messages":[{"source":"a","source_plural":"as","forms":{"plural":"b"}}]}`,
		"plural variable": `{"language":"en","messages":[{"source":"{n} a","source_plural":"{n} as","forms":{"other":"{count} bs"}}]}`,
		"plural context":  `{"language":"en","messages":[{"context":"x","source":"a","source_plural":"as","forms":{"other":"b"}}]}`,
	} {
		if _, err := ParseCatalog([]byte(data)); err == nil {
			t.Errorf("%s: accepted %s", name, data)
		}
	}
	// Same text in two contexts is two messages; {n} and the plural's own
	// variables are allowed in the forms.
	ok := `{"language":"en","messages":[
	  {"context":"a","source":"Cita","text":"x"},{"context":"b","source":"Cita","text":"y"},
	  {"source":"{n} de {total}","source_plural":"{n} de {total} ({extra})","forms":{"one":"{n} of {total}","other":"{n} of {total} {extra}"}}]}`
	if _, err := ParseCatalog([]byte(ok)); err != nil {
		t.Errorf("rejected a valid catalog: %v", err)
	}
}

func TestMessageJSON(t *testing.T) {
	c := Catalog{Language: "ru", Messages: []Message{
		{Source: "Guardar"},
		{Context: "agenda", Source: "Cita", Text: "Встреча"},
		{Source: "{n} día", SourcePlural: "{n} días", Forms: map[string]string{"other": "", "many": "", "few": "", "one": ""}},
	}}
	var got []string
	for _, m := range c.Messages {
		b, err := m.MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, string(b))
	}
	want := []string{
		`{"source":"Guardar","text":""}`,
		`{"context":"agenda","source":"Cita","text":"Встреча"}`,
		`{"source":"{n} día","source_plural":"{n} días","forms":{"one":"","few":"","many":"","other":""}}`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestPluralForms(t *testing.T) {
	for lang, want := range map[string]string{
		"es": "one,other", "en": "one,other", "ja": "other",
		"ru": "one,few,many,other", "ar": "zero,one,two,few,many,other",
	} {
		got, err := PluralForms(lang)
		if err != nil || strings.Join(got, ",") != want {
			t.Errorf("PluralForms(%s) = %v, %v; want %s", lang, got, err, want)
		}
	}
	if _, err := PluralForms("not a tag"); err == nil {
		t.Error("PluralForms accepted a bad tag")
	}
}

// Russian has four forms; a catalog that gives them gets them all.
func TestPluralRulesOfTheTargetLanguage(t *testing.T) {
	ru := Catalog{Language: "ru", Messages: []Message{{
		Source: "{n} día", SourcePlural: "{n} días",
		Forms: map[string]string{"one": "{n} день", "few": "{n} дня", "many": "{n} дней", "other": "{n} дня"},
	}}}
	ctx := MustNew(Config{Source: "es-DO", Catalogs: []Catalog{ru}}).Context(context.Background(), "ru")
	for n, want := range map[int]string{1: "1 день", 2: "2 дня", 5: "5 дней", 21: "21 день", 22: "22 дня"} {
		if got := N(ctx, "{n} día", "{n} días", n); got != want {
			t.Errorf("N(%d) = %q, want %q", n, got, want)
		}
	}
}
