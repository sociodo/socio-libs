package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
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

// Delivery is one message for one device.
type Delivery struct {
	Subscription Subscription
	// Payload is the message as the service worker reads it (JSON).
	Payload []byte
	// Urgency is the message's; "" is the Deliver's default.
	Urgency Urgency
	// TTL is how long the push service keeps it for a phone that is off: what
	// is left until the message expires, at least a second. Zero is the
	// Deliver's default.
	TTL time.Duration
}

// Deliver encrypts the payload for one device, signs it and posts it to the
// push service, and returns the HTTP status it answered.
//
// An error that trying again will not fix (the address is not allowed, the
// keys cannot encrypt) is wrapped with [Permanent]; any other error is taken
// as passing (the network, a timeout) and the delivery is tried again.
//
// This package does not reach the network: whoever builds the channel gives it
// the function that does.
type Deliver func(ctx context.Context, d Delivery) (status int, err error)

// ErrPermanent marks a delivery error that trying again will not fix.
var ErrPermanent = errors.New("notify: trying again will not help")

// Permanent marks err as one that trying again will not fix: errors.Is(err,
// ErrPermanent) holds and the text does not change. It returns nil for nil.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return &permanent{err}
}

type permanent struct{ err error }

func (p *permanent) Error() string   { return p.err.Error() }
func (p *permanent) Unwrap() []error { return []error{p.err, ErrPermanent} }

// WebPushConfig is the Web Push channel.
type WebPushConfig struct {
	// Deliver sends to one device. Required.
	Deliver Deliver
	// Icon is the image of messages that have none (a square PNG, 192 px).
	Icon string
	// Parallel is how many deliveries are on their way at once, 16 if zero.
	// A message to hundreds of people does not wait for each phone in turn,
	// nor opens hundreds of connections.
	Parallel int
	// Retry is how a delivery that failed for a reason that may pass is tried
	// again.
	Retry Retry
}

// WebPush is the channel that sends to the devices stored with [Subscribe].
// Devices the push service says are gone (404 or 410: the person took the
// permission away or removed the application) are deleted. A push service
// that is busy or failing (408, 429, 5xx) or a network error gets the delivery
// again, as [Retry] says; any other answer is final.
func WebPush(cfg WebPushConfig) (Channel, error) {
	if cfg.Deliver == nil {
		return nil, errors.New("notify: WebPushConfig.Deliver is required")
	}
	if cfg.Parallel < 0 {
		return nil, errors.New("notify: WebPushConfig.Parallel cannot be negative")
	}
	if cfg.Parallel == 0 {
		cfg.Parallel = 16
	}
	retry, err := cfg.Retry.withDefaults()
	if err != nil {
		return nil, err
	}
	cfg.Retry = retry
	return webPush{cfg: cfg, now: time.Now, sleep: sleep}, nil
}

type webPush struct {
	cfg WebPushConfig
	// now and sleep are the clock; the tests replace them.
	now   func() time.Time
	sleep func(context.Context, time.Duration) error
}

func (webPush) Key() string { return "webpush" }

type device struct {
	id, userID string
	sub        Subscription
}

// outcome is how the delivery to one device ended: the push service's last
// answer, or the error that stopped it.
type outcome struct {
	status int
	err    error
}

func (p webPush) Send(ctx context.Context, db DB, userIDs []string, m Message) (Result, error) {
	if err := m.Urgency.check(); err != nil {
		return Result{}, err
	}
	if m.expired(p.now()) {
		return Result{}, ErrExpired
	}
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
	outcomes := p.deliverAll(ctx, devices, payload, m)

	var (
		r        Result
		errs     failures
		gone, ok []string
		reached  = map[string]bool{}
		failed   = map[string]bool{}
	)
	for i, d := range devices {
		o := outcomes[i]
		switch {
		case o.err != nil:
			errs.add(o.err)
			failed[strings.ToLower(d.userID)] = true
		case o.status == 404 || o.status == 410:
			gone = append(gone, d.id)
		case o.status >= 200 && o.status < 300:
			r.Sent++
			reached[strings.ToLower(d.userID)] = true
			ok = append(ok, d.id)
		default:
			errs.add(fmt.Errorf("the push service answered %d", o.status))
			failed[strings.ToLower(d.userID)] = true
		}
	}
	for id := range reached {
		delete(failed, id)
	}
	r.Reached = inOrder(userIDs, reached)
	r.Failed = inOrder(userIDs, failed)
	// Once for all the devices, and after delivering: db can be a
	// transaction, which only one goroutine may use.
	if len(gone) > 0 {
		if _, err := db.Exec(ctx, `DELETE FROM push_subscription WHERE id = ANY($1)`, gone); err != nil {
			errs.add(err)
		}
	}
	if len(ok) > 0 {
		if _, err := db.Exec(ctx, `UPDATE push_subscription SET last_ok_at = now() WHERE id = ANY($1)`, ok); err != nil {
			errs.add(err)
		}
	}
	return r, errs.join()
}

// deliverAll delivers to every device, Parallel at a time, and returns how
// each one ended, in the same order. When ctx ends, the devices not started
// end with its error.
func (p webPush) deliverAll(ctx context.Context, devices []device, payload []byte, m Message) []outcome {
	outcomes := make([]outcome, len(devices))
	work := make(chan int)
	var wg sync.WaitGroup
	for range min(p.cfg.Parallel, len(devices)) {
		wg.Go(func() {
			for i := range work {
				outcomes[i] = p.deliverOne(ctx, devices[i].sub, payload, m)
			}
		})
	}
feed:
	for i := range devices {
		select {
		case work <- i:
		case <-ctx.Done():
			for j := i; j < len(devices); j++ {
				outcomes[j].err = ctx.Err()
			}
			break feed
		}
	}
	close(work)
	wg.Wait()
	return outcomes
}

// deliverOne delivers to one device, and tries again while the failure may
// pass, there are attempts left, ctx has not ended and the message will not
// expire during the wait.
func (p webPush) deliverOne(ctx context.Context, sub Subscription, payload []byte, m Message) outcome {
	wait := p.cfg.Retry.Wait
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return outcome{err: err}
		}
		d := Delivery{Subscription: sub, Payload: payload, Urgency: m.Urgency}
		if !m.Expires.IsZero() {
			left := m.Expires.Sub(p.now())
			if left <= 0 {
				return outcome{err: ErrExpired}
			}
			d.TTL = max(left, time.Second)
		}
		status, err := p.cfg.Deliver(ctx, d)
		if !passing(status, err) || attempt >= p.cfg.Retry.Attempts || ctx.Err() != nil {
			return outcome{status, err}
		}
		pause := jitter(wait)
		if m.expired(p.now().Add(pause)) || p.sleep(ctx, pause) != nil {
			return outcome{status, err}
		}
		wait = min(2*wait, p.cfg.Retry.MaxWait)
	}
}

// passing says whether a delivery failed for a reason that may pass: the
// network (a client's time limit too), or a push service that is busy or
// failing. Whether ctx ended is the caller's to check.
func passing(status int, err error) bool {
	if err != nil {
		return !errors.Is(err, ErrPermanent)
	}
	switch status {
	case 408, 429, 500, 502, 503, 504:
		return true
	}
	return false
}

// failures joins the errors of a send, each different one once: a push
// service that is down fails the same way for hundreds of devices.
type failures struct {
	order []string
	first map[string]error
	count map[string]int
}

func (f *failures) add(err error) {
	if f.first == nil {
		f.first, f.count = map[string]error{}, map[string]int{}
	}
	k := err.Error()
	if f.count[k] == 0 {
		f.order = append(f.order, k)
		f.first[k] = err
	}
	f.count[k]++
}

func (f *failures) join() error {
	var errs []error
	for _, k := range f.order {
		if n := f.count[k]; n > 1 {
			errs = append(errs, fmt.Errorf("%w (%d times)", f.first[k], n))
		} else {
			errs = append(errs, f.first[k])
		}
	}
	return errors.Join(errs...)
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
