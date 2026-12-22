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
	crypto := stubCrypto{}
	apt := int64(time.Now().UnixNano() % 900000)
	stamp := time.Now().UTC()
	if _, err := pool.Exec(ctx, `INSERT INTO legal_entity (id, name, created_at) VALUES ($1, 'test', '2026-01-01') ON CONFLICT DO NOTHING`, apt); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO apartment (id, legal_entity_id, internal_name, active, created_at) VALUES ($1, $1, 'Test', 1, '2026-01-01')`, apt); err != nil {
		t.Fatal(err)
	}
	for _, pos := range []int{0, 4} {
		_, err := LoadPlain(ctx, pool, crypto, apt, pos, stamp)
		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("position %d: %v, want ErrNoRows", pos, err)
		}
	}
}

func TestLoadPlainDecryptsSavedCode(t *testing.T) {
	pool := entryCodeTestPool(t)
	ctx := context.Background()
	crypto := stubCrypto{}
	apt := int64(time.Now().UnixNano()%900000 + 1)
	stamp := time.Now().UTC()
	if _, err := pool.Exec(ctx, `INSERT INTO legal_entity (id, name, created_at) VALUES ($1, 'test', '2026-01-01') ON CONFLICT DO NOTHING`, apt); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO apartment (id, legal_entity_id, internal_name, active, created_at) VALUES ($1, $1, 'Test', 1, '2026-01-01')`, apt); err != nil {
		t.Fatal(err)
	}
	form := &SaveForm{CodeType: "gate"}
	if _, err := Save(ctx, pool, crypto, apt, form, "1234#ok", stamp); err != nil {
		t.Fatal(err)
	}
	got, err := LoadPlain(ctx, pool, crypto, apt, 1, stamp)
	if err != nil || got != "1234#ok" {
		t.Fatalf("LoadPlain = %q %v", got, err)
	}
	_, err = LoadPlain(ctx, pool, crypto, apt, 2, stamp)
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("empty slot 2: %v", err)
	}
}