package apartmententrycode

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestLoadPlainRejectsInvalidPosition(t *testing.T) {
	ctx := context.Background()
	for _, pos := range []int{0, -1, 4, 99} {
		_, err := LoadPlain(ctx, nil, stubCrypto{}, 1, pos, time.Now())
		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("pos %d: err = %v, want pgx.ErrNoRows", pos, err)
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
	stamp := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	form := &SaveForm{CodeType: "gate"}
	if _, err := Save(ctx, pool, stubCrypto{}, apt, form, "482916", stamp); err != nil {
		t.Fatal(err)
	}
	plain, err := LoadPlain(ctx, pool, stubCrypto{}, apt, 1, stamp)
	if err != nil {
		t.Fatal(err)
	}
	if plain != "482916" {
		t.Fatalf("plain = %q, want 482916", plain)
	}
	_, err = LoadPlain(ctx, pool, stubCrypto{}, apt, 2, stamp)
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("empty slot: err = %v, want pgx.ErrNoRows", err)
	}
}