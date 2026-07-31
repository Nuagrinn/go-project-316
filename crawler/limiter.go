package crawler

import (
	"context"
	"sync"
	"time"
)

type requestLimiter struct {
	interval      time.Duration
	mu            sync.Mutex
	nextRequestAt time.Time
}

func newRequestLimiter(opts Options) *requestLimiter {
	interval := opts.Delay
	if opts.RPS > 0 {
		interval = time.Second / time.Duration(opts.RPS)
		if interval <= 0 {
			interval = time.Nanosecond
		}
	}
	if interval <= 0 {
		return nil
	}

	return &requestLimiter{interval: interval}
}

func (limiter *requestLimiter) Wait(ctx context.Context) error {
	limiter.mu.Lock()

	now := time.Now()
	waitUntil := now
	if limiter.nextRequestAt.IsZero() || !limiter.nextRequestAt.After(now) {
		limiter.nextRequestAt = now.Add(limiter.interval)
	} else {
		waitUntil = limiter.nextRequestAt
		limiter.nextRequestAt = limiter.nextRequestAt.Add(limiter.interval)
	}

	limiter.mu.Unlock()

	waitFor := time.Until(waitUntil)
	if waitFor <= 0 {
		return nil
	}

	timer := time.NewTimer(waitFor)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
