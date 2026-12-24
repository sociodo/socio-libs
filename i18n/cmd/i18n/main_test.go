package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func runIn(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := run(args, &out, &out)
	return code, out.String()
}

func TestExtractCycle(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "app", "page.go"), `package app
func f(ctx context.Context) { _ = i18n.T(ctx, "Guardar") }
`)
	catalog := filepath.Join(dir, "locales", "en.json")
	if err := os.MkdirAll(filepath.Dir(catalog), 0o755); err != nil {
		t.Fatal(err)
	}

	// A new catalog is out of date until extract writes it.
	if code, out := runIn(t, "extract", "-dir", dir, "-check", catalog); code != 1 || !strings.Contains(out, `new: "Guardar"`) {
		t.Fatalf("check before: %d\n%s", code, out)
	}
	if code, out := runIn(t, "extract", "-dir", dir, catalog); code != 0 {
		t.Fatalf("extract: %d\n%s", code, out)
	}
	if code, out := runIn(t, "extract", "-dir", dir, "-check", catalog); code != 0 {
		t.Fatalf("check after: %d\n%s", code, out)
	}
	data, err := os.ReadFile(catalog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"language": "en"`) || !strings.Contains(string(data), `"source": "Guardar"`) {
		t.Errorf("catalog:\n%s", data)
	}

	// A translation survives a new text.
	write(t, catalog, strings.Replace(string(data), `"text": ""`, `"text": "Save"`, 1))
	write(t, filepath.Join(dir, "app", "more.go"), `package app
func g(ctx context.Context) { _ = i18n.T(ctx, "Cancelar") }
`)
	if code, out := runIn(t, "extract", "-dir", dir, "-check", catalog); code != 1 || !strings.Contains(out, `new: "Cancelar"`) {
		t.Fatalf("check with a new text: %d\n%s", code, out)
	}
	if code, out := runIn(t, "extract", "-dir", dir, catalog); code != 0 {
		t.Fatalf("extract: %d\n%s", code, out)
	}
	data, _ = os.ReadFile(catalog)
	if !strings.Contains(string(data), `"text": "Save"`) || !strings.Contains(string(data), `"source": "Cancelar"`) {
		t.Errorf("catalog:\n%s", data)
	}
}

func TestExtractErrors(t *testing.T) {
	dir := t.TempDir()
	if code, out := runIn(t, "extract", "-dir", dir, filepath.Join(dir, "english.json")); code != 2 || !strings.Contains(out, "not a language") {
		t.Errorf("bad name: %d %s", code, out)
	}
	write(t, filepath.Join(dir, "en.json"), `{"language": "en", "messages": [{"source": "a", "text": "{x}"}]}`)
	if code, out := runIn(t, "extract", "-dir", dir, filepath.Join(dir, "en.json")); code != 2 || !strings.Contains(out, "{x}") {
		t.Errorf("bad catalog: %d %s", code, out)
	}
	if code, _ := runIn(t); code != 2 {
		t.Errorf("no command: %d", code)
	}
	if code, _ := runIn(t, "translate"); code != 2 {
		t.Errorf("unknown command: %d", code)
	}
	if code, _ := runIn(t, "lint", "-dir", dir, "extra"); code != 2 {
		t.Errorf("lint with an argument: %d", code)
	}
}

func TestLintRatchet(t *testing.T) {
	dir := t.TempDir()
	page := filepath.Join(dir, "page.templ")
	baseline := filepath.Join(dir, "i18n-lint.json")
	write(t, page, "package app\n\ntempl Page() {\n\t<p>Hola</p>\n\t<p>Adiós</p>\n}\n")

	if code, out := runIn(t, "lint", "-dir", dir, "-baseline", baseline); code != 1 || !strings.Contains(out, "more: page.templ: 2") {
		t.Fatalf("no baseline: %d\n%s", code, out)
	}
	if code, out := runIn(t, "lint", "-dir", dir, "-baseline", baseline, "-update"); code != 0 {
		t.Fatalf("update: %d\n%s", code, out)
	}
	if code, out := runIn(t, "lint", "-dir", dir, "-baseline", baseline, "-v"); code != 0 || !strings.Contains(out, "page.templ:4: Hola") {
		t.Fatalf("at the baseline: %d\n%s", code, out)
	}

	// One more: fails.
	write(t, page, "package app\n\ntempl Page() {\n\t<p>Hola</p>\n\t<p>Adiós</p>\n\t<p>Nuevo</p>\n}\n")
	if code, out := runIn(t, "lint", "-dir", dir, "-baseline", baseline); code != 1 || !strings.Contains(out, "more:") {
		t.Fatalf("grown: %d\n%s", code, out)
	}

	// One fewer: fails too, until the baseline comes down with it.
	write(t, page, "package app\n\ntempl Page() {\n\t<p>{ i18n.T(ctx, \"Hola\") }</p>\n}\n")
	if code, out := runIn(t, "lint", "-dir", dir, "-baseline", baseline); code != 1 || !strings.Contains(out, "fewer:") {
		t.Fatalf("stale: %d\n%s", code, out)
	}
	runIn(t, "lint", "-dir", dir, "-baseline", baseline, "-update")
	if code, out := runIn(t, "lint", "-dir", dir, "-baseline", baseline); code != 0 {
		t.Fatalf("after update: %d\n%s", code, out)
	}
	data, _ := os.ReadFile(baseline)
	if strings.TrimSpace(string(data)) != "{}" {
		t.Errorf("baseline: %s", data)
	}
}
