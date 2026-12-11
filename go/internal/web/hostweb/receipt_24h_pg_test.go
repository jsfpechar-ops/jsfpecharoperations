package hostweb

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func receiptPGPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	name := fmt.Sprintf("ubyhost_go_receipt_%d", time.Now().UnixNano())
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		admin.Close(ctx)
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP DATABASE "+name+" WITH (FORCE)")
		_ = admin.Close(context.Background())
	})
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	files, _ := filepath.Glob(filepath.Join("..", "..", "..", "..", "migrations_pg", "*.sql"))
	if len(files) == 0 {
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
		if _, err := pool.Exec(ctx, up); err != nil {
			t.Fatalf("migration %s: %v", filepath.Base(f), err)
		}
	}
	return pool
}

func TestCountReceipt24hPG(t *testing.T) {
	pool := receiptPGPool(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 14, 0, 0, 0, time.UTC)
	within := now.Add(-2 * time.Hour).Format(time.RFC3339)
	old := now.Add(-30 * time.Hour).Format(time.RFC3339)

	var ownerID, aptID, resID, threadID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('rcpt@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Karlin Flat', 1, 'rcpt-tok', '123456', '2026-01-01T00:00:00Z') RETURNING id`,
		ownerID,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, status, created_at, updated_at)
		 VALUES ($1, 'channex', 'chx-rcpt-1', '2026-12-09', '2026-12-11', 'active', $2, $2) RETURNING id`,
		aptID, within,
	).Scan(&resID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO inbox_thread (owner_user_id, apartment_id, reservation_id, provider, external_thread_id, channel_name, guest_display_name, last_message_at, created_at, updated_at)
		 VALUES ($1, $2, $3, 'channex', 'ext-rcpt', 'Airbnb', 'Anna', $4, $4, $4) RETURNING id`,
		ownerID, aptID, resID, within,
	).Scan(&threadID); err != nil {
		t.Fatal(err)
	}

	// Slice 5B2 (F14): receipts count send_actor='leon_auto' only. Seed 2 recent
	// autopilot replies, 1 recent host-approved reply (must be excluded), and 1 old
	// autopilot reply (outside the 24h window, excluded).
	if _, err := pool.Exec(ctx, `INSERT INTO inbox_message (thread_id, owner_user_id, external_message_id, sender, body, state, send_actor, created_at, sent_at) VALUES
		($1, $2, 'm1', 'leon', 'Reply 1', 'sent', 'leon_auto', $3, $3),
		($1, $2, 'm2', 'leon', 'Reply 2', 'sent', 'leon_auto', $3, $3),
		($1, $2, 'm-host', 'leon', 'Host-approved reply', 'sent', 'host_manual_approve', $3, $3),
		($1, $2, 'm3', 'leon', 'Old reply', 'sent', 'leon_auto', $4, $4)`,
		threadID, ownerID, within, old,
	); err != nil {
		t.Fatal(err)
	}
	// Seed 2 recent accepted filings + 1 old accepted filing.
	if _, err := pool.Exec(ctx, `INSERT INTO stay_event (owner_user_id, apartment_id, reservation_id, stage, actor_type, grant_id, meta_json, occurred_at) VALUES
		($1, $2, $3, 'accepted', 'system', '', '{}', $4),
		($1, $2, $3, 'accepted', 'system', '', '{}', $4),
		($1, $2, $3, 'accepted', 'system', '', '{}', $5)`,
		ownerID, aptID, resID, within, old,
	); err != nil {
		t.Fatal(err)
	}
	// Seed 5 distinct reservations (door_code has UNIQUE reservation_id):
	// 1 live issued PIN, 1 live pending PIN, 1 failed PIN (excluded), 1 revoked PIN (excluded), 1 old PIN (excluded).
	var resIDs [5]int64
	resIDs[0] = resID
	for i := 1; i < 5; i++ {
		if err := pool.QueryRow(ctx,
			`INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, status, created_at, updated_at)
			 VALUES ($1, 'channex', $2, '2026-12-09', '2026-12-11', 'active', $3, $3) RETURNING id`,
			aptID, fmt.Sprintf("chx-rcpt-%d", i+1), within,
		).Scan(&resIDs[i]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO door_code (reservation_id, apartment_id, lock_id, state, issued_at, revoked_at, created_at, updated_at) VALUES
		($1, $6, 'l1', 'issued', $7, NULL, $7, $7),
		($2, $6, 'l1', 'pending', NULL, NULL, $7, $7),
		($3, $6, 'l1', 'failed', NULL, NULL, $7, $7),
		($4, $6, 'l1', 'issued', $7, $7, $7, $7),
		($5, $6, 'l1', 'issued', $8, NULL, $8, $8)`,
		resIDs[0], resIDs[1], resIDs[2], resIDs[3], resIDs[4], aptID, within, old,
	); err != nil {
		t.Fatal(err)
	}

	store := PGUltraTodayStore{Pool: pool}
	// F14: receipts read dispatch-time actor, not today's policy. With Suggest the
	// 2 recorded leon_auto sends already count; the 1 host_manual_approve and the
	// old leon_auto are excluded.
	rcSuggest, err := store.CountReceipt24h(ctx, ownerID, now.Add(-24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if rcSuggest.LeonReplies != 2 || rcSuggest.UbyportAccepted != 2 || rcSuggest.PINsScheduled != 2 {
		t.Fatalf("suggest receipt = %+v, want {2 2 2}", rcSuggest)
	}

	// Flipping to Autopilot must not retroactively change the count (F14 invariant).
	if _, err := pool.Exec(ctx,
		`INSERT INTO leon_autonomy_policy (owner_user_id, apartment_id, mode, updated_at) VALUES ($1, $2, 'autopilot', $3)`,
		ownerID, aptID, within,
	); err != nil {
		t.Fatal(err)
	}
	rcAuto, err := store.CountReceipt24h(ctx, ownerID, now.Add(-24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if rcAuto.LeonReplies != 2 || rcAuto.UbyportAccepted != 2 || rcAuto.PINsScheduled != 2 {
		t.Fatalf("autopilot receipt = %+v, want {2 2 2}", rcAuto)
	}

	// Verify Czech 2-4 vs 5+ pluralization.
	csFew := BuildReceipt24hLine(rcAuto, "cs")
	wantFew := "Vyřízeno za vás (24 h): Leon odpověděl 2 hostům · 2 podání UbyPort přijata · Naplánovány 2 PINy"
	if csFew != wantFew {
		t.Fatalf("cs few = %q, want %q", csFew, wantFew)
	}
	csMany := BuildReceipt24hLine(Receipt24h{UbyportAccepted: 5, PINsScheduled: 5}, "cs")
	wantMany := "Vyřízeno za vás (24 h): 5 podání UbyPort přijato · Naplánováno 5 PINů"
	if csMany != wantMany {
		t.Fatalf("cs many = %q, want %q", csMany, wantMany)
	}
}
