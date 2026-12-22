package comms

import (
	"net/url"
	"strings"
)

// Contact is who is being written to: whatever is known about the person.
// Each channel uses its own part (the phone, the email or a handle).
type Contact struct {
	Name  string
	Phone string
	Email string
	// Handles are the person's usernames elsewhere, by channel:
	// {"instagram": "shop_rd"}.
	Handles map[string]string
}

// Message is what is being said.
type Message struct {
	Text string
	// Subject is for the channels that have one (email).
	Subject string
}

// Channel is one way of reaching someone. Link builds the link; ok is false
// when what is known about the person is not enough to write to them there.
//
// A new channel (Telegram, whatever comes) is another implementation: the
// screens do not change, because they ask for the links by channel.
type Channel interface {
	// Key is the short name: "whatsapp", "call", "sms", "email", "instagram".
	Key() string
	// Label is the name on the button.
	Label() string
	Link(c Contact, m Message) (link string, ok bool)
}

// query encodes a text for a link. Spaces go as %20: some apps show a "+"
// literally.
func query(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }

func or(s, fallback string) string {
	if s != "" {
		return s
	}
	return fallback
}

// WhatsApp is wa.me: it opens the chat with the number and the text already
// written. Without a usable phone but with a text, it opens WhatsApp to pick
// whom to send it to (a receipt for a sale without a customer).
type WhatsApp struct {
	Phones Phones
	// Name is the button's label; "WhatsApp" when empty.
	Name string
}

func (WhatsApp) Key() string     { return "whatsapp" }
func (w WhatsApp) Label() string { return or(w.Name, "WhatsApp") }
func (w WhatsApp) Link(c Contact, m Message) (string, bool) {
	to := w.Phones.International(c.Phone)
	if to == "" && m.Text == "" {
		return "", false
	}
	u := "https://wa.me/" + to
	if m.Text != "" {
		u += "?text=" + query(m.Text)
	}
	return u, true
}

// Call is a phone call (tel:).
type Call struct {
	Phones Phones
	// Name is the button's label; "Call" when empty.
	Name string
}

func (Call) Key() string     { return "call" }
func (c Call) Label() string { return or(c.Name, "Call") }
func (c Call) Link(to Contact, _ Message) (string, bool) {
	n := c.Phones.International(to.Phone)
	if n == "" {
		return "", false
	}
	return "tel:+" + n, true
}

// SMS is a text message (sms:), for whoever does not use WhatsApp.
type SMS struct {
	Phones Phones
	// Name is the button's label; "SMS" when empty.
	Name string
}

func (SMS) Key() string     { return "sms" }
func (s SMS) Label() string { return or(s.Name, "SMS") }
func (s SMS) Link(to Contact, m Message) (string, bool) {
	n := s.Phones.International(to.Phone)
	if n == "" {
		return "", false
	}
	u := "sms:+" + n
	if m.Text != "" {
		u += "?body=" + query(m.Text)
	}
	return u, true
}

// Email is an email (mailto:).
type Email struct {
	// Name is the button's label; "Email" when empty.
	Name string
}

func (Email) Key() string     { return "email" }
func (e Email) Label() string { return or(e.Name, "Email") }
func (Email) Link(to Contact, m Message) (string, bool) {
	addr := strings.TrimSpace(to.Email)
	if !plainAddress(addr) {
		return "", false
	}
	var q []string
	if m.Subject != "" {
		q = append(q, "subject="+query(m.Subject))
	}
	if m.Text != "" {
		q = append(q, "body="+query(m.Text))
	}
	u := "mailto:" + addr
	if len(q) > 0 {
		u += "?" + strings.Join(q, "&")
	}
	return u, true
}

// plainAddress accepts an address that can go into a mailto: link as it is.
// Anything that would end the address or start another part of the link
// (spaces and control characters, ?, &, #, %, a comma or semicolon that adds
// a second recipient) refuses it: the address comes from whoever typed it,
// and must not add recipients, headers or a body of its own. An apostrophe
// stays: O'Brien has an email too.
func plainAddress(addr string) bool {
	at := strings.IndexByte(addr, '@')
	if at <= 0 || at == len(addr)-1 || len(addr) > 254 {
		return false
	}
	for _, r := range addr {
		if r <= ' ' || r == 0x7f || strings.ContainsRune("?&#%,;<>\"\\", r) {
			return false
		}
	}
	return true
}

// Instagram opens the direct chat with the user (ig.me). Instagram does not
// accept the text in the link: the person pastes it.
type Instagram struct {
	// Name is the button's label; "Instagram" when empty.
	Name string
}

func (Instagram) Key() string     { return "instagram" }
func (i Instagram) Label() string { return or(i.Name, "Instagram") }
func (Instagram) Link(to Contact, _ Message) (string, bool) {
	h := strings.TrimPrefix(strings.TrimSpace(to.Handles["instagram"]), "@")
	if h == "" || strings.ContainsAny(h, "/?# ") {
		return "", false
	}
	return "https://ig.me/m/" + url.PathEscape(h), true
}

// Action is a button ready to draw: the channel, its label and the link.
type Action struct {
	Key, Label, Link string
}

// Actions are the buttons that can be drawn for that person, in the order of
// the channels; those that do not apply are left out.
func Actions(c Contact, m Message, channels ...Channel) []Action {
	var out []Action
	for _, ch := range channels {
		if link, ok := ch.Link(c, m); ok {
			out = append(out, Action{Key: ch.Key(), Label: ch.Label(), Link: link})
		}
	}
	return out
}
