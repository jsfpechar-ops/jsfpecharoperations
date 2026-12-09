package ical

import (
	"context"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	DefaultStaleSyncCooldown = 5 * time.Minute
	DefaultBgSyncTimeout     = 45 * time.Second
)

// BgSyncer runs at most one background sync per owner at a time and skips an
// owner for Cooldown after each run, failed or not, so a broken feed is not
// fetched on every page view.
type BgSyncer struct {
	Cooldown time.Duration
	Timeout  time.Duration
	Now      func() time.Time
	Run      func(ctx context.Context, ownerID int64) error

	mu     sync.Mutex
	owners map[int64]*ownerSyncState
}

type ownerSyncState struct {
	inFlight bool
	lastDone time.Time
}

// Trigger starts Run for the owner in a goroutine and returns true, or returns
// false at once when the owner is already in flight or still cooling down.
func (b *BgSyncer) Trigger(ownerID int64) bool {
	return b.triggerWith(ownerID, b.Run)
}

func (b *BgSyncer) triggerWith(ownerID int64, run func(ctx context.Context, ownerID int64) error) bool {
	if ownerID <= 0 || run == nil {
		return false
	}
	now := b.now()
	b.mu.Lock()
	if b.owners == nil {
		b.owners = map[int64]*ownerSyncState{}
	}
	st := b.owners[ownerID]
	if st == nil {
		st = &ownerSyncState{}
		b.owners[ownerID] = st
	}
	if st.inFlight || (!st.lastDone.IsZero() && now.Sub(st.lastDone) < b.cooldown()) {
		b.mu.Unlock()
		return false
	}
	st.inFlight = true
	b.mu.Unlock()

	go b.runOwner(ownerID, st, run)
	return true
}

func (b *BgSyncer) runOwner(ownerID int64, st *ownerSyncState, run func(ctx context.Context, ownerID int64) error) {
	ctx, cancel := context.WithTimeout(context.Background(), b.timeout())
	defer cancel()
	defer func() {
		if r := recover(); r != nil {
			slog.Error("bg_ical_sync_panic", "owner", ownerID, "panic", r)
		}
		b.mu.Lock()
		st.inFlight = false
		st.lastDone = b.now()
		b.mu.Unlock()
	}()
	if err := run(ctx, ownerID); err != nil {
		slog.Warn("bg_ical_sync_failed", "owner", ownerID, "err", err)
	}
}

func (b *BgSyncer) cooldown() time.Duration {
	if b.Cooldown <= 0 {
		return DefaultStaleSyncCooldown
	}
	return b.Cooldown
}

func (b *BgSyncer) timeout() time.Duration {
	if b.Timeout <= 0 {
		return DefaultBgSyncTimeout
	}
	return b.Timeout
}

func (b *BgSyncer) now() time.Time {
	if b.Now == nil {
		return time.Now()
	}
	return b.Now()
}

var (
	defaultBgMu     sync.Mutex
	defaultBgSyncer = &BgSyncer{}
)

func defaultSyncer() *BgSyncer {
	defaultBgMu.Lock()
	defer defaultBgMu.Unlock()
	return defaultBgSyncer
}

// ResetDefaultBgSyncerForTest forgets every owner's cooldown and in-flight state.
func ResetDefaultBgSyncerForTest() {
	defaultBgMu.Lock()
	defer defaultBgMu.Unlock()
	defaultBgSyncer = &BgSyncer{}
}

// TriggerOwnerBackgroundSync starts a non-blocking calendar sync for the owner
// and, when it succeeds, calls afterSync. It returns false without syncing when
// the pool is nil, the owner is invalid, UBYHOST_DISABLE_BG_SYNC is 1, or the
// owner is still in flight or cooling down.
func TriggerOwnerBackgroundSync(pool *pgxpool.Pool, getenv func(string) string, ownerID int64, afterSync func(ctx context.Context, ownerID int64)) bool {
	if pool == nil || ownerID <= 0 {
		return false
	}
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	if getenv("UBYHOST_DISABLE_BG_SYNC") == "1" {
		return false
	}
	run := func(ctx context.Context, owner int64) error {
		_, err := SyncOwner(ctx, pool, getenv, FetchOptions{Resolver: net.DefaultResolver, AllowPrivate: AllowPrivate(getenv)}, owner)
		if err == nil && afterSync != nil {
			afterSync(ctx, owner)
		}
		return err
	}
	return defaultSyncer().triggerWith(ownerID, run)
}
