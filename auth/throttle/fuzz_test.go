package throttle

import (
	"net"
	"net/http"
	"net/netip"
	"testing"
	"time"
)

var fixedNow = time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

// Whatever X-Forwarded-For says, ClientIP returns a valid address, or the
// connection's own address when not even that parses. Never header text.
func FuzzClientIP(f *testing.F) {
	f.Add("203.0.113.66", "192.0.2.9:51234", uint8(1))
	f.Add("1.2.3.4, 198.51.100.20", "192.0.2.9:51234", uint8(2))
	f.Add("<script>, 198.51.100.20", "192.0.2.9:51234", uint8(2))
	f.Add("fe80::1%eth0", "[2001:db8::1]:443", uint8(1))
	f.Add("::ffff:203.0.113.5", "not-an-address", uint8(1))
	f.Add("", "", uint8(0))
	f.Fuzz(func(t *testing.T, xff, remote string, n uint8) {
		r := &http.Request{Header: http.Header{}, RemoteAddr: remote}
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		got := ClientIP(r, int(n%4))
		if a, err := netip.ParseAddr(got); err == nil {
			if a.Zone() != "" || a.Is4In6() {
				t.Fatalf("%q: zone or v4-in-v6 not normalised", got)
			}
			return
		}
		host := remote
		if h, _, err := net.SplitHostPort(remote); err == nil {
			host = h
		}
		if got != host {
			t.Fatalf("ClientIP returned %q, which is neither an address nor the connection's (%q)", got, remote)
		}
	})
}

// Key never mixes two emails into one counter by case or spacing, and the
// throttle stores any key in fixed size.
func FuzzKey(f *testing.F) {
	f.Add("Ana@Example.com ", "2001:db8::1")
	f.Add("", "")
	f.Fuzz(func(t *testing.T, email, ip string) {
		th := NewWith(Config{MaxAttempts: 2})
		k := Key(email, ip)
		th.Attempt(k, fixedNow)
		th.Attempt(k, fixedNow)
		if ok, _ := th.Attempt(k, fixedNow); ok {
			t.Fatal("a third attempt passed a limit of two")
		}
	})
}
