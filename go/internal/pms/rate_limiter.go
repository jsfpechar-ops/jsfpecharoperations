package pms

import (
	"context"
	"math"
	"sync"
	"time"
)

// RateLimiter is a per-key token bucket. Capacity tokens refill evenly over Window.
// Now and Sleep are fields so tests can drive a fake clock.
type RateLimiter struct {
	Capacity int
	Window   time.Duration
	Now      func() time.Time
	Sleep    func(context.Context, time.Duration) error

	mu      sync.Mutex
	buckets map[string]*tokenBucket
}

type tokenBucket struct {
	tokens float64
	last   time.Time
}

func NewRateLimiter(capacity int, window time.Duration) *RateLimiter {
	return &RateLimiter{
		Capacity: capacity,
		Window:   window,
		Now:      time.Now,
		Sleep:    sleepContext,
		buckets:  map[string]*tokenBucket{},
	}
}

// Wait blocks until one token is available for key, or ctx is done.
func (r *RateLimiter) Wait(ctx context.Context, key string) error {
	for {
		wait := r.reserve(key)
		if wait <= 0 {
			return nil
		}
		if err := r.Sleep(ctx, wait); err != nil {
			return err
		}
	}
}

func (r *RateLimiter) reserve(key string) time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.buckets == nil {
		r.buckets = map[string]*tokenBucket{}
	}
	now := r.Now()
	perToken := float64(r.Window) / float64(r.Capacity)
	b, ok := r.buckets[key]
	if !ok {
		b = &tokenBucket{tokens: float64(r.Capacity), last: now}
		r.buckets[key] = b
	}
	if elapsed := now.Sub(b.last); elapsed > 0 {
		b.tokens += float64(elapsed) / perToken
		if b.tokens > float64(r.Capacity) {
			b.tokens = float64(r.Capacity)
		}
		b.last = now
	}
	if b.tokens >= 1 {
		b.tokens--
		return 0
	}
	return time.Duration(math.Ceil((1 - b.tokens) * perToken))
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
