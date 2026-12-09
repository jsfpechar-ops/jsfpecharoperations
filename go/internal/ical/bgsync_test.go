package ical

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)}
}

func waitIdle(t *testing.T, b *BgSyncer, ownerID int64) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		b.mu.Lock()
		st := b.owners[ownerID]
		idle := st != nil && !st.inFlight
		b.mu.Unlock()
		if idle {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("owner %d still in flight after 2s", ownerID)
}

func TestTriggerReturnsWithoutWaitingForRun(t *testing.T) {
	release := make(chan struct{})
	done := make(chan struct{})
	b := &BgSyncer{Run: func(ctx context.Context, ownerID int64) error {
		<-release
		close(done)
		return nil
	}}
	start := time.Now()
	if !b.Trigger(1) {
		t.Fatal("first trigger should start a sync")
	}
	if elapsed := time.Since(start); elapsed > 20*time.Millisecond {
		t.Fatalf("Trigger blocked for %v", elapsed)
	}
	close(release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run never finished")
	}
	waitIdle(t, b, 1)
}

func TestTriggerDeduplicatesConcurrentCallsWhileInFlight(t *testing.T) {
	var calls atomic.Int32
	gate := make(chan struct{})
	b := &BgSyncer{Run: func(ctx context.Context, ownerID int64) error {
		calls.Add(1)
		<-gate
		return nil
	}}
	const n = 10
	var ready sync.WaitGroup
	ready.Add(1)
	var wg sync.WaitGroup
	results := make(chan bool, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ready.Wait()
			results <- b.Trigger(7)
		}()
	}
	ready.Done()
	wg.Wait()
	close(results)
	started := 0
	for ok := range results {
		if ok {
			started++
		}
	}
	if started != 1 {
		t.Fatalf("%d of %d concurrent triggers started a sync, want 1", started, n)
	}
	close(gate)
	waitIdle(t, b, 7)
	if got := calls.Load(); got != 1 {
		t.Fatalf("Run called %d times, want 1", got)
	}
}

func TestTriggerCooldownIsFiveMinutes(t *testing.T) {
	clock := newFakeClock()
	var calls atomic.Int32
	b := &BgSyncer{Now: clock.Now, Run: func(ctx context.Context, ownerID int64) error {
		calls.Add(1)
		return nil
	}}
	if !b.Trigger(1) {
		t.Fatal("first trigger should start a sync")
	}
	waitIdle(t, b, 1)
	clock.Advance(4*time.Minute + 59*time.Second)
	if b.Trigger(1) {
		t.Fatal("trigger inside the 5 minute cooldown should be skipped")
	}
	clock.Advance(2 * time.Second)
	if !b.Trigger(1) {
		t.Fatal("trigger after the 5 minute cooldown should start a sync")
	}
	waitIdle(t, b, 1)
	if got := calls.Load(); got != 2 {
		t.Fatalf("Run called %d times, want 2", got)
	}
}

func TestTriggerErrorStillCoolsDown(t *testing.T) {
	clock := newFakeClock()
	var calls atomic.Int32
	b := &BgSyncer{Now: clock.Now, Run: func(ctx context.Context, ownerID int64) error {
		calls.Add(1)
		return errors.New("feed unreachable")
	}}
	if !b.Trigger(1) {
		t.Fatal("first trigger should start a sync")
	}
	waitIdle(t, b, 1)
	clock.Advance(time.Minute)
	if b.Trigger(1) {
		t.Fatal("a failed sync must still cool down")
	}
	clock.Advance(4*time.Minute + time.Second)
	if !b.Trigger(1) {
		t.Fatal("trigger after cooldown should retry a failed sync")
	}
	waitIdle(t, b, 1)
	if got := calls.Load(); got != 2 {
		t.Fatalf("Run called %d times, want 2", got)
	}
}

func TestTriggerOwnersAreIsolated(t *testing.T) {
	gate := make(chan struct{})
	b := &BgSyncer{Run: func(ctx context.Context, ownerID int64) error {
		if ownerID == 1 {
			<-gate
		}
		return nil
	}}
	if !b.Trigger(1) {
		t.Fatal("owner 1 should start")
	}
	if !b.Trigger(2) {
		t.Fatal("owner 2 must not wait for owner 1")
	}
	waitIdle(t, b, 2)
	if b.Trigger(2) {
		t.Fatal("owner 2 should be on its own cooldown")
	}
	if b.Trigger(1) {
		t.Fatal("owner 1 in flight must not start again")
	}
	close(gate)
	waitIdle(t, b, 1)
}

func TestTriggerRejectsInvalidOwnerAndMissingRun(t *testing.T) {
	var calls atomic.Int32
	b := &BgSyncer{Run: func(ctx context.Context, ownerID int64) error {
		calls.Add(1)
		return nil
	}}
	if b.Trigger(0) || b.Trigger(-5) {
		t.Fatal("non-positive owner IDs must not start a sync")
	}
	empty := &BgSyncer{}
	if empty.Trigger(1) {
		t.Fatal("a syncer without Run must not start a sync")
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("Run called %d times, want 0", got)
	}
}

func TestTriggerOwnerBackgroundSyncGuards(t *testing.T) {
	t.Cleanup(ResetDefaultBgSyncerForTest)
	getenv := func(string) string { return "" }
	if TriggerOwnerBackgroundSync(nil, getenv, 1, nil) {
		t.Fatal("nil pool must not start bg sync")
	}
	if TriggerOwnerBackgroundSync(nil, getenv, 0, nil) || TriggerOwnerBackgroundSync(nil, getenv, -3, nil) {
		t.Fatal("invalid owner must not start bg sync")
	}
	disabled := func(k string) string {
		if k == "UBYHOST_DISABLE_BG_SYNC" {
			return "1"
		}
		return ""
	}
	// Non-nil pool is never queried when the disable flag is set.
	stubPool := new(pgxpool.Pool)
	if TriggerOwnerBackgroundSync(stubPool, disabled, 42, nil) {
		t.Fatal("UBYHOST_DISABLE_BG_SYNC must block bg sync")
	}
}

func TestTriggerPanicClearsInFlight(t *testing.T) {
	clock := newFakeClock()
	var calls atomic.Int32
	b := &BgSyncer{Now: clock.Now, Run: func(ctx context.Context, ownerID int64) error {
		if calls.Add(1) == 1 {
			panic("feed parser exploded")
		}
		return nil
	}}
	if !b.Trigger(1) {
		t.Fatal("first trigger should start a sync")
	}
	waitIdle(t, b, 1)
	clock.Advance(5*time.Minute + time.Second)
	if !b.Trigger(1) {
		t.Fatal("owner must not stay stuck after a panic")
	}
	waitIdle(t, b, 1)
	if got := calls.Load(); got != 2 {
		t.Fatalf("Run called %d times, want 2", got)
	}
}
