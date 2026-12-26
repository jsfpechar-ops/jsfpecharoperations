package apartmententrycode

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func seedEntryCodeApartment(t *testing.T, pool *pgxpool.Pool, apt int64) {
	t.Helper()
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO legal_entity (id, name, created_at) VALUES ($1, 'test', '2026-01-01') ON CONFLICT DO NOTHING`, apt); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO apartment (id, legal_entity_id, internal_name, active, created_at) VALUES ($1, $1, 'RevealTest', 1, '2026-01-01')`, apt); err != nil {
		t.Fatal(err)
	}
}

func TestLoadPlainDecryptsSavedCode(t *testing.T) {
	pool := entryCodeTestPool(t)
	ctx := context.Background()
	const apt = int64(880221)
	seedEntryCodeApartment(t, pool, apt)
	at := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	crypto := stubCrypto{}
	plain := "GATE-42#"
	enc, err := crypto.EncryptField(plain)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO apartment_entry_code (apartment_id, position, code_type, code_enc, created_at, updated_at)
		VALUES ($1, 2, 'gate', $2, $3, $3)`, apt, enc, at.UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	got, err := LoadPlain(ctx, pool, crypto, apt, 2, at)
	if err != nil {
		t.Fatalf("LoadPlain: %v", err)
	}
	if got != plain {
		t.Fatalf("plain = %q, want %q", got, plain)
	}
}

func TestLoadPlainRejectsInvalidPosition(t *testing.T) {
	pool := entryCodeTestPool(t)
	ctx := context.Background()
	at := time.Now()
	crypto := stubCrypto{}
	for _, pos := range []int{0, 4} {
		_, err := LoadPlain(ctx, pool, crypto, 1, pos, at)
		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("position %d: err = %v, want ErrNoRows", pos, err)
		}
	}
}

func TestLoadPlainMissingRow(t *testing.T) {
	pool := entryCodeTestPool(t)
	ctx := context.Background()
	const apt = int64(880222)
	seedEntryCodeApartment(t, pool, apt)
	_, err := LoadPlain(ctx, pool, stubCrypto{}, apt, 1, time.Now())
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("missing row: err = %v, want ErrNoRows", err)
	}
}
