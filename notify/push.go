package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Web Push: the browser subscribes with the application's public key and gets
// an address at the push service (Google's, Apple's or Mozilla's); the
// application sends the encrypted message there, signed with its private key
// (VAPID). No cost and nobody's account. On an iPhone it only works if the
// application was added to the home screen (iOS 16.4 or later).

// Subscription is what the browser gives when it subscribes
// (PushSubscription.toJSON()).
type Subscription struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

// ErrSubscription means the browser sent something that is not a subscription.
var ErrSubscription = errors.New("notify: the subscription is not valid")

func (s Subscription) check() error {
	if len(s.Endpoint) > 2000 || s.Keys.P256dh == "" || s.Keys.Auth == "" ||
		len(s.Keys.P256dh) > 200 || len(s.Keys.Auth) > 100 {
		return ErrSubscription
	}
	// The application will later make a request to this address.
	u, err := url.Parse(s.Endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return ErrSubscription
	}
	return nil
}

// Subscribe stores userID's device. If the device was already there (someone
// else's, who signed out before this person signed in), now it is userID's.
func Subscribe(ctx context.Context, db DB, userID string, s Subscription, userAgent string) error {
	if err := s.check(); err != nil {
		return err
	}
	if len(userAgent) > 300 {
		userAgent = userAgent[:300]
	}
	_, err := db.Exec(ctx, `INSERT INTO push_subscription (user_id, endpoint, p256dh, auth, user_agent)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (endpoint) DO UPDATE SET user_id = $1, p256dh = $3, auth = $4, user_agent = $5`,
		userID, s.Endpoint, s.Keys.P256dh, s.Keys.Auth, strings.ToValidUTF8(userAgent, ""))
	return err
}

// Unsubscribe removes one of userID's devices.
func Unsubscribe(ctx context.Context, db DB, userID, endpoint string) error {
	_, err := db.Exec(ctx, `DELETE FROM push_subscription WHERE user_id = $1 AND endpoint = $2`, userID, endpoint)
	return err
}

// Devices counts userID's devices that get messages.
func Devices(ctx context.Context, db DB, userID string) (int, error) {
	var n int
	err := db.QueryRow(ctx, `SELECT count(*) FROM push_subscription WHERE user_id::text = $1`, userID).Scan(&n)
	return n, err
}

// Deliver encrypts payload for one device, signs it and posts it to the push
// service, and returns the HTTP status it answered.
//
// This package does not reach the network: whoever builds the channel gives it
// the function that does.
type Deliver func(ctx context.Context, sub Subscription, payload []byte) (status int, err error)

// WebPushConfig is the Web Push channel.
type WebPushConfig struct {
	// Deliver sends to one device. Required.
	Deliver Deliver
	// Icon is the image of messages that have none (a square PNG, 192 px).
	Icon string
}

// WebPush is the channel that sends to the devices stored with [Subscribe].
// Devices the push service says are gone (404 or 410: the person took the
// permission away or removed the application) are deleted.
func WebPush(cfg WebPushConfig) (Channel, error) {
	if cfg.Deliver == nil {
		return nil, errors.New("notify: WebPushConfig.Deliver is required")
	}
	return webPush{cfg}, nil
}

type webPush struct{ cfg WebPushConfig }

func (webPush) Key() string { return "webpush" }

type device struct {
	id, userID string
	sub        Subscription
}

func (p webPush) Send(ctx context.Context, db DB, userIDs []string, m Message) (Result, error) {
	if m.Icon == "" {
		m.Icon = p.cfg.Icon
	}
	payload, err := json.Marshal(m)
	if err != nil {
		return Result{}, err
	}
	devices, err := devicesOf(ctx, db, userIDs)
	if err != nil {
		return Result{}, err
	}
	var (
		r       Result
		errs    []error
		reached = map[string]bool{}
	)
	for _, d := range devices {
		status, err := p.cfg.Deliver(ctx, d.sub, payload)
		switch {
		case err != nil:
			errs = append(errs, err)
		case status == 404 || status == 410:
			if _, err := db.Exec(ctx, `DELETE FROM push_subscription WHERE id = $1`, d.id); err != nil {
				errs = append(errs, err)
			}
		case status >= 200 && status < 300:
			r.Sent++
			reached[strings.ToLower(d.userID)] = true
			if _, err := db.Exec(ctx, `UPDATE push_subscription SET last_ok_at = now() WHERE id = $1`, d.id); err != nil {
				errs = append(errs, err)
			}
		default:
			errs = append(errs, fmt.Errorf("the push service answered %d", status))
		}
	}
	r.Reached = inOrder(userIDs, reached)
	return r, errors.Join(errs...)
}

func devicesOf(ctx context.Context, db DB, userIDs []string) ([]device, error) {
	rows, err := db.Query(ctx, `SELECT id, user_id, endpoint, p256dh, auth FROM push_subscription
		WHERE user_id = ANY($1) ORDER BY created_at, id`, userIDs)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []device
	for rows.Next() {
		var d device
		if err := rows.Scan(&d.id, &d.userID, &d.sub.Endpoint, &d.sub.Keys.P256dh, &d.sub.Keys.Auth); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
