package apartmententrycode

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestLoadPlainRejectsInvalidPosition(t *testing.T) {
	pool := entryCodeTestPool(t)
	ctx := context.Background()
	apt := int64(770001)
	for _, pos := range []int{0, 4, -1} {
		if _, err := LoadPlain(ctx, pool, stubCrypto{}, apt, pos, time.Now().UTC()); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("pos %d: want ErrNoRows, got %v", pos, err)
		}
	}
}

func TestLoadPlainMissingRow(t *testing.T) {
	pool := entryCodeTestPool(t)
	ctx := context.Background()
	apt := int64(770002)
	if _, err := pool.Exec(ctx, `INSERT INTO legal_entity (id, name, created_at) VALUES ($1, 'test', '2026-01-01') ON CONFLICT DO NOTHING`, apt); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO apartment (id, legal_entity_id, internal_name, active, created_at) VALUES ($1, $1, 'Test', 1, '2026-01-01')`, apt); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPlain(ctx, pool, stubCrypto{}, apt, 1, time.Now().UTC()); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("empty slot: got %v", err)
	}
}

func TestLoadPlainDecryptsSavedCode(t *testing.T) {
	pool := entryCodeTestPool(t)
	ctx := context.Background()
	apt := int64(770003)
	if _, err := pool.Exec(ctx, `INSERT INTO legal_entity (id, name, created_at) VALUES ($1, 'test', '2026-01-01') ON CONFLICT DO NOTHING`, apt); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO apartment (id, legal_entity_id, internal_name, active, created_at) VALUES ($1, $1, 'Test', 1, '2026-01-01')`, apt); err != nil {
		t.Fatal(err)
	}
	stamp := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	if _, err := Save(ctx, pool, stubCrypto{}, apt, &SaveForm{CodeType: "gate", Position: 2}, "gate-4829", stamp); err != nil {
		t.Fatal(err)
	}
	got, err := LoadPlain(ctx, pool, stubCrypto{}, apt, 2, stamp)
	if err != nil {
		t.Fatal(err)
	}
	if got != "gate-4829" {
		t.Fatalf("plain code = %q", got)
	}
}