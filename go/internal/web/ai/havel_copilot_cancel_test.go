package ai

import (
	"context"
	"testing"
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
		`INSERT INTO email_outbox (idempotency_key, kind, reservation_id, state, created_at, updated_at) VALUES
		 ('claim:havel-cancel-1', 'claim', 101, 'queued', '2026-01-01', '2026-01-01')`,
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
	var outboxState string
	if err := pool.QueryRow(context.Background(),
		`SELECT state FROM email_outbox WHERE reservation_id = 101`).Scan(&outboxState); err != nil {
		t.Fatal(err)
	}
	if outboxState != "failed" {
		t.Fatalf("queued claim mail state = %q, want failed", outboxState)
	}
	var audits int
	if err := pool.QueryRow(context.Background(),
		`SELECT COUNT(*) FROM audit WHERE action = 'havel_cancel_stay' AND detail = 'reservation=101'`).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if audits != 1 {
		t.Fatalf("havel_cancel_stay audit rows = %d, want 1", audits)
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
