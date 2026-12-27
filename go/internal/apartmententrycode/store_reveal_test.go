package apartmententrycode

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestLoadPlainRejectsInvalidPosition(t *testing.T) {
	pool := entryCodeTestPool(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for _, pos := range []int{0, 4} {
		if _, err := LoadPlain(ctx, pool, stubCrypto{}, 1, pos, at); err != pgx.ErrNoRows {
			t.Fatalf("position %d: err=%v, want ErrNoRows", pos, err)
		}
	}
}

func TestLoadPlainDecryptsSavedCode(t *testing.T) {
	pool := entryCodeTestPool(t)
	ctx := context.Background()
	apt := int64(880_001)
	stamp := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	if _, err := pool.Exec(ctx, `INSERT INTO legal_entity (id, name, created_at) VALUES ($1, 'reveal-test', $1) ON CONFLICT DO NOTHING`, apt); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO apartment (id, legal_entity_id, internal_name, active, created_at) VALUES ($1, $1, 'Reveal', 1, $2)`, apt, stamp); err != nil {
		t.Fatal(err)
	}
	form := &SaveForm{CodeType: "gate", Open: true, Position: 2}
	if _, err := Save(ctx, pool, stubCrypto{}, apt, form, "5678#", stamp); err != nil {
		t.Fatal(err)
	}
	got, err := LoadPlain(ctx, pool, stubCrypto{}, apt, 2, stamp)
	if err != nil || got != "5678#" {
		t.Fatalf("LoadPlain() = %q, %v", got, err)
	}
	if _, err := LoadPlain(ctx, pool, stubCrypto{}, apt+1, 2, stamp); err != pgx.ErrNoRows {
		t.Fatalf("foreign apartment: err=%v, want ErrNoRows", err)
	}
}