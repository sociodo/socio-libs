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
// is never stored two ways, and searching by phone finds it.
func (p Phones) Clean(s string) string {
	d := Digits(s)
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
// wa.me and the others want it. A local number gets the code in front; one
// that already has it (longer than a local one, up to 15 digits) stays as it
// is. It returns "" when the number cannot be written to.
func (p Phones) International(s string) string {
	d := p.Clean(s)
	switch {
	case len(d) == p.LocalLen:
		return p.Country + d
	case len(d) > p.LocalLen && len(d) <= 15:
		return d
	}
	return ""
}

func (p Phones) ownArea(local string) bool {
	if len(p.Prefixes) == 0 {
		return true
	}
	return slices.ContainsFunc(p.Prefixes, func(a string) bool { return strings.HasPrefix(local, a) })
}
