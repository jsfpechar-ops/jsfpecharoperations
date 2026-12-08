package pms

import (
	"context"
	"testing"
	"time"
)

func TestRateLimiterTokenBucket(t *testing.T) {
	c := &fakeClock{now: ariT0}
	lim := NewRateLimiter(20, 60*time.Second)
	lim.Now, lim.Sleep = c.Now, c.Sleep
	for i := 0; i < 40; i++ {
		if err := lim.Wait(context.Background(), "a"); err != nil {
			t.Fatal(err)
		}
	}
	if got := c.now.Sub(ariT0); got != 60*time.Second {
		t.Fatalf("40 sends on one property took %v, want 60s", got)
	}
	c.slept = nil
	before := c.now
	for i := 0; i < 20; i++ {
		if err := lim.Wait(context.Background(), "b"); err != nil {
			t.Fatal(err)
		}
	}
	if len(c.slept) != 0 || !c.now.Equal(before) {
		t.Fatal("second property was throttled by the first")
	}
}
