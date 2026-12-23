package webpush

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/sociodo/socio-libs/notify"
)

// DefaultHosts are the push services of the browsers in use: Chrome and those
// built on it (FCM), Firefox, Safari and Edge. A name that starts with a dot
// allows every host under it. The slice is new on every call.
func DefaultHosts() []string {
	return []string{
		"fcm.googleapis.com",
		".push.services.mozilla.com",
		".push.apple.com",
		".notify.windows.com",
	}
}

// ErrRefused is what a delivery returns when the device's address is not one
// this package connects to: a host outside Config.Hosts, or a name that
// resolves to an address that is not public. Nothing was sent, and trying
// again will not change it ([notify.ErrPermanent]).
var ErrRefused = notify.Permanent(errors.New("webpush: the device's address is not an allowed push service"))

// checkHosts returns the hosts in lower case, or an error for an entry that
// would allow more than it says.
func checkHosts(hosts []string) ([]string, error) {
	out := make([]string, 0, len(hosts))
	for _, h := range hosts {
		h = strings.ToLower(h)
		name := strings.TrimPrefix(h, ".")
		_, err := netip.ParseAddr(name)
		if err == nil || !strings.Contains(name, ".") || strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789-.") != "" ||
			strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") || strings.Contains(name, "..") {
			return nil, errors.New("webpush: Hosts takes full host names, with a leading dot for everything under one")
		}
		out = append(out, h)
	}
	return out, nil
}

// allowed says whether the endpoint is https, on the standard port, at one of
// the hosts.
func allowed(endpoint string, hosts []string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" && u.Port() != "443" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	// An IPv6 address with a zone can end like a name.
	if strings.HasPrefix(host, ".") || strings.Contains(host, ":") {
		return false
	}
	for _, h := range hosts {
		if host == h || strings.HasPrefix(h, ".") && strings.HasSuffix(host, h) {
			return true
		}
	}
	return false
}

// notPublic are the ranges inside the public space that do not lead to a
// public server: this network, the providers' shared range (also Tailscale),
// protocol assignments, documentation, benchmarks and reserved; and, in IPv6,
// the ones that carry an IPv4 address inside.
var notPublic = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
}

// publicIPv6 is all the IPv6 space assigned so far. Loopback, link-local,
// private and NAT64 addresses are outside it.
var publicIPv6 = netip.MustParsePrefix("2000::/3")

func public(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Is6() && !publicIPv6.Contains(ip) {
		return false
	}
	for _, p := range notPublic {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

type (
	resolveFunc func(ctx context.Context, network, host string) ([]netip.Addr, error)
	dialFunc    func(ctx context.Context, network, address string) (net.Conn, error)
)

// guardedDial resolves the name itself and connects to the address it checked,
// never to the name: a second answer from the DNS cannot change where the
// connection goes. One address that is not public refuses them all, because
// no push service has one.
func guardedDial(resolve resolveFunc, dial dialFunc) dialFunc {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, err := resolve(ctx, "ip", host)
		if err != nil {
			// The resolver's error carries the name; this one does not.
			return nil, errors.New("webpush: the push service's name did not resolve")
		}
		if len(ips) == 0 {
			return nil, ErrRefused
		}
		for _, ip := range ips {
			if !public(ip) {
				return nil, ErrRefused
			}
		}
		var last error
		for _, ip := range ips {
			conn, err := dial(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
			if err == nil {
				return conn, nil
			}
			last = err
		}
		return nil, last
	}
}

// newClient is the only client this package uses: it reads no proxy from the
// environment, does not follow redirects and connects through guardedDial.
func newClient(dial dialFunc) *http.Client {
	return &http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			DialContext: dial, ForceAttemptHTTP2: true, MaxIdleConnsPerHost: 4,
			IdleConnTimeout: 90 * time.Second, TLSHandshakeTimeout: 10 * time.Second,
		},
	}
}
