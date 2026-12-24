package i18n

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"

	"golang.org/x/text/feature/plural"
	"golang.org/x/text/language"
)

// Catalog is the translation of an application's texts into one language.
// On disk it is JSON, written and kept up to date by cmd/i18n:
//
//	{
//	  "language": "en",
//	  "messages": [
//	    {"source": "Guardar", "text": "Save"},
//	    {"context": "agenda", "source": "Cita", "text": "Appointment"},
//	    {"source": "{n} paciente", "source_plural": "{n} pacientes",
//	     "forms": {"one": "{n} patient", "other": "{n} patients"}}
//	  ]
//	}
//
// An empty text is a message nobody has translated yet: it comes out in the
// source language.
type Catalog struct {
	Language string    `json:"language"`
	Messages []Message `json:"messages"`
}

// Message is one text and its translation.
type Message struct {
	// Context is C's context; empty for T and N.
	Context string `json:"context,omitempty"`
	// Source is the text as the application writes it: T's text, N's
	// singular.
	Source string `json:"source"`
	// SourcePlural is N's plural; empty for T and C. It is there for the
	// translator.
	SourcePlural string `json:"source_plural,omitempty"`
	// Text is the translation of T and C.
	Text string `json:"text,omitempty"`
	// Forms are the translations of N, by CLDR plural category: zero, one,
	// two, few, many, other. PluralForms tells which ones a language uses;
	// a missing one falls back to "other".
	Forms map[string]string `json:"forms,omitempty"`
}

// categories are the CLDR plural categories, in CLDR order.
var categories = []string{"zero", "one", "two", "few", "many", "other"}

func formName(f plural.Form) string {
	switch f {
	case plural.Zero:
		return "zero"
	case plural.One:
		return "one"
	case plural.Two:
		return "two"
	case plural.Few:
		return "few"
	case plural.Many:
		return "many"
	}
	return "other"
}

// ParseCatalog reads a catalog in JSON and validates it: a known language,
// no message twice, plural forms only on plurals and only with CLDR names,
// and no variable in a translation that the source does not have (it would
// be printed with its braces).
func ParseCatalog(data []byte) (Catalog, error) {
	var c Catalog
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return Catalog{}, fmt.Errorf("i18n: catalog: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Catalog{}, errors.New("i18n: catalog: data after the JSON object")
	}
	if _, err := c.index(); err != nil {
		return Catalog{}, err
	}
	return c, nil
}

// index validates the catalog and returns its messages by key.
func (c Catalog) index() (map[key]*Message, error) {
	if c.Language == "" {
		return nil, errors.New("i18n: catalog without a language")
	}
	if _, err := language.Parse(c.Language); err != nil {
		return nil, fmt.Errorf("i18n: catalog %q: %w", c.Language, err)
	}
	// A copy: the bundle must not change if the caller's catalog does.
	own := slices.Clone(c.Messages)
	messages := make(map[key]*Message, len(own))
	for i := range own {
		m := &own[i]
		m.Forms = maps.Clone(m.Forms)
		where := fmt.Sprintf("i18n: catalog %q, message %q", c.Language, m.Source)
		if m.Context != "" {
			where += fmt.Sprintf(" (context %q)", m.Context)
		}
		if m.Source == "" {
			return nil, fmt.Errorf("i18n: catalog %q: message %d has no source", c.Language, i+1)
		}
		k := key{m.Context, m.Source}
		if messages[k] != nil {
			return nil, fmt.Errorf("%s: appears twice", where)
		}
		messages[k] = m
		allowed := variables(m.Source)
		if m.SourcePlural == "" {
			if len(m.Forms) > 0 {
				return nil, fmt.Errorf("%s: forms are for plurals (with source_plural)", where)
			}
			if err := sameVariables(m.Text, allowed); err != nil {
				return nil, fmt.Errorf("%s: %w", where, err)
			}
			continue
		}
		if m.Context != "" {
			return nil, fmt.Errorf("%s: a plural has no context", where)
		}
		if m.Text != "" {
			return nil, fmt.Errorf("%s: a plural is translated in forms, not text", where)
		}
		allowed = append(allowed, variables(m.SourcePlural)...)
		allowed = append(allowed, "n")
		for form, text := range m.Forms {
			if !slices.Contains(categories, form) {
				return nil, fmt.Errorf("%s: %q is not a plural category (%v)", where, form, categories)
			}
			if err := sameVariables(text, allowed); err != nil {
				return nil, fmt.Errorf("%s, form %q: %w", where, form, err)
			}
		}
	}
	return messages, nil
}

func sameVariables(text string, allowed []string) error {
	for _, v := range variables(text) {
		if !slices.Contains(allowed, v) {
			return fmt.Errorf("the translation has {%s}, which the source does not", v)
		}
	}
	return nil
}

// MarshalJSON writes a message with "text" when it is a T or C, empty or not,
// and with "forms" in CLDR order when it is a plural: what a translator
// expects to fill in.
func (m Message) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	field := func(name, value string, first bool) {
		if !first {
			b.WriteByte(',')
		}
		quote(&b, name)
		b.WriteByte(':')
		quote(&b, value)
	}
	first := true
	if m.Context != "" {
		field("context", m.Context, true)
		first = false
	}
	field("source", m.Source, first)
	if m.SourcePlural == "" {
		field("text", m.Text, false)
		b.WriteByte('}')
		return b.Bytes(), nil
	}
	field("source_plural", m.SourcePlural, false)
	b.WriteString(`,"forms":{`)
	first = true
	for _, c := range categories {
		if text, ok := m.Forms[c]; ok {
			field(c, text, first)
			first = false
		}
	}
	b.WriteString("}}")
	return b.Bytes(), nil
}

// quote writes s as a JSON string without escaping <, > and &: a translator
// reads "P&L", not "P\u0026L".
func quote(b *bytes.Buffer, s string) {
	enc := json.NewEncoder(b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)       // a string cannot fail
	b.Truncate(b.Len() - 1) // the newline Encode adds
}

// PluralForms returns the plural categories that whole numbers take in lang,
// in CLDR order: ["one", "other"] for English and Spanish, ["one", "few",
// "many", "other"] for Russian, ["other"] for Japanese. "other" is always
// there: it is the form a missing one falls back to.
func PluralForms(lang string) ([]string, error) {
	tag, err := language.Parse(lang)
	if err != nil {
		return nil, fmt.Errorf("i18n: %q: %w", lang, err)
	}
	seen := map[string]bool{"other": true}
	for n := 0; n <= 1000; n++ {
		seen[formName(plural.Cardinal.MatchPlural(tag, n, 0, 0, 0, 0))] = true
	}
	for _, n := range []int{1_000_000, 10_000_000, math.MaxInt32} {
		seen[formName(plural.Cardinal.MatchPlural(tag, n, 0, 0, 0, 0))] = true
	}
	var out []string
	for _, c := range categories {
		if seen[c] {
			out = append(out, c)
		}
	}
	return out, nil
}
