package notify

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Message is what the person sees on their phone.
type Message struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	// URL is where tapping it goes: a path of the application.
	URL string `json:"url"`
	// Tag: a new message with the same tag replaces the previous one on the
	// phone instead of piling up.
	Tag string `json:"tag,omitempty"`
	// Icon is the message's image; the channel has a default.
	Icon string `json:"icon,omitempty"`
}

// Result is what came of sending.
type Result struct {
	// Sent is how many deliveries were accepted: a person with two devices
	// counts twice.
	Sent int
	// Reached are the users at least one delivery was accepted for, in the
	// order they were given.
	Reached []string
}

// Channel is one way of reaching people: Web Push today; email or WhatsApp are
// other implementations.
//
// It is given users, not addresses, because each channel knows a different one
// (a device, an email, a phone number) and looks it up itself. A user it
// cannot reach is not an error: they are just not in Result.Reached. One
// failure does not stop the rest: Send returns what it did and the failures
// joined.
type Channel interface {
	// Key is the short name: "webpush", "email". It goes in the errors.
	Key() string
	Send(ctx context.Context, db DB, userIDs []string, m Message) (Result, error)
}

// Config is how messages go out.
type Config struct {
	// Channels are all used for every message, in order. With none, the
	// Notifier is valid and sends nothing: the application works the same
	// without keys, and only the bell remains.
	Channels []Channel
}

// Notifier sends messages through the configured channels. A nil Notifier
// sends nothing.
type Notifier struct {
	channels []Channel
}

// New builds a Notifier.
func New(cfg Config) (*Notifier, error) {
	seen := map[string]bool{}
	for i, ch := range cfg.Channels {
		if ch == nil {
			return nil, fmt.Errorf("notify: channel %d is nil", i+1)
		}
		if seen[ch.Key()] {
			return nil, fmt.Errorf("notify: channel %q is there twice", ch.Key())
		}
		seen[ch.Key()] = true
	}
	return &Notifier{channels: append([]Channel(nil), cfg.Channels...)}, nil
}

// Enabled says whether there is any channel. Check it before [ClaimUnpushed]:
// a notice claimed with nowhere to send it is never sent.
func (n *Notifier) Enabled() bool { return n != nil && len(n.channels) > 0 }

// Send sends m to userIDs through every channel. Reached joins them all: a
// person who got the message by any of them was reached.
func (n *Notifier) Send(ctx context.Context, db DB, userIDs []string, m Message) (Result, error) {
	if !n.Enabled() || len(userIDs) == 0 {
		return Result{}, nil
	}
	var (
		total   Result
		errs    []error
		reached = map[string]bool{}
	)
	for _, ch := range n.channels {
		r, err := ch.Send(ctx, db, userIDs, m)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", ch.Key(), err))
		}
		total.Sent += r.Sent
		for _, id := range r.Reached {
			reached[strings.ToLower(id)] = true
		}
	}
	total.Reached = inOrder(userIDs, reached)
	return total, errors.Join(errs...)
}

// inOrder returns the userIDs that are in reached, once each. PostgreSQL gives
// a uuid back in lowercase however it was written.
func inOrder(userIDs []string, reached map[string]bool) []string {
	var out []string
	for _, id := range userIDs {
		if k := strings.ToLower(id); reached[k] {
			out = append(out, id)
			delete(reached, k)
		}
	}
	return out
}
