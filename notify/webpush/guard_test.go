package webpush

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/sociodo/socio-libs/notify"
)

// NewTo is New with a DNS that answers ips for every name and a network where
// every address leads to srv. It exists only for the tests: outside them there
// is no way to pass another client.
func NewTo(cfg Config, srv *httptest.Server, ips ...string) (notify.Deliver, *[]string, error) {
	if _, err := New(cfg); err != nil {
		return nil, nil, err
	}
	hosts, _ := checkHosts(cfg.Hosts)
	dialed := &[]string{}
	client := newClient(guardedDial(
		func(context.Context, string, string) ([]netip.Addr, error) {
			var out []netip.Addr
			for _, ip := range ips {
				out = append(out, netip.MustParseAddr(ip))
			}
			return out, nil
		},
		func(ctx context.Context, network, address string) (net.Conn, error) {
			*dialed = append(*dialed, address)
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		}))
	client.Transport.(*http.Transport).TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	cfg.TTL = 12 * time.Hour // as New
	return deliver(cfg, hosts, client), dialed, nil
}

func device(t *testing.T, endpoint string) notify.Subscription {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s := notify.Subscription{Endpoint: endpoint}
	s.Keys.P256dh = base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes())
	s.Keys.Auth = base64.RawURLEncoding.EncodeToString(make([]byte, 16))
	return s
}

// server fails the test if a request gets to it.
func server(t *testing.T) *httptest.Server {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("a refused delivery arrived: %s", r.Host)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// The addresses anyone can write in a subscription, with the package as an
// application gets it: the real DNS and the real network.
func TestRefusedEndpoints(t *testing.T) {
	pub, priv, _ := GenerateKeys()
	send, err := New(Config{PublicKey: pub, PrivateKey: priv, Subject: "https://app.example"})
	if err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{
		"https://10.0.0.5/x", "https://127.0.0.1/x", "https://169.254.169.254/latest/meta-data/", "https://[::1]/x",
		"https://localhost/x", "https://push.example/x", "https://2130706433/x", "https://0x7f.1/x",
		"http://fcm.googleapis.com/x", "https://fcm.googleapis.com:8443/x", "https://user@fcm.googleapis.com/x",
		"https://fcm.googleapis.com.evil.example/x", "https://evilfcm.googleapis.com/x", "https://.push.apple.com/x", "https://[::1%25x.push.apple.com]/x",
		"https://push.apple.com/x", "https://evil.example/fcm.googleapis.com", "https://evil.example#.push.apple.com",
		"https://fcm.googleapis.com@evil.example/x", "", "::",
	} {
		status, err := send(t.Context(), notify.Delivery{Subscription: device(t, endpoint), Payload: []byte("x")})
		if !errors.Is(err, ErrRefused) || !errors.Is(err, notify.ErrPermanent) || status != 0 {
			t.Errorf("%q: %d %v", endpoint, status, err)
		}
	}
}

// An allowed name that resolves inside: the check is on what the DNS answered,
// and nothing is dialed.
func TestRefusedAfterResolving(t *testing.T) {
	pub, priv, _ := GenerateKeys()
	srv := server(t)
	for _, ips := range [][]string{
		{"10.0.0.5"}, {"172.16.0.1"}, {"192.168.1.1"}, {"127.0.0.1"}, {"127.8.8.8"}, {"169.254.169.254"}, {"::1"},
		{"fe80::1"}, {"fd00:ec2::254"}, {"::ffff:10.0.0.5"}, {"::ffff:169.254.169.254"}, {"::127.0.0.1"},
		{"64:ff9b::a00:5"}, {"2002:a00:5::1"}, {"100.100.100.200"}, {"100.64.0.1"}, {"0.0.0.0"}, {"0.1.2.3"}, {"::"},
		{"224.0.0.1"}, {"255.255.255.255"}, {"240.0.0.1"}, {"198.18.0.1"}, {"192.0.0.192"}, {"fec0::1"}, {"ff02::1"},
		{"142.250.0.95", "10.0.0.5"}, // one public and one that is not
		{},
	} {
		send, dialed, err := NewTo(Config{PublicKey: pub, PrivateKey: priv, Subject: "https://app.example",
			Hosts: []string{"push.example.com"}}, srv, ips...)
		if err != nil {
			t.Fatal(err)
		}
		// Refused while dialing, inside the HTTP client's error: still final.
		_, err = send(t.Context(), notify.Delivery{Subscription: device(t, "https://push.example.com/x"), Payload: []byte("x")})
		if !errors.Is(err, ErrRefused) || !errors.Is(err, notify.ErrPermanent) {
			t.Errorf("%v: %v", ips, err)
		}
		if len(*dialed) != 0 {
			t.Errorf("%v: dialed %v", ips, *dialed)
		}
	}
}

// The connection goes to the address that was checked, not to the name.
func TestDialsTheCheckedAddress(t *testing.T) {
	calls := 0
	var got []string
	dial := guardedDial(
		func(context.Context, string, string) ([]netip.Addr, error) {
			calls++
			return []netip.Addr{netip.MustParseAddr("142.250.0.95"), netip.MustParseAddr("2607:f8b0::5f")}, nil
		},
		func(_ context.Context, _, address string) (net.Conn, error) {
			got = append(got, address)
			return nil, errors.New("unreachable")
		})
	if _, err := dial(t.Context(), "tcp", "fcm.googleapis.com:443"); err == nil {
		t.Error("no error")
	}
	if calls != 1 || strings.Join(got, " ") != "142.250.0.95:443 [2607:f8b0::5f]:443" {
		t.Errorf("%d lookups, dialed %v", calls, got)
	}
}

func TestHosts(t *testing.T) {
	hosts, err := checkHosts(DefaultHosts())
	if err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{
		"https://fcm.googleapis.com/fcm/send/abc:def", "https://FCM.googleapis.com/wp/abc", "https://fcm.googleapis.com:443/x",
		"https://updates.push.services.mozilla.com/wpush/v2/abc", "https://web.push.apple.com/abc",
		"https://wns2-bn3p.notify.windows.com/w/?token=abc",
	} {
		if !allowed(endpoint, hosts) {
			t.Errorf("refused %s", endpoint)
		}
	}
	for _, h := range []string{"", ".", "com", ".com", "10.0.0.5", "::1", "localhost", "https://push.example.com", "push.example.com:8443",
		"*.example.com", "..example.com", "example.com.", "a..example.com", "push.example.com/x"} {
		if _, err := checkHosts([]string{h}); err == nil {
			t.Errorf("Hosts took %q", h)
		}
	}
}

func FuzzAllowed(f *testing.F) {
	for _, s := range []string{"https://fcm.googleapis.com/x", "https://a@fcm.googleapis.com", "https://10.0.0.1/", "https://[::1%25x.push.apple.com]/", "https://x.push.apple.com:/"} {
		f.Add(s)
	}
	hosts := DefaultHosts()
	f.Fuzz(func(t *testing.T, endpoint string) {
		if !allowed(endpoint, hosts) {
			return
		}
		// What the client will connect to is what was checked.
		req, err := http.NewRequest(http.MethodPost, endpoint, nil)
		if err != nil {
			return
		}
		host := strings.ToLower(req.URL.Hostname())
		if host != hosts[0] && !strings.HasSuffix(host, hosts[1]) && !strings.HasSuffix(host, hosts[2]) && !strings.HasSuffix(host, hosts[3]) {
			t.Errorf("%q goes to %q", endpoint, host)
		}
		if _, err := netip.ParseAddr(host); err == nil {
			t.Errorf("%q goes to an address", endpoint)
		}
	})
}
