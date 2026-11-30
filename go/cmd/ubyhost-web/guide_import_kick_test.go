package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestGuideImportKickRunsImmediatelyAndDrainsPending(t *testing.T) {
	orig := guideImportKickPass
	t.Cleanup(func() { guideImportKickPass = orig })

	t.Run("no token is a no-op", func(t *testing.T) {
		t.Setenv("UBYHOST_APIFY_TOKEN", "")
		var calls atomic.Int32
		guideImportKickPass = func(context.Context, *pgxpool.Pool) (int, error) {
			calls.Add(1)
			return 0, nil
		}
		guideImportKick(&pgxpool.Pool{})
		time.Sleep(25 * time.Millisecond)
		if calls.Load() != 0 {
			t.Fatalf("expected 0 calls without token, got %d", calls.Load())
		}
	})

	t.Run("kicks immediately and reruns once when kicked mid-flight", func(t *testing.T) {
		t.Setenv("UBYHOST_APIFY_TOKEN", "apify_test_token")
		started := make(chan struct{}, 2)
		release := make(chan struct{})
		done := make(chan struct{})
		var calls atomic.Int32
		guideImportKickPass = func(context.Context, *pgxpool.Pool) (int, error) {
			n := calls.Add(1)
			started <- struct{}{}
			if n == 1 {
				<-release
			}
			if n == 2 {
				close(done)
			}
			return 1, nil
		}

		pool := &pgxpool.Pool{}
		guideImportKick(pool)
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("first kick did not start immediately")
		}

		// Second submission arriving mid-flight schedules one more pass.
		guideImportKick(pool)
		close(release)

		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatalf("second kick did not run after first finished (calls=%d)", calls.Load())
		}
		if got := calls.Load(); got != 2 {
			t.Fatalf("calls = %d, want 2", got)
		}
	})
}
