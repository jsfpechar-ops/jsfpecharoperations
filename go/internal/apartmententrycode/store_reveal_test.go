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
	at := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	for _, pos := range []int{0, 4, -1} {
		_, err := LoadPlain(ctx, nil, stubCrypto{}, 1, pos, at)
		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("position %d: got %v, want ErrNoRows", pos, err)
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
	if _, err := pool.Exec(ctx, `INSERT INTO apartment (id, legal_entity_id, internal_name, active, created_at) VALUES ($1, $1, 'Reveal', 1, '2026-01-01')`, apt); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UTC()
	form := &SaveForm{CodeType: "building_entrance"}
	if _, err := Save(ctx, pool, stubCrypto{}, apt, form, "9911", stamp); err != nil {
		t.Fatal(err)
	}
	got, err := LoadPlain(ctx, pool, stubCrypto{}, apt, 1, stamp)
	if err != nil || got != "9911" {
		t.Fatalf("LoadPlain = %q, %v", got, err)
	}
	_, err = LoadPlain(ctx, pool, stubCrypto{}, apt, 2, stamp)
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("empty slot 2: got %v", err)
	}
}
