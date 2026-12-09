package actions

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const DefaultIdempotencyTTL = 7 * 24 * time.Hour

// DefaultIdempotencyLease bounds how long an in-progress reservation blocks other
// callers. A crashed caller's reservation becomes reclaimable after this window.
const DefaultIdempotencyLease = 60 * time.Second

// ErrIdempotencyInProgress is returned when another caller holds a live reservation
// for the same (owner, action, key).
var ErrIdempotencyInProgress = errors.New("idempotency_in_progress")

var errIdempotencyReservationLost = errors.New("idempotency_reservation_lost")

const idempotencyStateInProgress = "in_progress"
const idempotencyStateCompleted = "completed"

// IdempotencyStore persists action results keyed by (owner, action, key) so
// retried writes from Havel, MCP, APIs, or webhooks execute exactly once (C4).
// Acquire atomically claims the key, returning a cached payload on a live hit.
type IdempotencyStore interface {
	Acquire(ctx context.Context, actor Actor, actionName, key string, now, leaseUntil, expiresAt time.Time) ([]byte, bool, error)
	Complete(ctx context.Context, ownerID int64, actionName, key string, payload []byte, expiresAt time.Time) error
	Release(ctx context.Context, ownerID int64, actionName, key string) error
}

// PGIdempotencyStore persists idempotency records in public.action_key when
// migration 00031 is applied; gracefully behaves as a miss before migration.
type PGIdempotencyStore struct {
	Pool *pgxpool.Pool
}

func (s PGIdempotencyStore) ready(ctx context.Context) (bool, error) {
	if s.Pool == nil {
		return false, nil
	}
	var reg *string
	if err := s.Pool.QueryRow(ctx, `SELECT to_regclass('public.action_key')::text`).Scan(&reg); err != nil {
		return false, err
	}
	return reg != nil && *reg != "", nil
}

func idempotencyTS(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05+00:00")
}

func (s PGIdempotencyStore) Acquire(ctx context.Context, actor Actor, actionName, key string, now, leaseUntil, expiresAt time.Time) ([]byte, bool, error) {
	ok, err := s.ready(ctx)
	if err != nil || !ok {
		return nil, false, err
	}
	nowTS := idempotencyTS(now)
	for attempt := 0; attempt < 3; attempt++ {
		var claimed int
		err = s.Pool.QueryRow(ctx, `
		INSERT INTO action_key (owner_user_id, action_name, idempotency_key, actor_type, grant_id, result_json, created_at, expires_at, state, lease_until)
		VALUES ($1, $2, $3, $4, $5, '{}', $6, $7, 'in_progress', $8)
		ON CONFLICT (owner_user_id, action_name, idempotency_key) DO UPDATE SET
			actor_type = EXCLUDED.actor_type,
			grant_id = EXCLUDED.grant_id,
			result_json = '{}',
			created_at = EXCLUDED.created_at,
			expires_at = EXCLUDED.expires_at,
			state = 'in_progress',
			lease_until = EXCLUDED.lease_until
		WHERE action_key.expires_at < $6
			OR (action_key.state = 'in_progress' AND COALESCE(action_key.lease_until, '') < $6)
		RETURNING 1`,
			actor.OwnerUserID, actionName, key, actor.Type, strings.TrimSpace(actor.GrantID),
			nowTS, idempotencyTS(expiresAt), idempotencyTS(leaseUntil),
		).Scan(&claimed)
		if err == nil {
			return nil, false, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, false, err
		}
		var state, raw string
		err = s.Pool.QueryRow(ctx, `
		SELECT state, result_json FROM action_key
		WHERE owner_user_id = $1 AND action_name = $2 AND idempotency_key = $3`,
			actor.OwnerUserID, actionName, key,
		).Scan(&state, &raw)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, false, err
		}
		if state == idempotencyStateCompleted {
			return []byte(raw), true, nil
		}
		return nil, false, ErrIdempotencyInProgress
	}
	return nil, false, ErrIdempotencyInProgress
}

func (s PGIdempotencyStore) Complete(ctx context.Context, ownerID int64, actionName, key string, payload []byte, expiresAt time.Time) error {
	ok, err := s.ready(ctx)
	if err != nil || !ok {
		return err
	}
	tag, err := s.Pool.Exec(ctx, `
		UPDATE action_key
		SET state = 'completed', result_json = $4, expires_at = $5, lease_until = NULL
		WHERE owner_user_id = $1 AND action_name = $2 AND idempotency_key = $3 AND state = 'in_progress'`,
		ownerID, actionName, key, string(payload), idempotencyTS(expiresAt),
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errIdempotencyReservationLost
	}
	return nil
}

func (s PGIdempotencyStore) Release(ctx context.Context, ownerID int64, actionName, key string) error {
	ok, err := s.ready(ctx)
	if err != nil || !ok {
		return err
	}
	_, err = s.Pool.Exec(ctx, `
		DELETE FROM action_key
		WHERE owner_user_id = $1 AND action_name = $2 AND idempotency_key = $3 AND state = 'in_progress'`,
		ownerID, actionName, key,
	)
	return err
}

// MemoryIdempotencyStore is an in-memory store for unit tests and local runs.
type MemoryIdempotencyStore struct {
	mu      sync.Mutex
	entries map[string]memIdemEntry
}

type memIdemEntry struct {
	payload    []byte
	state      string
	leaseUntil time.Time
	expiresAt  time.Time
}

func NewMemoryIdempotencyStore() *MemoryIdempotencyStore {
	return &MemoryIdempotencyStore{entries: map[string]memIdemEntry{}}
}

func (m *MemoryIdempotencyStore) mapKey(ownerID int64, actionName, key string) string {
	return actionName + "|" + key + "|" + strconv.FormatInt(ownerID, 10)
}

func (m *MemoryIdempotencyStore) Acquire(_ context.Context, actor Actor, actionName, key string, now, leaseUntil, expiresAt time.Time) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := m.mapKey(actor.OwnerUserID, actionName, key)
	if ent, ok := m.entries[k]; ok {
		reclaimable := now.After(ent.expiresAt) || (ent.state == idempotencyStateInProgress && now.After(ent.leaseUntil))
		if !reclaimable {
			if ent.state == idempotencyStateCompleted {
				return append([]byte(nil), ent.payload...), true, nil
			}
			return nil, false, ErrIdempotencyInProgress
		}
	}
	m.entries[k] = memIdemEntry{state: idempotencyStateInProgress, leaseUntil: leaseUntil, expiresAt: expiresAt}
	return nil, false, nil
}

func (m *MemoryIdempotencyStore) Complete(_ context.Context, ownerID int64, actionName, key string, payload []byte, expiresAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := m.mapKey(ownerID, actionName, key)
	ent, ok := m.entries[k]
	if !ok || ent.state != idempotencyStateInProgress {
		return errIdempotencyReservationLost
	}
	m.entries[k] = memIdemEntry{payload: append([]byte(nil), payload...), state: idempotencyStateCompleted, expiresAt: expiresAt}
	return nil
}

func (m *MemoryIdempotencyStore) Release(_ context.Context, ownerID int64, actionName, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := m.mapKey(ownerID, actionName, key)
	if ent, ok := m.entries[k]; ok && ent.state == idempotencyStateInProgress {
		delete(m.entries, k)
	}
	return nil
}

// RunIdempotent executes fn at most once for (actor.OwnerUserID, actionName, key).
// Empty keys bypass storage and run fn directly. Returns (result, replayed, error).
// A concurrent caller holding a live reservation receives ErrIdempotencyInProgress.
// A failed fn releases the reservation so a retry can execute again.
func RunIdempotent[T any](
	ctx context.Context,
	store IdempotencyStore,
	actor Actor,
	actionName string,
	key string,
	ttl time.Duration,
	now time.Time,
	fn func(context.Context) (T, error),
) (T, bool, error) {
	var zero T
	cleanKey := strings.TrimSpace(key)
	if cleanKey == "" || store == nil {
		val, err := fn(ctx)
		return val, false, err
	}
	if ttl <= 0 {
		ttl = DefaultIdempotencyTTL
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	raw, hit, err := store.Acquire(ctx, actor, actionName, cleanKey, now, now.Add(DefaultIdempotencyLease), now.Add(ttl))
	if err != nil {
		return zero, false, err
	}
	if hit {
		var cached T
		if uerr := json.Unmarshal(raw, &cached); uerr != nil {
			return zero, false, uerr
		}
		return cached, true, nil
	}
	val, err := fn(ctx)
	if err != nil {
		return zero, false, releaseIdempotency(ctx, store, actor.OwnerUserID, actionName, cleanKey, err)
	}
	payload, merr := json.Marshal(val)
	if merr != nil {
		return zero, false, releaseIdempotency(ctx, store, actor.OwnerUserID, actionName, cleanKey, merr)
	}
	if cerr := store.Complete(ctx, actor.OwnerUserID, actionName, cleanKey, payload, now.Add(ttl)); cerr != nil {
		return zero, false, cerr
	}
	return val, false, nil
}

func releaseIdempotency(ctx context.Context, store IdempotencyStore, ownerID int64, actionName, key string, cause error) error {
	if rerr := store.Release(context.WithoutCancel(ctx), ownerID, actionName, key); rerr != nil {
		return errors.Join(cause, rerr)
	}
	return cause
}
