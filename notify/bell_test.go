package notify

import (
	"bytes"
	"encoding/json"
	"html"
	"strings"
	"testing"

	"github.com/a-h/templ"
)

func render(t *testing.T, c templ.Component) string {
	t.Helper()
	var b bytes.Buffer
	if err := c.Render(t.Context(), &b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func texts(t *testing.T, page string) map[string]string {
	t.Helper()
	_, rest, ok := strings.Cut(page, `data-text="`)
	if !ok {
		t.Fatalf("no data-text in %s", page)
	}
	raw, _, _ := strings.Cut(rest, `"`)
	var m map[string]string
	if err := json.Unmarshal([]byte(html.UnescapeString(raw)), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestBell(t *testing.T) {
	page := render(t, Bell(BellConfig{PanelURL: "/panel", PublicKey: "KEY"}))
	for _, want := range []string{`aria-label="Notices: nothing new"`, `data-panel="/panel"`, `data-key="KEY"`, "Loading…"} {
		if !strings.Contains(page, want) {
			t.Errorf("without %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, "notify-all") {
		t.Error("a link to all of them without AllURL")
	}
	page = render(t, Bell(BellConfig{Count: 120, AllURL: "/avisos",
		Phrases: Phrases{Label: "Avisos", Unseen: "%d sin ver", Enable: `Avísame "aquí"`}}))
	for _, want := range []string{`aria-label="Avisos: 120 sin ver"`, "99+", `href="/avisos"`} {
		if !strings.Contains(page, want) {
			t.Errorf("without %q:\n%s", want, page)
		}
	}
	if m := texts(t, page); m["enable"] != `Avísame "aquí"` || m["unseen"] != "%d sin ver" || m["denied"] == "" {
		t.Errorf("texts for the JS: %v", m)
	}
}

// Every text the JS uses is sent to it.
func TestTheJSHasItsTexts(t *testing.T) {
	m := texts(t, render(t, PushSettings(BellConfig{})))
	for _, chunk := range strings.Split(string(JS), "T.")[1:] {
		end := strings.IndexFunc(chunk, func(r rune) bool { return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') })
		if name := chunk[:end]; m[name] == "" {
			t.Errorf("the JS uses T.%s, which Phrases does not send", name)
		}
	}
	for name, v := range m {
		if v == "" {
			t.Errorf("%s has no default", name)
		}
	}
}

func TestList(t *testing.T) {
	if page := render(t, List(nil, ListConfig{Empty: "All good"})); !strings.Contains(page, "All good") {
		t.Error(page)
	}
	ns := []Notice{{ID: "7", Level: Bad, Title: "<b>Ran out</b>", URL: "/p/1", Unseen: true}, {ID: "8", Level: Info, Title: "x", URL: "javascript:alert(1)"}}
	page := render(t, List(ns, ListConfig{Ago: func(Notice) string { return "5 min ago" }}))
	for _, want := range []string{"lvl-bad unseen", `href="/p/1"`, "&lt;b&gt;Ran out", "5 min ago"} {
		if !strings.Contains(page, want) {
			t.Errorf("without %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, "javascript:") {
		t.Error("a javascript: link")
	}
	if page := render(t, List(ns, ListConfig{OpenURL: "/open/"})); !strings.Contains(page, `href="/open/7"`) {
		t.Error(page)
	}
}
