package apartmententrycode

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// LoadPlain must reject slot numbers outside 1–3 before touching the database,
// so a bad client cannot probe arbitrary positions.
func TestLoadPlainRejectsOutOfRangePosition(t *testing.T) {
	ctx := context.Background()
	at := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	for _, pos := range []int{0, -1, 4, 99} {
		_, err := LoadPlain(ctx, nil, stubCrypto{}, 1, pos, at)
		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("position %d: err %v, want ErrNoRows", pos, err)
		}
	}
}

func TestLoadPlainDecryptsSavedCode(t *testing.T) {
	pool := entryCodeTestPool(t)
	ctx := context.Background()
	apt := int64(time.Now().UnixNano() % 900000)
	if _, err := pool.Exec(ctx, `INSERT INTO legal_entity (id, name, created_at) VALUES ($1, 'test', '2026-01-01') ON CONFLICT DO NOTHING`, apt); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO apartment (id, legal_entity_id, internal_name, active, created_at) VALUES ($1, $1, 'Test', 1, '2026-01-01')`, apt); err != nil {
		t.Fatal(err)
	}
	crypto := stubCrypto{}
	stamp := time.Now().UTC()
	form := &SaveForm{CodeType: "gate", Position: 2}
	if _, err := Save(ctx, pool, crypto, apt, form, "gate-48291", stamp); err != nil {
		t.Fatal(err)
	}
	got, err := LoadPlain(ctx, pool, crypto, apt, 2, stamp)
	if err != nil || got != "gate-48291" {
		t.Fatalf("LoadPlain = %q, %v", got, err)
	}
}

func TestLoadPlainMissingSlotIsNoRows(t *testing.T) {
	pool := entryCodeTestPool(t)
	ctx := context.Background()
	apt := int64(time.Now().UnixNano()%900000 + 1)
	if _, err := pool.Exec(ctx, `INSERT INTO legal_entity (id, name, created_at) VALUES ($1, 'test', '2026-01-01') ON CONFLICT DO NOTHING`, apt); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO apartment (id, legal_entity_id, internal_name, active, created_at) VALUES ($1, $1, 'Test', 1, '2026-01-01')`, apt); err != nil {
		t.Fatal(err)
	}
	_, err := LoadPlain(ctx, pool, stubCrypto{}, apt, 1, time.Now().UTC())
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("empty slot: %v, want ErrNoRows", err)
	}
}