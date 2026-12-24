package notify

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"
)

// Retry is how a delivery that failed for a reason that may pass (the push
// service busy or down, the network) is tried again: after Wait, then after
// twice as long, and so on up to MaxWait. Each wait is a random amount between
// half and all of it, so that the hundreds of deliveries of one message that
// failed together do not come back together.
//
// It never waits past the message's Expires, nor after ctx ends: the delivery
// ends with the last failure.
type Retry struct {
	// Attempts is how many times in all, counting the first: 3 if zero, and 1
	// never tries again.
	Attempts int
	// Wait is before the second attempt, a second if zero.
	Wait time.Duration
	// MaxWait is the longest wait, 30 seconds if zero.
	MaxWait time.Duration
}

func (r Retry) withDefaults() (Retry, error) {
	if r.Attempts < 0 || r.Wait < 0 || r.MaxWait < 0 {
		return r, errors.New("notify: Retry cannot have negative values")
	}
	if r.Attempts == 0 {
		r.Attempts = 3
	}
	if r.Wait == 0 {
		r.Wait = time.Second
	}
	if r.MaxWait == 0 {
		r.MaxWait = 30 * time.Second
	}
	if r.MaxWait < r.Wait {
		return r, errors.New("notify: Retry.MaxWait cannot be shorter than Retry.Wait")
	}
	return r, nil
}

// jitter is a random duration between half of d and d.
func jitter(d time.Duration) time.Duration {
	half := d / 2
	if half <= 0 {
		return d
	}
	return half + rand.N(d-half+1) //nolint:gosec // G404: spreading retries out, not a secret
}

// sleep waits d, or until ctx ends, and then says why it stopped.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
