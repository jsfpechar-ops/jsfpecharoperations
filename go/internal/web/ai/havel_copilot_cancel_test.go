package ai

import (
	"context"
	"testing"
	"time"
)

func TestHavelCancelStayLocksGuestClaim(t *testing.T) {
	pool := havelTestPool(t)
	havelExec(t, pool,
		`INSERT INTO user_account (id, username, password_hash, role, created_at, email, display_name) VALUES
		 (1, 'host', 'x', 'host', '2026-01-01', 'host@example.test', 'Anna'),
		 (2, 'other', 'x', 'host', '2026-01-01', 'other@example.test', 'Other')`,
		`INSERT INTO apartment (id, owner_user_id, internal_name, active, permalink_token, created_at) VALUES
		 (11, 1, 'Flat A', 1, 'toka', '2026-01-01'),
		 (12, 2, 'Other', 1, 'tokb', '2026-01-01')`,
		`INSERT INTO reservation (id, apartment_id, uid, date_from, date_to, status, source, created_at, updated_at) VALUES
		 (101, 11, 'havel-cancel-1', '2026-12-10', '2026-12-13', 'active', 'manual', '2026-01-01', '2026-01-01'),
		 (102, 12, 'havel-cancel-2', '2026-12-10', '2026-12-13', 'active', 'manual', '2026-01-01', '2026-01-01'),
		 (103, 11, 'havel-cancel-3', '2026-12-14', '2026-12-16', 'active', 'manual', '2026-01-01', '2026-01-01')`,
		`INSERT INTO reservation_claim (reservation_id, state, token_hash, token_version, created_at, updated_at) VALUES
		 (101, 'provisional', 'live-token-hash', 1, '2026-01-01', '2026-01-01'),
		 (102, 'provisional', 'other-token-hash', 1, '2026-01-01', '2026-01-01')`,
	)

	res := executeOneStep(context.Background(), pool, 1, "prop-1", "cancel_stay",
		map[string]any{"reservation_id": int64(101)}, "", "2026-12-01T10:00:00Z")
	if !res.OK {
		t.Fatalf("cancel_stay failed: %+v", res)
	}

	var status, tokenHash, lockedAt string
	err := pool.QueryRow(context.Background(),
		`SELECT r.status, COALESCE(c.token_hash, ''), COALESCE(c.guest_access_locked_at, '')
		 FROM reservation r JOIN reservation_claim c ON c.reservation_id = r.id
		 WHERE r.id = 101`).Scan(&status, &tokenHash, &lockedAt)
	if err != nil {
		t.Fatal(err)
	}
	if status != "cancelled" {
		t.Fatalf("status = %q, want cancelled", status)
	}
	if tokenHash != "" {
		t.Fatalf("token_hash still %q, want cleared", tokenHash)
	}
	if lockedAt == "" {
		t.Fatal("guest_access_locked_at empty after cancel")
	}

	noClaim := executeOneStep(context.Background(), pool, 1, "prop-1", "cancel_stay",
		map[string]any{"reservation_id": int64(103)}, "", "2026-12-01T10:00:00Z")
	if !noClaim.OK {
		t.Fatalf("cancel without claim failed: %+v", noClaim)
	}

	foreign := executeOneStep(context.Background(), pool, 1, "prop-1", "cancel_stay",
		map[string]any{"reservation_id": int64(102)}, "", "2026-12-01T10:00:00Z")
	if foreign.OK {
		t.Fatal("must not cancel another owner's stay")
	}
	var otherHash string
	if err := pool.QueryRow(context.Background(),
		`SELECT COALESCE(token_hash, '') FROM reservation_claim WHERE reservation_id = 102`).Scan(&otherHash); err != nil {
		t.Fatal(err)
	}
	if otherHash != "other-token-hash" {
		t.Fatalf("foreign claim token changed to %q", otherHash)
	}
}

func TestHavelCancelStayFailsQueuedClaimMail(t *testing.T) {
	pool := havelTestPool(t)
	ts := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC).Format(time.RFC3339)
	havelExec(t, pool,
		`INSERT INTO user_account (id, username, password_hash, role, created_at, email, display_name) VALUES
		 (1, 'host', 'x', 'host', '2026-01-01', 'host@example.test', 'Anna')`,
		`INSERT INTO apartment (id, owner_user_id, internal_name, active, permalink_token, created_at) VALUES
		 (11, 1, 'Flat A', 1, 'toka', '2026-01-01')`,
		`INSERT INTO reservation (id, apartment_id, uid, date_from, date_to, status, source, created_at, updated_at) VALUES
		 (101, 11, 'havel-cancel-mail', '2026-12-10', '2026-12-13', 'active', 'manual', '2026-01-01', '2026-01-01')`,
		`INSERT INTO reservation_claim (reservation_id, state, token_hash, token_version, created_at, updated_at) VALUES
		 (101, 'provisional', 'live-token-hash', 1, '2026-01-01', '2026-01-01')`,
		`INSERT INTO email_outbox (idempotency_key, kind, created_at, updated_at, reservation_id, state)
		 VALUES ('claim:101:1', 'claim', '2026-01-01', '2026-01-01', 101, 'queued')`,
	)

	res := executeOneStep(context.Background(), pool, 1, "prop-1", "cancel_stay",
		map[string]any{"reservation_id": int64(101)}, "", ts)
	if !res.OK {
		t.Fatalf("cancel_stay failed: %+v", res)
	}

	var outboxState string
	if err := pool.QueryRow(context.Background(),
		`SELECT state FROM email_outbox WHERE reservation_id = 101`).Scan(&outboxState); err != nil {
		t.Fatal(err)
	}
	if outboxState != "failed" {
		t.Fatalf("queued claim mail state = %q, want failed", outboxState)
	}

	var auditAction, auditDetail string
	err := pool.QueryRow(context.Background(),
		`SELECT action, detail FROM audit WHERE owner_user_id = 1 AND actor = 'havel' ORDER BY at DESC LIMIT 1`).
		Scan(&auditAction, &auditDetail)
	if err != nil {
		t.Fatal(err)
	}
	if auditAction != "havel_cancel_stay" || auditDetail != "reservation=101" {
		t.Fatalf("audit = %q / %q, want havel_cancel_stay / reservation=101", auditAction, auditDetail)
	}
}
