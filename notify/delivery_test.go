package notify

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// clock is a fake time: sleeping moves it forward at once and records how
// long.
type clock struct {
	mu     sync.Mutex
	t      time.Time
	pauses []time.Duration
}

func newClock() *clock { return &clock{t: time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)} }

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
	c.pauses = append(c.pauses, d)
	return nil
}

// channelWith builds the channel as WebPush does, on the fake clock.
func channelWith(t *testing.T, c *clock, cfg WebPushConfig) webPush {
	t.Helper()
	ch, err := WebPush(cfg)
	if err != nil {
		t.Fatal(err)
	}
	p := ch.(webPush)
	p.now, p.sleep = c.now, c.sleep
	return p
}

// answers is a Deliver that answers each call with the next status, and
// records what it was given.
func answers(statuses ...int) (Deliver, *[]Delivery) {
	var got []Delivery
	return func(_ context.Context, d Delivery) (int, error) {
		got = append(got, d)
		s := statuses[min(len(got), len(statuses))-1]
		return s, nil
	}, &got
}

// The wait doubles up to MaxWait, each one between half and all of it, and the
// delivery ends with the last answer when there are no attempts left.
func TestRetryBacksOff(t *testing.T) {
	for range 20 { // the waits are random: several rounds
		c := newClock()
		deliver, got := answers(503)
		p := channelWith(t, c, WebPushConfig{Deliver: deliver,
			Retry: Retry{Attempts: 5, Wait: time.Second, MaxWait: 3 * time.Second}})
		o := p.deliverOne(t.Context(), Subscription{}, nil, Message{})
		if o.status != 503 || o.err != nil || len(*got) != 5 {
			t.Fatalf("%+v after %d attempts", o, len(*got))
		}
		limits := []time.Duration{time.Second, 2 * time.Second, 3 * time.Second, 3 * time.Second}
		if len(c.pauses) != len(limits) {
			t.Fatalf("pauses %v", c.pauses)
		}
		for i, d := range c.pauses {
			if d < limits[i]/2 || d > limits[i] {
				t.Errorf("pause %d is %v, not between %v and %v", i+1, d, limits[i]/2, limits[i])
			}
		}
	}
}

// What may pass is tried again until it works; what will not is tried once.
func TestRetryOnlyWhatMayPass(t *testing.T) {
	gone := errors.New("no such key")
	for _, tc := range []struct {
		status   int
		err      error
		attempts int
	}{
		{408, nil, 2}, {429, nil, 2}, {500, nil, 2}, {502, nil, 2}, {503, nil, 2}, {504, nil, 2},
		{0, errors.New("connection reset"), 2}, {0, context.DeadlineExceeded, 2},
		{400, nil, 1}, {401, nil, 1}, {403, nil, 1}, {404, nil, 1}, {410, nil, 1}, {413, nil, 1}, {501, nil, 1},
		{302, nil, 1}, {201, nil, 1}, {0, Permanent(gone), 1}, {0, fmt.Errorf("dialing: %w", Permanent(gone)), 1},
	} {
		calls := 0
		p := channelWith(t, newClock(), WebPushConfig{Deliver: func(context.Context, Delivery) (int, error) {
			calls++
			if calls > 1 {
				return 201, nil
			}
			return tc.status, tc.err
		}})
		o := p.deliverOne(t.Context(), Subscription{}, nil, Message{})
		if calls != tc.attempts {
			t.Errorf("%d %v: %d attempts, want %d", tc.status, tc.err, calls, tc.attempts)
		}
		if tc.attempts == 2 && (o.status != 201 || o.err != nil) {
			t.Errorf("%d %v: the second attempt did not count: %+v", tc.status, tc.err, o)
		}
	}
}

// A message is not sent past its Expires: the push service is told how long
// is left, and a retry that would wait past it does not happen.
func TestExpires(t *testing.T) {
	c := newClock()
	deliver, got := answers(503)
	p := channelWith(t, c, WebPushConfig{Deliver: deliver,
		Retry: Retry{Attempts: 10, Wait: 2 * time.Second, MaxWait: 2 * time.Second}})
	m := Message{Urgency: UrgencyHigh, Expires: c.now().Add(5 * time.Second)}
	o := p.deliverOne(t.Context(), Subscription{}, []byte("{}"), m)
	if o.status != 503 || o.err != nil {
		t.Errorf("it does not end with the last failure: %+v", o)
	}
	if !c.now().Before(m.Expires) {
		t.Errorf("it waited past the expiry: %v", c.now())
	}
	if len(*got) < 2 || len(*got) > 5 {
		t.Fatalf("%d attempts in 5 seconds with waits of 1 to 2", len(*got))
	}
	first, last := (*got)[0], (*got)[len(*got)-1]
	if first.TTL != 5*time.Second || last.TTL >= first.TTL || first.Urgency != UrgencyHigh {
		t.Errorf("first %+v, last %+v", first, last)
	}
	// Less than a second left is still a second: 0 would be "now or never".
	c2 := newClock()
	deliver, got = answers(201)
	p = channelWith(t, c2, WebPushConfig{Deliver: deliver})
	p.deliverOne(t.Context(), Subscription{}, nil, Message{Expires: c2.now().Add(time.Millisecond)})
	if (*got)[0].TTL != time.Second {
		t.Errorf("TTL %v", (*got)[0].TTL)
	}
	// Without Expires, the Deliver's default.
	p.deliverOne(t.Context(), Subscription{}, nil, Message{})
	if (*got)[1].TTL != 0 || (*got)[1].Urgency != "" {
		t.Errorf("%+v", (*got)[1])
	}

	// Already expired: nothing is looked up or sent (there is no database).
	r, err := p.Send(t.Context(), nil, []string{"ana"}, Message{Expires: c2.now()})
	if !errors.Is(err, ErrExpired) || r.Sent != 0 || len(*got) != 2 {
		t.Errorf("%+v %v", r, err)
	}
	if _, err := p.Send(t.Context(), nil, []string{"ana"}, Message{Urgency: "asap"}); err == nil ||
		!strings.Contains(err.Error(), "asap") {
		t.Errorf("an unknown urgency: %v", err)
	}
}

// When ctx ends, nothing more is tried: not the next attempt, nor the devices
// not started yet.
func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	calls := 0
	p := channelWith(t, newClock(), WebPushConfig{Deliver: func(context.Context, Delivery) (int, error) {
		calls++
		cancel()
		return 503, nil
	}})
	o := p.deliverOne(ctx, Subscription{}, nil, Message{})
	if calls != 1 || o.status != 503 {
		t.Errorf("%d calls, %+v", calls, o)
	}
	outcomes := p.deliverAll(ctx, make([]device, 50), nil, Message{})
	for i, o := range outcomes {
		if !errors.Is(o.err, context.Canceled) {
			t.Fatalf("device %d: %+v", i, o)
		}
	}
	if calls != 1 {
		t.Errorf("%d calls after ctx ended", calls-1)
	}
}

// Never more than Parallel at once, and they do get to Parallel: each of the
// first ones waits until all of them are in flight.
func TestParallel(t *testing.T) {
	const limit, n = 4, 60
	var (
		inFlight, most atomic.Int32
		full           = make(chan struct{})
		once           sync.Once
		mu             sync.Mutex
		delivered      []string
	)
	p := channelWith(t, newClock(), WebPushConfig{Parallel: limit, Deliver: func(_ context.Context, d Delivery) (int, error) {
		now := inFlight.Add(1)
		defer inFlight.Add(-1)
		for {
			m := most.Load()
			if now <= m || most.CompareAndSwap(m, now) {
				break
			}
		}
		if now == limit {
			once.Do(func() { close(full) })
		}
		select {
		case <-full:
		case <-time.After(10 * time.Second):
			return 0, errors.New("never got to the limit")
		}
		mu.Lock()
		delivered = append(delivered, d.Subscription.Endpoint)
		mu.Unlock()
		if strings.HasSuffix(d.Subscription.Endpoint, "7") {
			return 410, nil
		}
		return 201, nil
	}})
	devices := make([]device, n)
	for i := range devices {
		devices[i].sub.Endpoint = fmt.Sprintf("https://push.example/%d", i)
	}
	outcomes := p.deliverAll(t.Context(), devices, nil, Message{})
	if most.Load() != limit {
		t.Errorf("%d at once, want %d", most.Load(), limit)
	}
	if len(delivered) != n {
		t.Errorf("%d delivered", len(delivered))
	}
	for i, o := range outcomes {
		want := 201
		if strings.HasSuffix(devices[i].sub.Endpoint, "7") {
			want = 410
		}
		if o.status != want || o.err != nil {
			t.Errorf("device %d: %+v", i, o)
		}
	}
}

func TestWebPushConfig(t *testing.T) {
	deliver, _ := answers(201)
	for name, cfg := range map[string]WebPushConfig{
		"negative parallel":      {Deliver: deliver, Parallel: -1},
		"negative attempts":      {Deliver: deliver, Retry: Retry{Attempts: -1}},
		"negative wait":          {Deliver: deliver, Retry: Retry{Wait: -time.Second}},
		"max shorter than first": {Deliver: deliver, Retry: Retry{Wait: time.Minute, MaxWait: time.Second}},
	} {
		if _, err := WebPush(cfg); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	ch, err := WebPush(WebPushConfig{Deliver: deliver})
	if err != nil {
		t.Fatal(err)
	}
	if p := ch.(webPush); p.cfg.Parallel != 16 || p.cfg.Retry != (Retry{3, time.Second, 30 * time.Second}) {
		t.Errorf("defaults %+v", p.cfg)
	}
}

// The same failure on hundreds of devices is said once, with how many.
func TestFailuresSaidOnce(t *testing.T) {
	var f failures
	if f.join() != nil {
		t.Error("nothing failed")
	}
	busy := errors.New("the push service answered 503")
	for range 300 {
		f.add(busy)
	}
	f.add(ErrExpired)
	err := f.join()
	if !errors.Is(err, busy) || !errors.Is(err, ErrExpired) {
		t.Errorf("%v", err)
	}
	if lines := strings.Split(err.Error(), "\n"); !slices.Equal(lines,
		[]string{"the push service answered 503 (300 times)", ErrExpired.Error()}) {
		t.Errorf("%q", lines)
	}
}

func TestJitter(t *testing.T) {
	for _, d := range []time.Duration{0, 1, 3, time.Second} {
		for range 100 {
			if j := jitter(d); j < d/2 || j > d {
				t.Fatalf("jitter(%v) = %v", d, j)
			}
		}
	}
}

// The real sleep stops when ctx ends.
func TestSleep(t *testing.T) {
	if err := sleep(t.Context(), time.Millisecond); err != nil {
		t.Error(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	start := time.Now()
	if err := sleep(ctx, time.Hour); !errors.Is(err, context.Canceled) || time.Since(start) > time.Second {
		t.Errorf("%v after %v", err, time.Since(start))
	}
}
