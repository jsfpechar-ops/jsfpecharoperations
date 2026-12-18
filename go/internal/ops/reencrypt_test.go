package ops

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/passportphotos"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
)

// reencryptTestKey is a deterministic valid Fernet key for tests.
func reencryptTestKey(b byte) string {
	return base64.URLEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32))
}

// reencryptTestPool is a fresh database with the PostgreSQL migrations
// applied, after the claim_test.go pattern. Skips without
// UBYHOST_TEST_DATABASE_URL.
func reencryptTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	name := fmt.Sprintf("ubyhost_go_ops_%d", time.Now().UnixNano())
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal("admin connect failed")
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		_ = admin.Close(ctx)
		t.Fatal(err)
	}
	_ = admin.Close(ctx)
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), base)
		if err != nil {
			t.Errorf("admin connect for cleanup failed")
			return
		}
		defer c.Close(context.Background())
		if _, err := c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
	})
	cfg, err := pgxpool.ParseConfig(base)
	if err != nil {
		t.Fatal("bad UBYHOST_TEST_DATABASE_URL")
	}
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	applyReencryptMigrations(t, pool)
	return pool
}

func applyReencryptMigrations(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	files, err := filepath.Glob("../../../migrations_pg/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatal("no migrations found")
	}
	sort.Strings(files)
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		up := string(raw)
		if i := strings.Index(up, "-- +goose Up"); i >= 0 {
			up = up[i+len("-- +goose Up"):]
		}
		if i := strings.Index(up, "-- +goose Down"); i >= 0 {
			up = up[:i]
		}
		if _, err := pool.Exec(context.Background(), up); err != nil {
			t.Fatalf("%s: %v", filepath.Base(f), err)
		}
	}
}

func TestRunReencryptDataKeyModeValidation(t *testing.T) {
	ctx := t.Context()
	getenv := func(string) string { return "" }
	var out strings.Builder
	mf, err := secure.NewMultiFernet([]byte(reencryptTestKey(5)))
	if err != nil {
		t.Fatal(err)
	}
	code, err := RunReencryptDataKey(ctx, nil, mf, ReencryptConfig{Check: true, DryRun: true}, getenv, &out)
	if code != 2 || err == nil {
		t.Fatalf("conflicting modes: code=%d err=%v", code, err)
	}
	code, err = RunReencryptDataKey(ctx, nil, mf, ReencryptConfig{Apply: true}, getenv, &out)
	if code != 2 || err == nil || !strings.Contains(err.Error(), "--backup-verified") {
		t.Fatalf("apply without backup-verified: code=%d err=%v", code, err)
	}
	code, err = RunReencryptDataKey(ctx, nil, nil, ReencryptConfig{Check: true}, getenv, &out)
	if code != 1 || err == nil {
		t.Fatalf("nil MultiFernet: code=%d err=%v", code, err)
	}
}

func TestReencryptPhotoFiles(t *testing.T) {
	now := time.Now().UTC()
	mfOld, err := secure.NewMultiFernet([]byte(reencryptTestKey(3)))
	if err != nil {
		t.Fatal(err)
	}
	mfNew, err := secure.NewMultiFernet([]byte(reencryptTestKey(4)))
	if err != nil {
		t.Fatal(err)
	}
	mfBoth, err := secure.NewMultiFernet([]byte(reencryptTestKey(4)), []byte(reencryptTestKey(3)))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	photoDir := passportphotos.PhotosDir(dir)
	if err := os.MkdirAll(photoDir, 0o700); err != nil {
		t.Fatal(err)
	}
	plain := []byte("photo bytes")
	tok, err := mfOld.EncryptBlob(plain)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(photoDir, "42.jpg.enc")
	if err := os.WriteFile(path, tok, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(photoDir, "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	var c reencryptCounts
	if err := processPhotoFiles(photoDir, mfBoth, now, false, &c); err != nil {
		t.Fatal(err)
	}
	if c.scanned != 1 || c.stale != 1 || c.rotated != 0 {
		t.Fatalf("scan counts: %+v", c)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, tok) {
		t.Fatal("scan modified the photo file")
	}

	c = reencryptCounts{}
	if err := processPhotoFiles(photoDir, mfBoth, now, true, &c); err != nil {
		t.Fatal(err)
	}
	if c.scanned != 1 || c.stale != 1 || c.rotated != 1 {
		t.Fatalf("apply counts: %+v", c)
	}
	raw, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pt, err := mfNew.Decrypt(string(raw), 0, now)
	if err != nil || !bytes.Equal(pt, plain) {
		t.Fatal("rotated photo does not decrypt with the new key alone")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("photo mode = %o", info.Mode().Perm())
	}

	c = reencryptCounts{}
	if err := processPhotoFiles(photoDir, mfNew, now, false, &c); err != nil {
		t.Fatal(err)
	}
	if c.stale != 0 {
		t.Fatalf("stale after rotation: %+v", c)
	}

	if err := os.WriteFile(path, []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	c = reencryptCounts{}
	if err := processPhotoFiles(photoDir, mfBoth, now, true, &c); err == nil {
		t.Fatal("expected a decrypt failure for an unreadable token")
	}
}

func TestRunReencryptDataKeyRotation(t *testing.T) {
	pool := reencryptTestPool(t)
	ctx := t.Context()

	oldKey := reencryptTestKey(1)
	newKey := reencryptTestKey(2)
	mfOld, err := secure.NewMultiFernet([]byte(oldKey))
	if err != nil {
		t.Fatal(err)
	}
	mfNew, err := secure.NewMultiFernet([]byte(newKey))
	if err != nil {
		t.Fatal(err)
	}
	mfBoth, err := secure.NewMultiFernet([]byte(newKey), []byte(oldKey))
	if err != nil {
		t.Fatal(err)
	}

	dataDir := t.TempDir()
	env := map[string]string{
		"UBYHOST_DATA_KEYS":       newKey + "," + oldKey,
		"UBYHOST_DATA_KEY_LEGACY": "0",
		"UBYHOST_SECRET_KEY":      strings.Repeat("s", 32),
		"UBYHOST_DATA_DIR":        dataDir,
	}
	getenv := func(k string) string { return env[k] }

	now := time.Now().UTC()
	const ts = "2026-11-01T00:00:00+00:00"

	guestPlain := "DOC-123"
	entryPlain := "1234"
	pdfPlain := []byte("fake pdf bytes")
	inboxPlain := []byte("fake inbox payload")
	webhookSecretPlain := "whsec-plain"
	claimPlain := "claim-plain"
	doorPlain := "door-plain"
	entryCodePlain := "entry-plain"
	photoPlain := []byte("fake jpeg bytes")

	enc := func(s string) string {
		tok, err := mfOld.EncryptString(s)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	encB := func(b []byte) []byte {
		tok, err := mfOld.EncryptBlob(b)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}

	var aptID, resID, guestID int64
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (internal_name, created_at) VALUES ($1, $2) RETURNING id`, "Test flat", ts).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, uid, date_from, date_to, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $5) RETURNING id`, aptID, "uid-reencrypt", "2026-12-01", "2026-12-03", ts).Scan(&resID); err != nil {
		t.Fatal(err)
	}
	guestTok := enc(guestPlain)
	if err := pool.QueryRow(ctx, `INSERT INTO guest (reservation_id, created_at, updated_at, doc_number_enc) VALUES ($1, $2, $2, $3) RETURNING id`, resID, ts, guestTok).Scan(&guestID); err != nil {
		t.Fatal(err)
	}

	entryTok := enc(entryPlain)
	var entryID int64
	if err := pool.QueryRow(ctx, `INSERT INTO apartment_entry_code (apartment_id, position, code_type, code_enc, created_at, updated_at) VALUES ($1, 1, 'building_entrance', $2, $3, $3) RETURNING id`, aptID, entryTok, ts).Scan(&entryID); err != nil {
		t.Fatal(err)
	}

	pdfTok := encB(pdfPlain)
	var filingID int64
	if err := pool.QueryRow(ctx, `INSERT INTO stay_fee_filing (apartment_id, period_key, cadence, rate_czk, liable_days, exempt_days, total_due_czk, total_collected_czk, pdf_enc, created_at) VALUES ($1, $2, 'monthly', 50, 1, 0, 50, 50, $3, $4) RETURNING id`, aptID, "2026-11", pdfTok, ts).Scan(&filingID); err != nil {
		t.Fatal(err)
	}

	inboxTok := encB(inboxPlain)
	var inboxID int64
	if err := pool.QueryRow(ctx, `INSERT INTO guest_inbox (idempotency_key, token_hash, contract_version, received_at, payload_enc) VALUES ($1, $2, 1, $3, $4) RETURNING id`, strings.Repeat("a", 32), strings.Repeat("b", 64), now, inboxTok).Scan(&inboxID); err != nil {
		t.Fatal(err)
	}

	webhookTok := enc(webhookSecretPlain)
	settingsVal, err := json.Marshal([]map[string]string{{"id": "w1", "url": "https://example.test/hook", "secret_enc": webhookTok}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, $2)`, "webhooks_owner_1", string(settingsVal)); err != nil {
		t.Fatal(err)
	}

	payload, err := json.Marshal(map[string]string{
		"claim_secret_enc": enc(claimPlain),
		"door_code_enc":    enc(doorPlain),
		"entry_code_enc_1": enc(entryCodePlain),
		"unrelated_field":  "keep",
	})
	if err != nil {
		t.Fatal(err)
	}
	var outboxID int64
	if err := pool.QueryRow(ctx, `INSERT INTO email_outbox (idempotency_key, kind, to_email, subject, payload, state, created_at, updated_at) VALUES ($1, 'completion', 'a@b.test', 'subj', $2, 'queued', $3, $3) RETURNING id`, "reencrypt-test-0001", string(payload), ts).Scan(&outboxID); err != nil {
		t.Fatal(err)
	}

	photoDir := passportphotos.PhotosDir(dataDir)
	if err := os.MkdirAll(photoDir, 0o700); err != nil {
		t.Fatal(err)
	}
	photoPath := filepath.Join(photoDir, "42.jpg.enc")
	photoTok := encB(photoPlain)
	if err := os.WriteFile(photoPath, photoTok, 0o600); err != nil {
		t.Fatal(err)
	}

	var out strings.Builder

	code, err := RunReencryptDataKey(ctx, pool, mfBoth, ReencryptConfig{Check: true}, getenv, &out)
	if err != nil {
		t.Fatal(err)
	}
	if code != 1 {
		t.Fatalf("check with stale tokens: exit=%d, want 1; out=%q", code, out.String())
	}

	out.Reset()
	code, err = RunReencryptDataKey(ctx, pool, mfBoth, ReencryptConfig{DryRun: true}, getenv, &out)
	if err != nil {
		t.Fatal(err)
	}
	if code != 0 {
		t.Fatalf("dry-run: exit=%d, want 0; out=%q", code, out.String())
	}
	if !strings.Contains(out.String(), "Dry run: nothing was written.") {
		t.Fatalf("dry-run output: %q", out.String())
	}
	var gotTok string
	if err := pool.QueryRow(ctx, `SELECT doc_number_enc FROM guest WHERE id = $1`, guestID).Scan(&gotTok); err != nil {
		t.Fatal(err)
	}
	if gotTok != guestTok {
		t.Fatal("dry-run modified guest.doc_number_enc")
	}
	photoRaw, err := os.ReadFile(photoPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(photoRaw, photoTok) {
		t.Fatal("dry-run modified the photo file")
	}

	out.Reset()
	code, err = RunReencryptDataKey(ctx, pool, mfBoth, ReencryptConfig{Apply: true}, getenv, &out)
	if code != 2 || err == nil || !strings.Contains(err.Error(), "--backup-verified") {
		t.Fatalf("apply without backup-verified: code=%d err=%v", code, err)
	}

	out.Reset()
	code, err = RunReencryptDataKey(ctx, pool, mfBoth, ReencryptConfig{Apply: true, BackupVerified: true}, getenv, &out)
	if err != nil {
		t.Fatal(err)
	}
	if code != 0 {
		t.Fatalf("apply: exit=%d, want 0; out=%q", code, out.String())
	}

	out.Reset()
	code, err = RunReencryptDataKey(ctx, pool, mfNew, ReencryptConfig{Check: true}, getenv, &out)
	if err != nil {
		t.Fatal(err)
	}
	if code != 0 {
		t.Fatalf("check with the new key alone after rotation: exit=%d, want 0; out=%q", code, out.String())
	}

	if err := pool.QueryRow(ctx, `SELECT doc_number_enc FROM guest WHERE id = $1`, guestID).Scan(&gotTok); err != nil {
		t.Fatal(err)
	}
	pt, err := mfNew.DecryptField(gotTok, now)
	if err != nil || pt != guestPlain {
		t.Fatal("guest.doc_number_enc does not decrypt to the seeded value with the new key alone")
	}
	if err := pool.QueryRow(ctx, `SELECT code_enc FROM apartment_entry_code WHERE id = $1`, entryID).Scan(&gotTok); err != nil {
		t.Fatal(err)
	}
	pt, err = mfNew.DecryptField(gotTok, now)
	if err != nil || pt != entryPlain {
		t.Fatal("apartment_entry_code.code_enc does not decrypt to the seeded value with the new key alone")
	}
	var gotRaw []byte
	if err := pool.QueryRow(ctx, `SELECT pdf_enc FROM stay_fee_filing WHERE id = $1`, filingID).Scan(&gotRaw); err != nil {
		t.Fatal(err)
	}
	ptRaw, err := mfNew.Decrypt(string(gotRaw), 0, now)
	if err != nil || !bytes.Equal(ptRaw, pdfPlain) {
		t.Fatal("stay_fee_filing.pdf_enc does not decrypt to the seeded value with the new key alone")
	}
	if err := pool.QueryRow(ctx, `SELECT payload_enc FROM guest_inbox WHERE id = $1`, inboxID).Scan(&gotRaw); err != nil {
		t.Fatal(err)
	}
	ptRaw, err = mfNew.Decrypt(string(gotRaw), 0, now)
	if err != nil || !bytes.Equal(ptRaw, inboxPlain) {
		t.Fatal("guest_inbox.payload_enc does not decrypt to the seeded value with the new key alone")
	}

	var settingsRaw string
	if err := pool.QueryRow(ctx, `SELECT value FROM settings WHERE key = $1`, "webhooks_owner_1").Scan(&settingsRaw); err != nil {
		t.Fatal(err)
	}
	var recs []map[string]string
	if err := json.Unmarshal([]byte(settingsRaw), &recs); err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 {
		t.Fatalf("settings webhook records = %d, want 1", len(recs))
	}
	pt, err = mfNew.DecryptField(recs[0]["secret_enc"], now)
	if err != nil || pt != webhookSecretPlain {
		t.Fatal("settings webhook secret_enc does not decrypt to the seeded value with the new key alone")
	}
	if recs[0]["url"] != "https://example.test/hook" {
		t.Fatal("settings webhook record lost an unrelated field")
	}

	var outboxRaw string
	if err := pool.QueryRow(ctx, `SELECT payload FROM email_outbox WHERE id = $1`, outboxID).Scan(&outboxRaw); err != nil {
		t.Fatal(err)
	}
	var obPayload map[string]string
	if err := json.Unmarshal([]byte(outboxRaw), &obPayload); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"claim_secret_enc": claimPlain,
		"door_code_enc":    doorPlain,
		"entry_code_enc_1": entryCodePlain,
	} {
		pt, err = mfNew.DecryptField(obPayload[key], now)
		if err != nil || pt != want {
			t.Fatalf("email_outbox payload key %s does not decrypt to the seeded value with the new key alone", key)
		}
	}
	if obPayload["unrelated_field"] != "keep" {
		t.Fatal("email_outbox payload lost an unrelated field")
	}

	photoRaw, err = os.ReadFile(photoPath)
	if err != nil {
		t.Fatal(err)
	}
	ptRaw, err = mfNew.Decrypt(string(photoRaw), 0, now)
	if err != nil || !bytes.Equal(ptRaw, photoPlain) {
		t.Fatal("photo file does not decrypt to the seeded value with the new key alone")
	}
	info, err := os.Stat(photoPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("photo mode = %o", info.Mode().Perm())
	}
}
