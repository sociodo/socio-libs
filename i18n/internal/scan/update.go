package scan

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/sociodo/socio-libs/i18n"
)

type key struct{ context, source string }

// Messages turns what Extract found into one message per text, sorted, and
// fails when the same text is used in ways that cannot share a translation:
// as a plural and as a plain text, or as plurals with different plural
// forms.
func Messages(found []Found) ([]i18n.Message, error) {
	byKey := map[key]Found{}
	var problems []string
	for _, f := range found {
		k := key{f.Context, f.Source}
		prev, ok := byKey[k]
		if !ok {
			byKey[k] = f
			continue
		}
		if prev.Plural != f.Plural {
			problems = append(problems, fmt.Sprintf("%q: plural %q at %s, %q at %s", f.Source, prev.Plural, prev.Pos, f.Plural, f.Pos))
		}
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("the same text with different plurals:\n  %s", strings.Join(problems, "\n  "))
	}
	out := make([]i18n.Message, 0, len(byKey))
	for k, f := range byKey {
		out = append(out, i18n.Message{Context: k.context, Source: k.source, SourcePlural: f.Plural})
	}
	sortMessages(out)
	return out, nil
}

func sortMessages(ms []i18n.Message) {
	slices.SortFunc(ms, func(a, b i18n.Message) int {
		return cmp.Or(cmp.Compare(a.Source, b.Source), cmp.Compare(a.Context, b.Context))
	})
}

// Changes is what Update did to a catalog.
type Changes struct {
	Added, Removed []string // the source texts
	Changed        []string // texts whose plural changed
	Untranslated   int      // messages, new or old, still without a translation
}

// Count is the number of changes that make a catalog out of date.
func (c Changes) Count() int { return len(c.Added) + len(c.Removed) + len(c.Changed) }

// Update brings a catalog in step with the messages in the sources: it keeps
// the translations of the texts still in use, adds the new ones untranslated
// (with every plural form the language uses), and drops the ones no source
// uses any more.
func Update(c i18n.Catalog, messages []i18n.Message) (i18n.Catalog, Changes, error) {
	forms, err := i18n.PluralForms(c.Language)
	if err != nil {
		return i18n.Catalog{}, Changes{}, err
	}
	old := map[key]i18n.Message{}
	for _, m := range c.Messages {
		old[key{m.Context, m.Source}] = m
	}
	var ch Changes
	out := i18n.Catalog{Language: c.Language, Messages: make([]i18n.Message, 0, len(messages))}
	for _, m := range messages {
		k := key{m.Context, m.Source}
		prev, had := old[k]
		delete(old, k)
		switch {
		case !had:
			ch.Added = append(ch.Added, m.Source)
		case prev.SourcePlural != m.SourcePlural:
			ch.Changed = append(ch.Changed, m.Source)
			if (prev.SourcePlural == "") == (m.SourcePlural == "") {
				m.Text, m.Forms = prev.Text, prev.Forms // only the plural's wording changed
			}
		default:
			m.Text, m.Forms = prev.Text, prev.Forms
		}
		if m.SourcePlural != "" {
			m.Text = ""
			all := map[string]string{}
			for f, t := range m.Forms {
				all[f] = t
			}
			for _, f := range forms {
				if _, ok := all[f]; !ok {
					all[f] = ""
				}
			}
			m.Forms = all
			for _, f := range forms {
				if all[f] == "" {
					ch.Untranslated++
					break
				}
			}
		} else {
			m.Forms = nil
			if m.Text == "" {
				ch.Untranslated++
			}
		}
		out.Messages = append(out.Messages, m)
	}
	for _, m := range old {
		ch.Removed = append(ch.Removed, m.Source)
	}
	slices.Sort(ch.Removed)
	sortMessages(out.Messages)
	return out, ch, nil
}

// Format writes a catalog the way cmd/i18n keeps it: indented, one message
// per entry, <, > and & as they are.
func Format(c i18n.Catalog) ([]byte, error) {
	if c.Messages == nil {
		c.Messages = []i18n.Message{}
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(c); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
