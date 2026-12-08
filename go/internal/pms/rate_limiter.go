package pms

import (
	"context"
	"sync"
	"time"
)

// RateLimiter enforces a strict rolling sliding window of at most Capacity
// events per key in any contiguous Window duration. Unlike a classic token
// bucket, a burst cannot combine with refilled tokens to exceed Capacity within
// any 60-second window. Now and Sleep are fields so tests can drive a fake clock.
type RateLimiter struct {
	Capacity int
	Window   time.Duration
	Now      func() time.Time
	Sleep    func(context.Context, time.Duration) error

	mu   sync.Mutex
	hits map[string][]time.Time
}

func NewRateLimiter(capacity int, window time.Duration) *RateLimiter {
	return &RateLimiter{
		Capacity: capacity,
		Window:   window,
		Now:      time.Now,
		Sleep:    sleepContext,
		hits:     map[string][]time.Time{},
	}
}

// Wait blocks until recording a request for key stays within Capacity over the
// rolling Window, or ctx is done.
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
	if r.Capacity <= 0 || r.Window <= 0 {
		return 0
	}
	if r.hits == nil {
		r.hits = map[string][]time.Time{}
	}
	now := r.Now()
	cutoff := now.Add(-r.Window)
	stamps := r.hits[key]
	keep := 0
	for keep < len(stamps) && !stamps[keep].After(cutoff) {
		keep++
	}
	if keep > 0 {
		stamps = append(stamps[:0], stamps[keep:]...)
	}
	if len(stamps) < r.Capacity {
		r.hits[key] = append(stamps, now)
		return 0
	}
	r.hits[key] = stamps
	wait := stamps[0].Add(r.Window).Sub(now)
	if wait <= 0 {
		return time.Nanosecond
	}
	return wait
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
