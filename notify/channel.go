package notify

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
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

	// Urgency is how much it matters that the phone shows it now; "" leaves
	// it to the channel. It does not travel inside the message.
	Urgency Urgency `json:"-"`
	// Expires is when the message stops being worth delivering: "the water
	// comes back at 3" says nothing at 4. After it, nothing more is sent, and
	// a push service keeps the message for a phone that is off only until
	// then. Zero is never (the channel decides how long a push service keeps
	// it).
	Expires time.Time `json:"-"`
}

// Urgency says to a push service whether to wake a phone that is saving
// battery (RFC 8030, section 5.3).
type Urgency string

// The urgencies, from the one that waits most to the one that wakes the phone.
const (
	UrgencyVeryLow Urgency = "very-low" // only on power and Wi-Fi
	UrgencyLow     Urgency = "low"      // on power or Wi-Fi
	UrgencyNormal  Urgency = "normal"   // not with low battery
	UrgencyHigh    Urgency = "high"     // even with low battery
)

func (u Urgency) check() error {
	switch u {
	case "", UrgencyVeryLow, UrgencyLow, UrgencyNormal, UrgencyHigh:
		return nil
	}
	return fmt.Errorf("notify: urgency %q is not very-low, low, normal or high", string(u))
}

// ErrExpired means the message reached its Expires before it was sent.
var ErrExpired = errors.New("notify: the message expired before it was sent")

// expired says whether m can no longer be sent at now.
func (m Message) expired(now time.Time) bool {
	return !m.Expires.IsZero() && !now.Before(m.Expires)
}

// Result is what came of sending.
type Result struct {
	// Sent is how many deliveries were accepted: a person with two devices
	// counts twice.
	Sent int
	// Reached are the users at least one delivery was accepted for, in the
	// order they were given.
	Reached []string
	// Failed are the users who have an address and were not reached: every
	// delivery to them failed, the message expired on the way, or ctx ended
	// first. Sending to them again later may reach them. A user in neither
	// list has no address in any channel, or only ones that are gone.
	Failed []string
}

// Channel is one way of reaching people: Web Push today; email or WhatsApp are
// other implementations.
//
// It is given users, not addresses, because each channel knows a different one
// (a device, an email, a phone number) and looks it up itself. A user it
// cannot reach is not an error: they are just not in Result.Reached. One
// failure does not stop the rest: Send returns what it did and the failures
// joined, and puts whoever it could not reach because of them in
// Result.Failed. It does not send a message past its Expires.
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
// person who got the message by any of them was reached. Failed are those
// some channel failed to reach and no other did.
//
// A message past its Expires is not sent ([ErrExpired]), and neither is it
// through the channels that come after it expires.
func (n *Notifier) Send(ctx context.Context, db DB, userIDs []string, m Message) (Result, error) {
	if !n.Enabled() || len(userIDs) == 0 {
		return Result{}, nil
	}
	if err := m.Urgency.check(); err != nil {
		return Result{}, err
	}
	var (
		total   Result
		errs    []error
		reached = map[string]bool{}
		failed  = map[string]bool{}
	)
	for _, ch := range n.channels {
		if m.expired(time.Now()) {
			errs = append(errs, ErrExpired)
			break
		}
		r, err := ch.Send(ctx, db, userIDs, m)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", ch.Key(), err))
		}
		total.Sent += r.Sent
		for _, id := range r.Reached {
			reached[strings.ToLower(id)] = true
		}
		for _, id := range r.Failed {
			failed[strings.ToLower(id)] = true
		}
	}
	for id := range reached {
		delete(failed, id)
	}
	total.Reached = inOrder(userIDs, reached)
	total.Failed = inOrder(userIDs, failed)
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
