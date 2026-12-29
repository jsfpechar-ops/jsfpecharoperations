package apartmententrycode

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestLoadPlainRejectsOutOfRangePosition(t *testing.T) {
	ctx := context.Background()
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	for _, pos := range []int{0, 4} {
		// Bounds are checked before any DB access; nil pool is safe here.
		_, err := LoadPlain(ctx, nil, stubCrypto{}, 1, pos, at)
		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("pos %d: got %v, want pgx.ErrNoRows", pos, err)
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
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	form := &SaveForm{Position: 2, CodeType: "gate"}
	if _, err := Save(ctx, pool, stubCrypto{}, apt, form, "43210", at); err != nil {
		t.Fatal(err)
	}
	plain, err := LoadPlain(ctx, pool, stubCrypto{}, apt, 2, at)
	if err != nil || plain != "43210" {
		t.Fatalf("LoadPlain = %q, %v", plain, err)
	}
	if _, err := LoadPlain(ctx, pool, stubCrypto{}, apt, 1, at); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("empty slot: %v", err)
	}
}