package actions

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const DefaultIdempotencyTTL = 7 * 24 * time.Hour

// IdempotencyStore persists action results keyed by (owner, action, key) so
// retried writes from Havel, MCP, APIs, or webhooks execute exactly once (C4).
type IdempotencyStore interface {
	Load(ctx context.Context, ownerID int64, actionName, key string, now time.Time) ([]byte, bool, error)
	Save(ctx context.Context, actor Actor, actionName, key string, payload []byte, now, expiresAt time.Time) error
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

func (s PGIdempotencyStore) Load(ctx context.Context, ownerID int64, actionName, key string, now time.Time) ([]byte, bool, error) {
	ok, err := s.ready(ctx)
	if err != nil || !ok {
		return nil, false, err
	}
	var raw string
	err = s.Pool.QueryRow(ctx, `
		SELECT result_json FROM action_key
		WHERE owner_user_id = $1 AND action_name = $2 AND idempotency_key = $3 AND expires_at >= $4`,
		ownerID, actionName, key, now.UTC().Format("2006-01-02T15:04:05+00:00"),
	).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return []byte(raw), true, nil
}

func (s PGIdempotencyStore) Save(ctx context.Context, actor Actor, actionName, key string, payload []byte, now, expiresAt time.Time) error {
	ok, err := s.ready(ctx)
	if err != nil || !ok {
		return err
	}
	_, err = s.Pool.Exec(ctx, `
		INSERT INTO action_key (owner_user_id, action_name, idempotency_key, actor_type, grant_id, result_json, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (owner_user_id, action_name, idempotency_key) DO NOTHING`,
		actor.OwnerUserID, actionName, key, actor.Type, strings.TrimSpace(actor.GrantID),
		string(payload),
		now.UTC().Format("2006-01-02T15:04:05+00:00"),
		expiresAt.UTC().Format("2006-01-02T15:04:05+00:00"),
	)
	return err
}

// MemoryIdempotencyStore is an in-memory store for unit tests and local runs.
type MemoryIdempotencyStore struct {
	mu      sync.Mutex
	entries map[string]memIdemEntry
}

type memIdemEntry struct {
	payload   []byte
	expiresAt time.Time
}

func NewMemoryIdempotencyStore() *MemoryIdempotencyStore {
	return &MemoryIdempotencyStore{entries: map[string]memIdemEntry{}}
}

func (m *MemoryIdempotencyStore) mapKey(ownerID int64, actionName, key string) string {
	return actionName + "|" + key + "|" + string(rune(ownerID))
}

func (m *MemoryIdempotencyStore) Load(_ context.Context, ownerID int64, actionName, key string, now time.Time) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := m.mapKey(ownerID, actionName, key)
	ent, ok := m.entries[k]
	if !ok || now.After(ent.expiresAt) {
		return nil, false, nil
	}
	return append([]byte(nil), ent.payload...), true, nil
}

func (m *MemoryIdempotencyStore) Save(_ context.Context, actor Actor, actionName, key string, payload []byte, _, expiresAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := m.mapKey(actor.OwnerUserID, actionName, key)
	if _, exists := m.entries[k]; !exists {
		m.entries[k] = memIdemEntry{payload: append([]byte(nil), payload...), expiresAt: expiresAt}
	}
	return nil
}

// RunIdempotent executes fn at most once for (actor.OwnerUserID, actionName, key).
// Empty keys bypass storage and run fn directly. Returns (result, replayed, error).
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
	if raw, hit, err := store.Load(ctx, actor.OwnerUserID, actionName, cleanKey, now); err == nil && hit {
		var cached T
		if uerr := json.Unmarshal(raw, &cached); uerr == nil {
			return cached, true, nil
		}
	}
	val, err := fn(ctx)
	if err != nil {
		return zero, false, err
	}
	if raw, merr := json.Marshal(val); merr == nil {
		_ = store.Save(ctx, actor, actionName, cleanKey, raw, now, now.Add(ttl))
	}
	return val, false, nil
}
