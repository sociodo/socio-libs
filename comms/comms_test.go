package comms

import (
	"strings"
	"testing"
)

func TestPhones(t *testing.T) {
	cases := []struct{ in, clean, display, intl string }{
		{"809-555-1234", "8095551234", "(809) 555-1234", "18095551234"},
		{"+1 (829) 555 1234", "8295551234", "(829) 555-1234", "18295551234"},
		{"1 849 555 1234", "8495551234", "(849) 555-1234", "18495551234"},
		// United States with its calling code. Without it, it is not one of
		// this country's area codes: it stays as it comes.
		{"+1 305 555 1234", "13055551234", "13055551234", "13055551234"},
		{"305 555 1234", "3055551234", "(305) 555-1234", "3055551234"},
		// Already with its calling code (Spain): stays as it is.
		{"+34 612 345 678", "34612345678", "34612345678", "34612345678"},
		{"555-1234", "5551234", "5551234", ""},
		{"", "", "", ""},
		// More than 15 digits is no phone number.
		{"1234567890123456", "1234567890123456", "1234567890123456", ""},
	}
	for _, c := range cases {
		if got := DR.Clean(c.in); got != c.clean {
			t.Errorf("Clean(%q) = %q, want %q", c.in, got, c.clean)
		}
		if got := DR.Display(c.in); got != c.display {
			t.Errorf("Display(%q) = %q, want %q", c.in, got, c.display)
		}
		if got := DR.International(c.in); got != c.intl {
			t.Errorf("International(%q) = %q, want %q", c.in, got, c.intl)
		}
	}
}

// The cases of the second application that had solved this on its own.
func TestInternational(t *testing.T) {
	cases := []struct{ in, want string }{
		// Local numbers without the calling code: it goes in front.
		{"8095550101", "18095550101"},
		{"809-555-0101", "18095550101"},
		{"829 555 0102", "18295550102"},
		{"(829) 555-0102", "18295550102"},
		{"849.555.0103", "18495550103"},
		{" 849 - 555 - 0103 ", "18495550103"},
		{"+809 555 0101", "18095550101"}, // 809 is no calling code
		// They already have it: not twice.
		{"+1 809 555 0101", "18095550101"},
		{"+1 (809) 555-0101", "18095550101"},
		{"1-809-555-0101", "18095550101"},
		{"18295550102", "18295550102"},
		{"001 849 555 0103", "18495550103"},
		// Foreign, marked: as they come.
		{"+34 612 345 678", "34612345678"},
		{"+57 300 123 4567", "573001234567"},
		{"+1 305 555 0012", "13055550012"},
		{"0034 612 345 678", "34612345678"},
		{"+84 912 345 678", "84912345678"}, // begins like area code 849
		// Foreign, not marked: as they come.
		{"52-55-555-0015", "52555550015"},
		{"1-305-555-0012", "13055550012"},
		// Not a phone number: no link.
		{"", ""},
		{"   ", ""},
		{"+", ""},
		{"555-0101", ""},
		{"809-555-0101 ext 2", ""},
		{"809-555-0101 x2", ""},
		{"80955501012", ""}, // the same, after only its digits were stored
		{"809-555-0101 / 809-555-0102", ""},
		{"call John", ""},
		{"809+5550101", ""},
		{"+1 809 555 010", ""},
		{"1 809 555 010", ""},
		{"1 809 555 01012", ""},
		{"+12345678901234567", ""},
		{"0809555010", ""},
	}
	for _, c := range cases {
		if got := DR.International(c.in); got != c.want {
			t.Errorf("International(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if got := DR.Clean("001 849 555 0103"); got != "8495550103" {
		t.Errorf("Clean with 00: %q", got)
	}
	// A country without area codes of its own: every local number is its own.
	es := Phones{Country: "34", LocalLen: 9}
	for in, want := range map[string]string{"612 345 678": "34612345678", "+34 612 345 678": "34612345678", "+1 809 555 0101": "18095550101"} {
		if got := es.International(in); got != want {
			t.Errorf("Spain: International(%q) = %q, want %q", in, got, want)
		}
	}
}

// A phone that cannot be written to gives no link in any channel.
func TestNoLinkForABadPhone(t *testing.T) {
	for _, bad := range []string{"809-555-0101 ext 2", "555-0101", "call John"} {
		for _, ch := range []Channel{WhatsApp{Phones: DR}, Call{Phones: DR}, SMS{Phones: DR}} {
			if link, ok := ch.Link(Contact{Phone: bad}, Message{}); ok {
				t.Errorf("%s: %q gave %q", ch.Key(), bad, link)
			}
		}
	}
}

var all = []Channel{WhatsApp{Phones: DR}, Call{Phones: DR}, SMS{Phones: DR}, Email{}, Instagram{}}

func TestChannels(t *testing.T) {
	who := Contact{Name: "María", Phone: "8095551234", Email: "maria@example.com", Handles: map[string]string{"instagram": "@maria.rd"}}
	msg := Message{Text: "Hola María, ¿cómo estás?", Subject: "Tu recibo"}
	want := map[string]string{
		"whatsapp":  "https://wa.me/18095551234?text=Hola%20Mar%C3%ADa%2C%20%C2%BFc%C3%B3mo%20est%C3%A1s%3F",
		"call":      "tel:+18095551234",
		"sms":       "sms:+18095551234?body=Hola%20Mar%C3%ADa%2C%20%C2%BFc%C3%B3mo%20est%C3%A1s%3F",
		"email":     "mailto:maria@example.com?subject=Tu%20recibo&body=Hola%20Mar%C3%ADa%2C%20%C2%BFc%C3%B3mo%20est%C3%A1s%3F",
		"instagram": "https://ig.me/m/maria.rd",
	}
	acts := Actions(who, msg, all...)
	if len(acts) != len(want) {
		t.Fatalf("%d buttons, want %d: %+v", len(acts), len(want), acts)
	}
	for _, a := range acts {
		if a.Link != want[a.Key] {
			t.Errorf("%s: %s\n want %s", a.Key, a.Link, want[a.Key])
		}
	}

	// Nothing known: only WhatsApp, to pick whom to send the text to.
	acts = Actions(Contact{}, msg, all...)
	if len(acts) != 1 || acts[0].Link != "https://wa.me/?text=Hola%20Mar%C3%ADa%2C%20%C2%BFc%C3%B3mo%20est%C3%A1s%3F" {
		t.Errorf("nothing known: %+v", acts)
	}
	// Nothing known and no text: nothing.
	if acts := Actions(Contact{}, Message{}, WhatsApp{Phones: DR}); len(acts) != 0 {
		t.Errorf("nothing at all: %+v", acts)
	}
}

// The labels are English by default and the application's when it gives them.
func TestLabels(t *testing.T) {
	var got []string
	for _, ch := range all {
		got = append(got, ch.Label())
	}
	if strings.Join(got, ",") != "WhatsApp,Call,SMS,Email,Instagram" {
		t.Errorf("default labels: %v", got)
	}
	if (Call{Name: "Llamar"}).Label() != "Llamar" || (Email{Name: "Correo"}).Label() != "Correo" {
		t.Error("the application's label was not used")
	}
}

// The address comes from whoever typed it. It must not be able to add
// recipients, headers or a body to the mailto: link.
func TestEmailRefusesWhatWouldReshapeTheLink(t *testing.T) {
	for _, bad := range []string{
		"maria example.com",      // no @
		"@example.com", "maria@", // nothing on one side
		"maria@example.com?bcc=x@evil.test",   // a header of its own
		"maria@example.com&body=hi",           // a body of its own
		"maria@example.com,x@evil.test",       // a second recipient
		"maria@example.com;x@evil.test",       // also a second recipient
		"maria@example.com%0Abcc:x@evil.test", // encoded newline
		"maria@exa\nmple.com",                 // control character
		"maria@example.com#x",
		"<maria@example.com>",
		strings.Repeat("a", 250) + "@example.com",
	} {
		if link, ok := (Email{}).Link(Contact{Email: bad}, Message{}); ok {
			t.Errorf("%q gave %q", bad, link)
		}
	}
	if _, ok := (Email{}).Link(Contact{Email: "o'brien@example.com"}, Message{}); !ok {
		t.Error("an apostrophe is a valid address")
	}
}

func TestInstagramRefusesAPathOrQuery(t *testing.T) {
	for _, bad := range []string{"", "@", "a/b", "a?x=1", "a#b", "a b"} {
		if link, ok := (Instagram{}).Link(Contact{Handles: map[string]string{"instagram": bad}}, Message{}); ok {
			t.Errorf("%q gave %q", bad, link)
		}
	}
}
