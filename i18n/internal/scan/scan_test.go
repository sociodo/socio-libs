package scan

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/sociodo/socio-libs/i18n"
)

const goSource = `package web

import "example.com/app/i18n"

var menu = []string{i18n.Mark("Propiedades"), i18n.Mark("Reservaciones")}

func page(ctx context.Context, n int, label string) {
	_ = i18n.T(ctx, "Guardar")
	_ = i18n.T(ctx, "Hola, {name}", "name", user.Name(ctx, "x"))
	_ = i18n.C(ctx, "agenda", "Cita")
	_ = i18n.N(ctx,
		"{n} paciente",
		"{n} pacientes", n)
	_ = i18n.T(ctx, "Una frase " +
		"larga")
	_ = i18n.T(ctx, ` + "`crudo`" + `)
	_ = i18n.T(ctx, label)          // dynamic
	_ = i18n.T(ctx, "a"+label)      // dynamic
	_ = other.T(ctx, "No es nuestro")
	_ = i18n.Other(ctx, "Tampoco")
	// i18n.T(ctx, "En un comentario")
	_ = "i18n.T(ctx, \"En una cadena\")"
}
`

const templSource = `package web

import "example.com/app/i18n"

templ Page(name string, n int) {
	<h1>{ i18n.T(ctx, "Bienvenido, {name}", "name", name) }</h1>
	<p>Texto sin marcar</p>
	<input type="text" placeholder="Buscar…"/>
	<input type="submit" value="Enviar"/>
	<input type="hidden" value="no-es-texto"/>
	<img src="/logo.png" alt={ i18n.T(ctx, "Logotipo") }/>
	<span title="Ayuda">?</span>
	<span translate="no">Acme.do <b>RD$</b></span>
	<span>&nbsp;·&nbsp;</span>
	<span>{ name }</span>
	if n > 0 {
		<p>{ i18n.N(ctx, "{n} noche", "{n} noches", n) }</p>
	} else {
		<p>Sin noches</p>
	}
	for range n {
		<i>Uno</i>
	}
	switch n {
		case 1:
			<b>Caso</b>
	}
	<button class={ "x", templ.KV("y", n > 0) }>{ i18n.C(ctx, "botón", "Abrir") }</button>
	<script>const s = "no es texto";</script>
	<style>.x { content: "tampoco"; }</style>
	<!-- comentario -->
	{{ label := i18n.Mark("Marcado en Go") }}
	<a href="/" aria-label="Inicio">{ label }</a>
}

func helper(ctx context.Context) string {
	return i18n.T(ctx, "Desde Go en templ")
}
`

func testFS() fstest.MapFS {
	return fstest.MapFS{
		"web/page.go":          {Data: []byte(goSource)},
		"web/page.templ":       {Data: []byte(templSource)},
		"web/page_templ.go":    {Data: []byte(`package web; func x() { i18n.T(ctx, "Generado") }`)},
		"web/page_test.go":     {Data: []byte(`package web; func x() { i18n.T(ctx, "Prueba") }`)},
		"vendor/x/x.go":        {Data: []byte(`package x; func x() { i18n.T(ctx, "Vendor") }`)},
		"node_modules/x.templ": {Data: []byte(`not templ at all {`)},
		".git/x.go":            {Data: []byte(`package x; func x() { i18n.T(ctx, "Git") }`)},
		"testdata/x.go":        {Data: []byte(`package x; func x() { i18n.T(ctx, "Datos") }`)},
	}
}

func TestExtract(t *testing.T) {
	found, dynamic, err := Extract(testFS(), "i18n")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range found {
		s := f.Pos + " " + f.Source
		if f.Context != "" {
			s += " [" + f.Context + "]"
		}
		if f.Plural != "" {
			s += " / " + f.Plural
		}
		got = append(got, s)
	}
	want := []string{
		"web/page.go:5 Propiedades",
		"web/page.go:5 Reservaciones",
		"web/page.go:8 Guardar",
		"web/page.go:9 Hola, {name}",
		"web/page.go:10 Cita [agenda]",
		"web/page.go:11 {n} paciente / {n} pacientes",
		"web/page.go:14 Una frase larga",
		"web/page.go:16 crudo",
		"web/page.templ:6 Bienvenido, {name}",
		"web/page.templ:11 Logotipo",
		"web/page.templ:17 {n} noche / {n} noches",
		"web/page.templ:28 Abrir [botón]",
		"web/page.templ:32 Marcado en Go",
		"web/page.templ:37 Desde Go en templ",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("found:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(dynamic) != 2 || dynamic[0].Pos != "web/page.go:17" || dynamic[1].Pos != "web/page.go:18" {
		t.Errorf("dynamic: %+v", dynamic)
	}
}

func TestExtractBrokenTempl(t *testing.T) {
	fsys := fstest.MapFS{"a.templ": {Data: []byte("package a\n\ntempl X() {\n\t<div>\n")}}
	if _, _, err := Extract(fsys, "i18n"); err == nil || !strings.Contains(err.Error(), "a.templ") {
		t.Errorf("err = %v", err)
	}
}

func TestLint(t *testing.T) {
	got, err := Lint(testFS())
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, u := range got["web/page.templ"] {
		lines = append(lines, u.Text)
	}
	want := []string{"Texto sin marcar", "Buscar…", "Enviar", "Ayuda", "Sin noches", "Uno", "Caso", "Inicio"}
	if strings.Join(lines, "|") != strings.Join(want, "|") {
		t.Errorf("unmarked: %q\nwant:      %q", lines, want)
	}
	if u := got["web/page.templ"][0]; u.Line != 7 {
		t.Errorf("first unmarked at line %d, want 7", u.Line)
	}
	if len(got) != 1 {
		t.Errorf("files: %v", got)
	}
}

func TestMessagesAndUpdate(t *testing.T) {
	found := []Found{
		{Source: "Guardar", Pos: "a:1"},
		{Source: "Guardar", Pos: "b:2"},
		{Context: "agenda", Source: "Cita", Pos: "a:3"},
		{Source: "{n} día", Plural: "{n} días", Pos: "a:4"},
		{Source: "Nuevo", Pos: "a:5"},
		{Source: "{n} noche", Plural: "{n} noches", Pos: "a:6"},
	}
	messages, err := Messages(found)
	if err != nil {
		t.Fatal(err)
	}
	old := i18n.Catalog{Language: "en", Messages: []i18n.Message{
		{Source: "Guardar", Text: "Save"},
		{Context: "agenda", Source: "Cita", Text: "Appointment"},
		{Source: "{n} día", SourcePlural: "{n} dias", Forms: map[string]string{"one": "{n} day", "other": "{n} days"}},
		{Source: "Ya no se usa", Text: "Not used"},
	}}
	updated, ch, err := Update(old, messages)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(ch.Added, ",") != "Nuevo,{n} noche" || strings.Join(ch.Removed, ",") != "Ya no se usa" ||
		strings.Join(ch.Changed, ",") != "{n} día" || ch.Untranslated != 2 || ch.Count() != 4 {
		t.Errorf("changes: %+v", ch)
	}
	data, err := Format(updated)
	if err != nil {
		t.Fatal(err)
	}
	want := `{
  "language": "en",
  "messages": [
    {
      "context": "agenda",
      "source": "Cita",
      "text": "Appointment"
    },
    {
      "source": "Guardar",
      "text": "Save"
    },
    {
      "source": "Nuevo",
      "text": ""
    },
    {
      "source": "{n} día",
      "source_plural": "{n} días",
      "forms": {
        "one": "{n} day",
        "other": "{n} days"
      }
    },
    {
      "source": "{n} noche",
      "source_plural": "{n} noches",
      "forms": {
        "one": "",
        "other": ""
      }
    }
  ]
}
`
	if string(data) != want {
		t.Errorf("catalog:\n%s", data)
	}
	// What Format writes, ParseCatalog reads, and a second Update changes
	// nothing.
	back, err := i18n.ParseCatalog(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, ch, _ := Update(back, messages); ch.Count() != 0 {
		t.Errorf("second update: %+v", ch)
	}
}

func TestMessagesConflict(t *testing.T) {
	_, err := Messages([]Found{
		{Source: "{n} día", Plural: "{n} días", Pos: "a:1"},
		{Source: "{n} día", Pos: "b:2"},
	})
	if err == nil || !strings.Contains(err.Error(), "b:2") {
		t.Errorf("err = %v", err)
	}
}

func TestUpdatePluralFormsOfTheLanguage(t *testing.T) {
	updated, _, err := Update(i18n.Catalog{Language: "ru"}, []i18n.Message{{Source: "{n} día", SourcePlural: "{n} días"}})
	if err != nil {
		t.Fatal(err)
	}
	if f := updated.Messages[0].Forms; len(f) != 4 {
		t.Errorf("forms for Russian: %v", f)
	}
	if _, _, err := Update(i18n.Catalog{Language: "not a tag"}, nil); err == nil {
		t.Error("accepted a bad language")
	}
}

func TestBaseline(t *testing.T) {
	b, err := ParseBaseline([]byte(`{"a.templ": 3, "b.templ": 1}`))
	if err != nil {
		t.Fatal(err)
	}
	grown, stale := Compare(Baseline{"a.templ": 4, "c.templ": 1}, b)
	if strings.Join(grown, "|") != "a.templ: 4 unmarked texts, the baseline allows 3|c.templ: 1 unmarked texts, the baseline allows 0" {
		t.Errorf("grown: %q", grown)
	}
	if strings.Join(stale, "|") != "b.templ: 0 unmarked texts, the baseline says 1" {
		t.Errorf("stale: %q", stale)
	}
	if g, s := Compare(b, b); g != nil || s != nil {
		t.Errorf("same: %v %v", g, s)
	}
	if string(Baseline{"b": 1, "a": 2}.Format()) != "{\n  \"a\": 2,\n  \"b\": 1\n}\n" {
		t.Errorf("format: %s", Baseline{"b": 1, "a": 2}.Format())
	}
	for _, bad := range []string{`[`, `{"a": -1}`, `{"a": "x"}`} {
		if _, err := ParseBaseline([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
