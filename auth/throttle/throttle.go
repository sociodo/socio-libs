// Package throttle is a login brute-force brake.
//
// Without one, an attacker can try passwords as fast as bcrypt allows — a few
// dozen per second — against a list of addresses that is often public and
// predictable (first.last@company.com). Where passwords are handed out on
// paper on day one, that is not a theoretical risk.
//
// It lives in memory on purpose. A shared store would be more correct across
// several instances, but it adds a dependency and two new failure modes to a
// problem a single process already solves for the most part. When there is
// more than one instance behind a load balancer, replace this; until then, an
// imperfect brake beats no brake.
package throttle

import (
	"crypto/sha256"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

const (
	// MaxAttempts before locking. Five covers someone fighting caps lock
	// without punishing someone who genuinely forgot the password.
	MaxAttempts = 5
	// LockFor is how long the lock lasts.
	LockFor = 15 * time.Minute
	// Window is how long failures are remembered, so that three mistakes in
	// March and two in July do not add up to a lock.
	Window = 15 * time.Minute
	// MaxKeys is how many keys the brake tracks at most. Keys are stored as a
	// fixed-size hash, so this bounds the memory (roughly 100 bytes each) no
	// matter how long the emails an attacker sends are.
	MaxKeys = 1 << 20
)

type attempt struct {
	failures int
	last     time.Time
	until    time.Time // locked until
}

// Config tunes the brake. The zero value of each field uses the default, which
// is the one that has been through production; changing them is a decision,
// not a knob.
type Config struct {
	MaxAttempts int
	LockFor     time.Duration
	Window      time.Duration
	// MaxKeys caps the tracked keys. When the brake is full of live entries,
	// a key it has never seen is refused rather than let through untracked:
	// a flood of distinct keys must not switch the brake off.
	MaxKeys int
}

// Throttle counts failed attempts per key.
type Throttle struct {
	mu        sync.Mutex
	byKey     map[[32]byte]*attempt
	lastPrune time.Time
	cfg       Config
}

// slot is the fixed-size form a key is stored under.
func slot(key string) [32]byte { return sha256.Sum256([]byte(key)) }

// New builds the brake with the defaults.
func New() *Throttle { return NewWith(Config{}) }

// NewWith builds a tuned brake.
func NewWith(cfg Config) *Throttle {
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = MaxAttempts
	}
	if cfg.LockFor <= 0 {
		cfg.LockFor = LockFor
	}
	if cfg.Window <= 0 {
		cfg.Window = Window
	}
	if cfg.MaxKeys <= 0 {
		cfg.MaxKeys = MaxKeys
	}
	return &Throttle{byKey: map[[32]byte]*attempt{}, cfg: cfg}
}

// KeyOf identifies whoever is trying.
//
// It combines email and IP: keyed on email alone, anyone can lock a colleague's
// account on purpose; keyed on IP alone, a whole office behind one NAT locks
// itself out as soon as two people mistype.
//
// Deprecated: it takes the FIRST X-Forwarded-For entry, which the client
// writes itself. An attacker who sends a different value on every attempt
// gets a fresh key every time and the brake never engages. Use
// Key(email, ClientIP(r, n)) with the number of proxies actually in front.
func KeyOf(email string, r *http.Request) string {
	return Key(email, ipOf(r))
}

// Key identifies whoever is trying from an email and an IP the caller trusts.
//
// An IPv6 address counts as its /64: one machine usually holds a whole /64 and
// can pick a new address from it for every attempt.
func Key(email, ip string) string {
	if a, err := netip.ParseAddr(ip); err == nil {
		if a = a.WithZone(""); a.Is6() && !a.Is4In6() {
			p, _ := a.Prefix(64)
			ip = p.String()
		} else {
			ip = a.Unmap().String()
		}
	}
	return strings.ToLower(strings.TrimSpace(email)) + "|" + ip
}

// ClientIP returns the client's IP as seen by the outermost of the
// application's own proxies.
//
// trustedProxies is how many reverse proxies the application controls in
// front of it, each appending the address it saw to X-Forwarded-For (one for
// a Traefik or Caddy in front; two with a CDN before it). The entry that many
// places from the right was written by a proxy the application trusts;
// anything further left came from the client and can be forged.
//
// With 0, when the header has fewer entries than that, or when the entry is
// not an IP address, it returns the address of the TCP connection. What it
// returns is always a valid address (or RemoteAddr as-is if even that is not
// one), never header text.
//
// It is only as good as the network: if the application can also be reached
// WITHOUT going through those proxies, a client can write the header itself.
// Make sure it cannot (a firewall, or a proxy that overwrites the header).
func ClientIP(r *http.Request, trustedProxies int) string {
	if trustedProxies > 0 {
		var entries []string
		for _, h := range r.Header.Values("X-Forwarded-For") {
			for _, e := range strings.Split(h, ",") {
				if e = strings.TrimSpace(e); e != "" {
					entries = append(entries, e)
				}
			}
		}
		if len(entries) >= trustedProxies {
			if a, err := netip.ParseAddr(entries[len(entries)-trustedProxies]); err == nil {
				return a.WithZone("").Unmap().String()
			}
		}
	}
	host := r.RemoteAddr
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		host = h
	}
	if a, err := netip.ParseAddr(host); err == nil {
		return a.WithZone("").Unmap().String()
	}
	return host
}

// ipOf pulls the client IP the way KeyOf always has: the first
// X-Forwarded-For entry. Kept so KeyOf does not change under its callers.
func ipOf(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		// The first entry is the client; the rest are proxies along the way.
		if i := strings.IndexByte(xff, ','); i > 0 {
			return strings.TrimSpace(xff[:i])
		}
		return strings.TrimSpace(xff)
	}
	if ip, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return ip
	}
	return r.RemoteAddr
}

// Attempt reserves one attempt for key, BEFORE the password is checked, and
// reports whether it may go ahead (and, when it may not, for how many more
// minutes the key is locked).
//
//	ok, mins := t.Attempt(key, time.Now())
//	if !ok { /* "Too many attempts. Try again in mins minutes." */ }
//	if auth.CheckPassword(hash, password) {
//	    t.Success(key)
//	}
//
// It counts the attempt as a failure up front and Success clears it, so there
// is no gap between asking and recording: with Blocked, then the password
// check, then Failure, two hundred requests sent at once all pass Blocked
// before the first Failure lands, and get two hundred guesses instead of five.
func (t *Throttle) Attempt(key string, now time.Time) (bool, int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.prune(now)

	k := slot(key)
	e, ok := t.byKey[k]
	if ok && !e.until.Before(now) {
		return false, minutesLeft(e.until, now)
	}
	if !ok {
		if len(t.byKey) >= t.cfg.MaxKeys {
			t.pruneNow(now)
			if len(t.byKey) >= t.cfg.MaxKeys {
				return false, minutesLeft(now.Add(t.cfg.LockFor), now)
			}
		}
		e = &attempt{}
		t.byKey[k] = e
	} else if now.Sub(e.last) > t.cfg.Window {
		*e = attempt{}
	}
	e.failures++
	e.last = now
	if e.failures >= t.cfg.MaxAttempts {
		e.until = now.Add(t.cfg.LockFor)
	}
	return true, 0
}

// Blocked reports whether the key is locked, and for how many more minutes.
//
// Prefer Attempt: Blocked followed by Failure leaves a gap that concurrent
// requests slip through.
func (t *Throttle) Blocked(key string, now time.Time) (bool, int) {
	t.mu.Lock()
	defer t.mu.Unlock()

	e, ok := t.byKey[slot(key)]
	if !ok || e.until.Before(now) {
		return false, 0
	}
	return true, minutesLeft(e.until, now)
}

// Failure records a failed attempt and reports whether it tripped the lock.
// With Attempt it is not needed: Attempt already counted it.
func (t *Throttle) Failure(key string, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.prune(now)

	k := slot(key)
	e, ok := t.byKey[k]
	if !ok {
		if len(t.byKey) >= t.cfg.MaxKeys {
			t.pruneNow(now)
		}
		e = &attempt{}
		t.byKey[k] = e
	} else if now.Sub(e.last) > t.cfg.Window {
		*e = attempt{}
	}
	e.failures++
	e.last = now

	if e.failures >= t.cfg.MaxAttempts {
		e.until = now.Add(t.cfg.LockFor)
		return true
	}
	return false
}

// Success clears the history: whoever got in has already proved who they are.
func (t *Throttle) Success(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.byKey, slot(key))
}

func minutesLeft(until, now time.Time) int { return int(until.Sub(now).Minutes()) + 1 }

// prune drops stale entries. It is called with the lock held, and only every
// so often: walking the map on every attempt would be paying for something
// that is not urgent.
func (t *Throttle) prune(now time.Time) {
	if now.Sub(t.lastPrune) < 5*time.Minute {
		return
	}
	t.pruneNow(now)
}

func (t *Throttle) pruneNow(now time.Time) {
	t.lastPrune = now
	for k, e := range t.byKey {
		if e.until.Before(now) && now.Sub(e.last) > t.cfg.Window {
			delete(t.byKey, k)
		}
	}
}

// Size is how many keys are being tracked. Meant for a health check: a number
// that climbs without stopping gives away an attack in progress.
func (t *Throttle) Size() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.byKey)
}
