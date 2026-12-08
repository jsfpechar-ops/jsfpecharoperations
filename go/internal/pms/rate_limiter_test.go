package pms

import (
	"context"
	"testing"
	"time"
)

func TestRateLimiterStrictRolling60sWindow(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	rl := NewRateLimiter(20, time.Minute)
	rl.Now = func() time.Time { return now }
	rl.Sleep = func(_ context.Context, d time.Duration) error {
		now = now.Add(d)
		return nil
	}

	var sent []time.Time
	for i := 0; i < 45; i++ {
		if err := rl.Wait(context.Background(), "prop-1"); err != nil {
			t.Fatalf("Wait #%d failed: %v", i, err)
		}
		sent = append(sent, now)
		// Simulate 1s spacing during bursts so a naive token bucket would refill
		// and allow >20 requests within 60s.
		now = now.Add(time.Second)
	}

	for i, ts := range sent {
		windowEnd := ts.Add(time.Minute)
		count := 0
		for j := i; j < len(sent) && sent[j].Before(windowEnd); j++ {
			count++
		}
		if count > 20 {
			t.Fatalf("rolling 60s window starting at idx %d (%v) sent %d requests, want <= 20", i, ts, count)
		}
	}
}
