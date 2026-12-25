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
	at := time.Now().UTC()
	for _, pos := range []int{0, 4, -1} {
		_, err := LoadPlain(ctx, pool, crypto, 1, pos, at)
		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("pos %d: err = %v, want ErrNoRows", pos, err)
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
	form := &SaveForm{Open: true, Position: 1, CodeType: "gate"}
	if _, err := Save(ctx, pool, crypto, apt, form, "98765", stamp); err != nil {
		t.Fatal(err)
	}
	plain, err := LoadPlain(ctx, pool, crypto, apt, 1, stamp)
	if err != nil || plain != "98765" {
		t.Fatalf("LoadPlain = %q, %v", plain, err)
	}
	if _, err := LoadPlain(ctx, pool, crypto, apt+1, 1, stamp); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("other apartment: %v", err)
	}
	if _, err := LoadPlain(ctx, pool, crypto, apt, 2, stamp); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("empty slot: %v", err)
	}
}