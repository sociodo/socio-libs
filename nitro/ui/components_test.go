package ui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	nitro "github.com/sociodo/socio-libs/nitro"
)

func pageOf(total, num int) nitro.PageInfo {
	p := &nitro.Page[int]{
		Total: total, PageNum: num, PerPage: 20,
		TotalPages: (total + 19) / 20,
		BasePath:   "/students",
		Params: nitro.ListParams{
			Q: "ana", Sort: "-name",
			Filters: map[string]string{"section": "3A"},
		},
	}
	return p.Info()
}

// The paginator must carry the search and the filters ON EVERY LINK. It is the
// classic bug: you search "ana", click page 2, and all 336 are back.
func TestThePaginatorKeepsTheState(t *testing.T) {
	var b strings.Builder
	if err := Pagination(pageOf(336, 1), "#list", Text{}).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	out := b.String()

	for _, want := range []string{"q=ana", "sort=-name", "section=3A", "page=2"} {
		if !strings.Contains(out, want) {
			t.Errorf("the paginator lost %q", want)
		}
	}
	if !strings.Contains(out, "Showing 1–20 of 336") {
		t.Errorf("it does not say how many are being shown:\n%s", out)
	}
	// Without htmx there is nothing: the buttons are not links, they fetch and swap.
	if !strings.Contains(out, `hx-target="#list"`) {
		t.Error("the paginator does not point at the htmx target")
	}
}

// With a single page nothing is drawn. A "1 of 1" paginator is noise.
func TestASinglePageDrawsNothing(t *testing.T) {
	var b strings.Builder
	if err := Pagination(pageOf(5, 1), "#list", Text{}).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(b.String()) != "" {
		t.Errorf("it drew a single-page paginator:\n%s", b.String())
	}
}

// Every control carries .nitro-filter-input and hx-include. That is what makes
// the search, the filters and the sort travel TOGETHER: without it, filtering wipes
// the search the user has just typed.
func TestTheControlsTravelTogether(t *testing.T) {
	var b strings.Builder
	if err := SearchBar("/students", "#list", "Search…", "ana").
		Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{"nitro-filter-input", `hx-include=".nitro-filter-input"`} {
		if !strings.Contains(out, want) {
			t.Errorf("the search bar does not carry %q", want)
		}
	}

	b.Reset()
	opts := []nitro.Option{{Value: "3A", Label: "3rd A"}}
	if err := FilterSelect("section", "All", opts, "3A", "/students", "#list").
		Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `hx-include=".nitro-filter-input"`) {
		t.Error("the filter does not include the other controls: filtering would wipe the search")
	}
}

// A field with an error must show it BEFORE anyone reads the message.
func TestAFieldWithAnErrorIsMarked(t *testing.T) {
	var b strings.Builder
	f := nitro.Field{Name: "email", Label: "Email", Type: "email",
		Error: "That email is already registered."}
	if err := FormField(f).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if !strings.Contains(out, "nitro-error-field") {
		t.Error("the field with an error is not marked visually")
	}
	if !strings.Contains(out, "That email is already registered.") {
		t.Error("the message is not printed")
	}
}

// A field's value is escaped. It is a form that gets repainted with whatever
// the user typed: unescaped, that is XSS served by the server.
func TestTheValueIsEscaped(t *testing.T) {
	var b strings.Builder
	f := nitro.Field{Name: "name", Label: "Name", Type: "text",
		Value: `"><script>alert(1)</script>`}
	if err := FormField(f).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "<script>") {
		t.Errorf("the value went in unescaped:\n%s", b.String())
	}
}

// The paginator speaks the application's language: every word comes from Text.
func TestThePaginatorTakesItsWords(t *testing.T) {
	es := Text{Label: "Paginación", Prev: "Anterior", Next: "Siguiente",
		Range: func(start, end, total int) string {
			return fmt.Sprintf("Mostrando %d–%d de %d", start, end, total)
		}}
	var b strings.Builder
	if err := Pagination(pageOf(336, 2), "#list", es).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{"Mostrando 21–40 de 336", "Anterior", "Siguiente", `aria-label="Paginación"`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	for _, english := range []string{"Showing", "Previous", "Next", `"Pagination"`} {
		if strings.Contains(out, english) {
			t.Errorf("an English default leaked through: %q", english)
		}
	}
}
