package apartmententrycode

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestLoadPlainRejectsInvalidPosition(t *testing.T) {
	ctx := context.Background()
	stamp := time.Now().UTC()
	for _, pos := range []int{0, 4, -1} {
		_, err := LoadPlain(ctx, nil, stubCrypto{}, 1, pos, stamp)
		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("pos %d: err = %v, want ErrNoRows", pos, err)
		}
	}
}

func TestLoadPlainDecryptsSavedCode(t *testing.T) {
	pool := entryCodeTestPool(t)
	ctx := context.Background()
	stamp := time.Now().UTC()
	crypto := stubCrypto{}
	apt := int64(time.Now().UnixNano()%900000 + 1)
	seedEntryCodeApartment(t, pool, apt)
	form := &SaveForm{CodeType: "gate"}
	if _, err := Save(ctx, pool, crypto, apt, form, "gate-42", stamp); err != nil {
		t.Fatal(err)
	}
	plain, err := LoadPlain(ctx, pool, crypto, apt, 1, stamp)
	if err != nil {
		t.Fatal(err)
	}
	if plain != "gate-42" {
		t.Fatalf("plain = %q, want gate-42", plain)
	}
	if _, err := LoadPlain(ctx, pool, crypto, apt, 2, stamp); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("empty slot: err = %v", err)
	}
}

func seedEntryCodeApartment(t *testing.T, pool *pgxpool.Pool, apt int64) {
	t.Helper()
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO legal_entity (id, name, created_at) VALUES ($1, 'test', '2026-01-01') ON CONFLICT DO NOTHING`, apt); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO apartment (id, legal_entity_id, internal_name, active, created_at) VALUES ($1, $1, 'Test', 1, '2026-01-01')`, apt); err != nil {
		t.Fatal(err)
	}
}