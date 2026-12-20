package throttle

import (
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The addresses come from the ranges reserved for documentation (RFC 5737),
// plus a private one for the connection itself.
func TestClientIP(t *testing.T) {
	cases := []struct {
		name    string
		xff     []string
		proxies int
		want    string
	}{
		{"no proxy: the connection", []string{"203.0.113.66"}, 0, "192.0.2.9"},
		{"one proxy, honest client", []string{"198.51.100.20"}, 1, "198.51.100.20"},
		{"one proxy, forged entry on the left", []string{"203.0.113.66, 198.51.100.20"}, 1, "198.51.100.20"},
		{"two proxies (CDN + Traefik)", []string{"203.0.113.66, 198.51.100.20, 192.0.2.10"}, 2, "198.51.100.20"},
		{"header split across lines", []string{"203.0.113.66", "198.51.100.20"}, 1, "198.51.100.20"},
		{"fewer entries than proxies: the connection", []string{"198.51.100.20"}, 2, "192.0.2.9"},
		{"no header: the connection", nil, 1, "192.0.2.9"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("POST", "/login", nil)
		r.RemoteAddr = "192.0.2.9:51234"
		for _, v := range c.xff {
			r.Header.Add("X-Forwarded-For", v)
		}
		if got := ClientIP(r, c.proxies); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// A client that forges X-Forwarded-For on every attempt still gets locked
// when the key comes from ClientIP.
func TestForgedHeaderDoesNotDodgeTheBrake(t *testing.T) {
	th := New()
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	for i := range MaxAttempts {
		r := httptest.NewRequest("POST", "/login", nil)
		r.Header.Set("X-Forwarded-For", "203.0.113."+string(rune('0'+i))+", 198.51.100.20")
		th.Failure(Key("Ana@Example.com", ClientIP(r, 1)), now)
	}
	if blocked, _ := th.Blocked(Key("ana@example.com ", "198.51.100.20"), now); !blocked {
		t.Fatal("five failures from the same real IP must lock")
	}
}

func TestKeyOfUnchanged(t *testing.T) {
	r := httptest.NewRequest("POST", "/login", nil)
	r.Header.Set("X-Forwarded-For", "203.0.113.66, 198.51.100.20")
	if got := KeyOf(" Ana@Example.org", r); got != "ana@example.org|203.0.113.66" {
		t.Fatalf("KeyOf changed behaviour: %q", got)
	}
}

// Two hundred requests at once get five guesses, not two hundred: Attempt
// reserves before the password is checked.
func TestAttemptHasNoGapForConcurrentRequests(t *testing.T) {
	th := New()
	now := time.Now()
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for range 200 {
		wg.Go(func() {
			if ok, _ := th.Attempt("ana@example.com|198.51.100.20", now); ok {
				allowed.Add(1)
			}
		})
	}
	wg.Wait()
	if got := allowed.Load(); got != MaxAttempts {
		t.Fatalf("%d attempts went through, want %d", got, MaxAttempts)
	}
}

func TestAttemptLocksAndSuccessClears(t *testing.T) {
	th := New()
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	key := Key("ana@example.com", "198.51.100.20")
	for i := range MaxAttempts {
		if ok, _ := th.Attempt(key, now); !ok {
			t.Fatalf("attempt %d refused", i+1)
		}
	}
	ok, mins := th.Attempt(key, now)
	if ok || mins != int(LockFor/time.Minute)+1 {
		t.Fatalf("after %d attempts: ok=%v mins=%d", MaxAttempts, ok, mins)
	}
	if ok, _ := th.Attempt(key, now.Add(LockFor+time.Second)); !ok {
		t.Fatal("still locked after LockFor")
	}
	th.Success(key)
	if th.Size() != 0 {
		t.Errorf("Success left %d keys", th.Size())
	}
}

// A flood of distinct keys must not switch the brake off: once full, a key it
// has never seen is refused, and a long key costs no more than a short one.
func TestTheBrakeIsBoundedAndFailsClosed(t *testing.T) {
	th := NewWith(Config{MaxKeys: 3})
	now := time.Now()
	long := strings.Repeat("a", 1<<20) + "@example.com"
	for i := range 3 {
		if ok, _ := th.Attempt(long+string(rune('0'+i)), now); !ok {
			t.Fatalf("key %d refused", i)
		}
	}
	if ok, _ := th.Attempt("someone-new@example.com", now); ok {
		t.Fatal("a full brake let an untracked key through")
	}
	if th.Size() != 3 {
		t.Errorf("Size = %d", th.Size())
	}
	// Once the old entries expire, there is room again.
	if ok, _ := th.Attempt("someone-new@example.com", now.Add(LockFor+Window+time.Minute)); !ok {
		t.Error("expired entries were not pruned to make room")
	}
}

func TestClientIPNeverReturnsHeaderText(t *testing.T) {
	r := httptest.NewRequest("POST", "/login", nil)
	r.RemoteAddr = "192.0.2.9:51234"
	r.Header.Set("X-Forwarded-For", "198.51.100.20, garbage-not-an-ip<script>")
	if got := ClientIP(r, 1); got != "192.0.2.9" {
		t.Errorf("got %q, want the connection's address", got)
	}
	r.Header.Set("X-Forwarded-For", "::ffff:198.51.100.20")
	if got := ClientIP(r, 1); got != "198.51.100.20" {
		t.Errorf("an IPv4-mapped address: got %q", got)
	}
}

// One machine holds a whole IPv6 /64 and can use a new address per attempt.
func TestAnIPv6AddressCountsAsItsSlash64(t *testing.T) {
	a := Key("ana@example.com", "2001:db8:1:2:aaaa::1")
	b := Key("ana@example.com", "2001:db8:1:2:bbbb::9")
	c := Key("ana@example.com", "2001:db8:1:3::1")
	if a != b {
		t.Errorf("same /64, different keys: %q %q", a, b)
	}
	if a == c {
		t.Errorf("different /64, same key: %q", a)
	}
	if got := Key("ana@example.com", "198.51.100.20"); got != "ana@example.com|198.51.100.20" {
		t.Errorf("IPv4 changed: %q", got)
	}
}
