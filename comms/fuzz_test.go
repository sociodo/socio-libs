package comms

import (
	"strings"
	"testing"
	"unicode"
)

// Whatever was typed, what goes into a link is a full number or nothing.
func FuzzInternational(f *testing.F) {
	for _, seed := range []string{
		"809-555-0101", "+1 (829) 555-0102", "001 849 555 0103", "+34 612 345 678", "52-55-555-0015",
		"809-555-0101 ext 2", "809+5550101", "call John", "0809555010", "+", "00", "٨٠٩٥٥٥٠١٠١", "+849 1234 5678",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		clean := DR.Clean(s)
		if DR.Clean(clean) != clean && !strings.HasPrefix(clean, "00") {
			t.Fatalf("Clean(%q) = %q, and again %q", s, clean, DR.Clean(clean))
		}
		n := DR.International(s)
		if n == "" {
			return
		}
		if len(n) < 8 || len(n) > 15 || n[0] == '0' || Digits(n) != n {
			t.Fatalf("International(%q) = %q", s, n)
		}
		if strings.HasPrefix(n, "1") && len(n) != 11 {
			t.Fatalf("International(%q) = %q: +1 always has 10 digits after it", s, n)
		}
		if strings.ContainsFunc(s, unicode.IsLetter) {
			t.Fatalf("International(%q) = %q, and it has letters", s, n)
		}
		if again := DR.International("+" + n); again != n {
			t.Fatalf("International(%q) = %q, and again %q", s, n, again)
		}
		// What is stored reaches the same person, or nobody.
		if stored := DR.International(clean); stored != "" && stored != n {
			t.Fatalf("%q reaches %q, and once stored (%q) %q", s, n, clean, stored)
		}
	})
}
