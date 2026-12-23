// Package webpush delivers messages to browsers: it encrypts them (RFC 8291),
// signs the request with the application's VAPID keys (RFC 8292) and posts it
// to the push service. It is the Deliver of notify.WebPush, in a package of
// its own because it is the only part that reaches the network.
package webpush

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	webpushgo "github.com/SherClockHolmes/webpush-go"

	"github.com/sociodo/socio-libs/notify"
)

// Config are the VAPID keys and how messages are posted.
type Config struct {
	// PublicKey and PrivateKey are base64 URL, as GenerateKeys returns them.
	// They do not change once there are subscribed devices: changing them
	// leaves every one of them without messages.
	PublicKey, PrivateKey string
	// Subject is who the push service writes to if something goes wrong: the
	// application's https address, or an email address.
	Subject string
	// TTL is how long the push service keeps a message for a phone that is
	// off, 12 hours if zero. A message with Expires is kept until then
	// instead.
	TTL time.Duration
	// Urgent asks the push service to wake a phone that is saving battery,
	// for the messages that do not say their own Urgency.
	Urgent bool
	// Hosts are the push services it may post to, DefaultHosts if empty. The
	// address comes from a browser, so anyone who can subscribe can write one:
	// any other host is refused with ErrRefused, and so is an allowed one that
	// resolves to an address that is not public.
	Hosts []string
}

// GenerateKeys creates a pair of VAPID keys, once per application. The private
// one is a secret.
func GenerateKeys() (public, private string, err error) {
	private, public, err = webpushgo.GenerateVAPIDKeys()
	return public, private, err
}

// New returns the function that notify.WebPushConfig.Deliver takes. No error
// it returns contains a key. The ones trying again will not fix are
// [notify.Permanent]: a refused address, or keys that cannot encrypt.
func New(cfg Config) (notify.Deliver, error) {
	if err := checkKeys(cfg.PublicKey, cfg.PrivateKey); err != nil {
		return nil, err
	}
	u, err := url.Parse(cfg.Subject)
	if err != nil || (u.Scheme != "https" || u.Host == "") && (u.Scheme != "" || !strings.Contains(cfg.Subject, "@")) {
		return nil, errors.New("webpush: Subject must be an https address or an email address")
	}
	if cfg.TTL < 0 {
		return nil, errors.New("webpush: TTL cannot be negative")
	}
	if cfg.TTL == 0 {
		cfg.TTL = 12 * time.Hour
	}
	if len(cfg.Hosts) == 0 {
		cfg.Hosts = DefaultHosts()
	}
	hosts, err := checkHosts(cfg.Hosts)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	return deliver(cfg, hosts, newClient(guardedDial(net.DefaultResolver.LookupNetIP, dialer.DialContext))), nil
}

func deliver(cfg Config, hosts []string, client *http.Client) notify.Deliver {
	urgency := webpushgo.UrgencyNormal
	if cfg.Urgent {
		urgency = webpushgo.UrgencyHigh
	}
	return func(ctx context.Context, d notify.Delivery) (int, error) {
		if !allowed(d.Subscription.Endpoint, hosts) {
			return 0, ErrRefused
		}
		u := urgency
		if d.Urgency != "" {
			u = webpushgo.Urgency(d.Urgency)
		}
		ttl := cfg.TTL
		if d.TTL > 0 {
			ttl = d.TTL
		}
		resp, err := webpushgo.SendNotificationWithContext(ctx, d.Payload, &webpushgo.Subscription{
			Endpoint: d.Subscription.Endpoint,
			Keys:     webpushgo.Keys{P256dh: d.Subscription.Keys.P256dh, Auth: d.Subscription.Keys.Auth},
		}, &webpushgo.Options{
			HTTPClient: client, Subscriber: cfg.Subject, TTL: seconds(ttl), Urgency: u,
			VAPIDPublicKey: cfg.PublicKey, VAPIDPrivateKey: cfg.PrivateKey,
		})
		if err != nil {
			return 0, classify(err)
		}
		defer func() { _ = resp.Body.Close() }()
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return resp.StatusCode, nil
	}
}

// seconds is d in whole seconds, rounded up: the TTL header has no fractions,
// and 0 would mean "now or never".
func seconds(d time.Duration) int {
	return int((d + time.Second - 1) / time.Second)
}

// classify takes the device's address out of an error (whoever has it can
// tell devices apart, and errors end up in logs) and says whether trying again
// may help. The HTTP client's errors may pass; the rest happened before
// posting (the device's keys, the size) and will happen again.
func classify(err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err
	}
	return notify.Permanent(err)
}

func checkKeys(public, private string) error {
	bad := errors.New("webpush: the VAPID keys are not a valid pair")
	pub, err := decode(public)
	if err != nil {
		return bad
	}
	priv, err := decode(private)
	if err != nil {
		return bad
	}
	k, err := ecdh.P256().NewPrivateKey(priv)
	if err != nil || string(k.PublicKey().Bytes()) != string(pub) {
		return bad
	}
	return nil
}

func decode(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}
