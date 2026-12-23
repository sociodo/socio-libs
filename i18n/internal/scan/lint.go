package scan

import (
	"encoding/json"
	"fmt"
	"html"
	"io/fs"
	"slices"
	"strings"
	"unicode"

	"github.com/a-h/templ/parser/v2"
)

// Unmarked is a text in a templ file that a user sees and nobody marked for
// translation.
type Unmarked struct {
	Line int // counted from 1
	Text string
}

// visible are the attributes whose value a user reads or hears.
var visible = []string{
	"alt", "title", "placeholder", "aria-label", "aria-description",
	"aria-placeholder", "aria-roledescription", "aria-valuetext",
}

// Lint walks fsys and returns, for each .templ file with any, the texts a
// user sees that are written as they are instead of through i18n: text
// between tags and the value of the attributes in visible (and value on
// buttons made with <input>), when it has at least one letter.
//
// Scripts, styles and comments are not text. An element with translate="no"
// — the HTML way of saying "a name, a code, leave it" — is skipped with
// everything inside it.
func Lint(fsys fs.FS) (map[string][]Unmarked, error) {
	out := map[string][]Unmarked{}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDir(d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".templ") {
			return nil
		}
		src, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		u, err := LintFile(string(src))
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		if len(u) > 0 {
			out[p] = u
		}
		return nil
	})
	return out, err
}

// LintFile is Lint for the contents of one templ file.
func LintFile(src string) ([]Unmarked, error) {
	tf, err := parser.ParseString(src)
	if err != nil {
		return nil, err
	}
	var l linter
	for _, n := range tf.Nodes {
		if t, ok := n.(*parser.HTMLTemplate); ok {
			l.nodes(t.Children)
		}
	}
	return l.found, nil
}

type linter struct{ found []Unmarked }

func (l *linter) add(r parser.Range, raw string) {
	text := strings.TrimSpace(html.UnescapeString(raw))
	if !strings.ContainsFunc(text, unicode.IsLetter) {
		return
	}
	l.found = append(l.found, Unmarked{Line: int(r.From.Line) + 1, Text: text})
}

func (l *linter) nodes(ns []parser.Node) {
	for _, n := range ns {
		switch n := n.(type) {
		case *parser.Text:
			l.add(n.Range, n.Value)
		case *parser.Element:
			if noTranslate(n.Attributes) {
				continue
			}
			l.attributes(n.Name, n.Attributes, n.Attributes)
			l.nodes(n.Children)
		case *parser.IfExpression:
			l.nodes(n.Then)
			for _, e := range n.ElseIfs {
				l.nodes(e.Then)
			}
			l.nodes(n.Else)
		case *parser.SwitchExpression:
			for _, c := range n.Cases {
				l.nodes(c.Children)
			}
		case *parser.ForExpression:
			l.nodes(n.Children)
		case *parser.TemplElementExpression:
			l.nodes(n.Children)
		}
	}
}

// attributes checks attrs of an element called name; all is every attribute
// of the element, to look at its type.
func (l *linter) attributes(name string, attrs, all []parser.Attribute) {
	for _, a := range attrs {
		switch a := a.(type) {
		case *parser.ConstantAttribute:
			k := strings.ToLower(a.Key.String())
			if slices.Contains(visible, k) || (k == "value" && name == "input" && isButton(all)) {
				l.add(a.Range, a.Value)
			}
		case *parser.ConditionalAttribute:
			l.attributes(name, a.Then, all)
			l.attributes(name, a.Else, all)
		}
	}
}

func constant(attrs []parser.Attribute, key string) (string, bool) {
	for _, a := range attrs {
		if c, ok := a.(*parser.ConstantAttribute); ok && strings.EqualFold(c.Key.String(), key) {
			return c.Value, true
		}
	}
	return "", false
}

func noTranslate(attrs []parser.Attribute) bool {
	v, ok := constant(attrs, "translate")
	return ok && strings.EqualFold(v, "no")
}

func isButton(attrs []parser.Attribute) bool {
	v, _ := constant(attrs, "type")
	switch strings.ToLower(v) {
	case "submit", "button", "reset":
		return true
	}
	return false
}

// Baseline is the number of unmarked texts each templ file is allowed: what
// it had when the ratchet was last tightened.
type Baseline map[string]int

// ParseBaseline reads a baseline written by Baseline.Format.
func ParseBaseline(data []byte) (Baseline, error) {
	var b Baseline
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("baseline: %w", err)
	}
	for f, n := range b {
		if n < 0 {
			return nil, fmt.Errorf("baseline: %s: negative count %d", f, n)
		}
	}
	return b, nil
}

// Format writes the baseline as JSON, files sorted.
func (b Baseline) Format() []byte {
	if b == nil {
		b = Baseline{}
	}
	data, _ := json.MarshalIndent(b, "", "  ") // a map of ints cannot fail
	return append(data, '\n')
}

// Counts is the baseline that matches what Lint found.
func Counts(found map[string][]Unmarked) Baseline {
	b := Baseline{}
	for f, u := range found {
		b[f] = len(u)
	}
	return b
}

// Compare returns the files with more unmarked texts than the baseline
// allows (grown), and those with fewer (stale): a fixed text has to lower
// the baseline in the same change, or the room it left could be taken again
// without anyone noticing.
func Compare(now, baseline Baseline) (grown, stale []string) {
	for f, n := range now {
		if n > baseline[f] {
			grown = append(grown, fmt.Sprintf("%s: %d unmarked texts, the baseline allows %d", f, n, baseline[f]))
		}
	}
	for f, n := range baseline {
		if now[f] < n {
			stale = append(stale, fmt.Sprintf("%s: %d unmarked texts, the baseline says %d", f, now[f], n))
		}
	}
	slices.Sort(grown)
	slices.Sort(stale)
	return grown, stale
}
