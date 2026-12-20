package ui

import "fmt"

// Text holds the words the paginator writes. Every field is optional: an empty
// one falls back to English, so Text{} is a complete English paginator.
type Text struct {
	// Label is the accessible name of the paginator (aria-label).
	Label string
	Prev  string
	Next  string
	// Range says which rows are on screen: "Showing 21–40 of 336".
	Range func(start, end, total int) string
}

func (t Text) label() string { return or(t.Label, "Pagination") }
func (t Text) prev() string  { return or(t.Prev, "Previous") }
func (t Text) next() string  { return or(t.Next, "Next") }

func (t Text) rangeOf(start, end, total int) string {
	if t.Range != nil {
		return t.Range(start, end, total)
	}
	return fmt.Sprintf("Showing %d–%d of %d", start, end, total)
}

func or(s, fallback string) string {
	if s != "" {
		return s
	}
	return fallback
}
