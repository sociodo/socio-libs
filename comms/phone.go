// Package comms is how an application talks to a person: WhatsApp, a call,
// an SMS, an email, Instagram. It sends nothing. It builds the link (wa.me,
// tel:, sms:, mailto:, ig.me) with the destination and the text, and the
// person presses send on their own phone.
//
// It knows nothing about the application. The texts of each message, and the
// names on the buttons, come from the application.
package comms

import (
	"fmt"
	"slices"
	"strings"
)

// Phones are a country's rules for phone numbers: how they are stored, read
// and dialled from abroad.
type Phones struct {
	// Country is the calling code without "+" ("1" for the Dominican Republic
	// and the United States).
	Country string
	// LocalLen is how many digits a local number has (10 in the Dominican
	// Republic).
	LocalLen int
	// Prefixes are the country's own area codes. They tell that "1809…" is a
	// local number with the calling code in front.
	Prefixes []string
}

// DR are the Dominican Republic's numbers: North American plan, 10 digits,
// area codes 809, 829 and 849.
var DR = Phones{Country: "1", LocalLen: 10, Prefixes: []string{"809", "829", "849"}}

// Digits keeps only the digits of what was typed.
func Digits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Clean is the number to store: the digits and, for a number of this country
// written with its calling code ("1 809…"), without the code. The same number
// is never stored two ways, and searching by phone finds it. "00" in front is
// "+", and goes too.
//
// It keeps only digits, so it also accepts what is not a phone number: check
// International on what was typed to know whether it can be written to.
func (p Phones) Clean(s string) string {
	d := Digits(s)
	if n, _, ok := parsePhone(s); ok {
		d = n
	}
	if local, ok := strings.CutPrefix(d, p.Country); ok && len(local) == p.LocalLen && p.ownArea(local) {
		return local
	}
	return d
}

// Display is the number to read: "(809) 555-1234" for a local number of 10
// digits; otherwise the digits as they are.
func (p Phones) Display(s string) string {
	d := p.Clean(s)
	if len(d) == 10 && p.LocalLen == 10 {
		return fmt.Sprintf("(%s) %s-%s", d[:3], d[3:6], d[6:])
	}
	return d
}

// International is the full number with the calling code and without "+", as
// wa.me and the others want it, or "" when what was typed is not clearly one
// phone number: a link to a made-up number writes to a stranger.
//
//   - A local number with one of the country's own area codes gets the calling
//     code in front. One that already has it does not get it twice.
//   - Any other number stays as it comes: with "+" ("+34 612…"), with "00"
//     instead of "+", or with its calling code and neither.
//   - No link: letters, an extension, a "+" that is not at the start, fewer
//     than 8 digits or more than 15 (the most E.164 allows), a leading zero,
//     this country's calling code with digits missing or left over, and a
//     local number with digits left over (what "809-555-0101 ext 2" looks like
//     once only its digits were stored).
//
// Spaces, hyphens, dots and parentheses are separators.
func (p Phones) International(s string) string {
	d, plus, ok := parsePhone(s)
	if !ok {
		return ""
	}
	switch {
	case len(d) == p.LocalLen && p.ownArea(d):
		d = p.Country + d
	case strings.HasPrefix(d, p.Country) && len(d) != len(p.Country)+p.LocalLen:
		return ""
	case !plus && len(p.Prefixes) > 0 && len(d) > p.LocalLen && p.ownArea(d):
		return ""
	}
	if len(d) < 8 || len(d) > 15 || d[0] == '0' {
		return ""
	}
	return d
}

// parsePhone returns the digits of a phone number and whether it was written
// with its calling code marked ("+" or "00" in front, which is dropped). It
// is not ok when there is anything but digits and separators.
func parsePhone(s string) (digits string, plus, ok bool) {
	s = strings.TrimSpace(s)
	s, plus = strings.CutPrefix(s, "+")
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case strings.ContainsRune(" -.()", r):
		default:
			return "", false, false
		}
	}
	digits = b.String()
	if rest, found := strings.CutPrefix(digits, "00"); found && !plus {
		digits, plus = rest, true
	}
	return digits, plus, true
}

func (p Phones) ownArea(local string) bool {
	if len(p.Prefixes) == 0 {
		return true
	}
	return slices.ContainsFunc(p.Prefixes, func(a string) bool { return strings.HasPrefix(local, a) })
}
