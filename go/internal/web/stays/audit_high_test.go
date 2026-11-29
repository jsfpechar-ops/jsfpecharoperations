package stays

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

type spyCompletionHooks struct {
	onComplete []int64
	notified   []int64
}

func (s *spyCompletionHooks) OnRegistrationComplete(_ context.Context, resID int64) {
	s.onComplete = append(s.onComplete, resID)
}

func (s *spyCompletionHooks) MaybeNotifyCompletion(_ context.Context, resID, _ int64, _ bool) error {
	s.notified = append(s.notified, resID)
	return nil
}

// TestHostOverrideCompletionStampsImmediately verifies that host-initiated
// RemoveEmptySlotHandler and QuickEditHandler immediately stamp
// registration_completed_at when declared headcount is met (without waiting 12h)
// and fire completion hooks for door-code issuance.
func TestHostOverrideCompletionStampsImmediately(t *testing.T) {
	pool := dbPool(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 1, 16, 0, 0, 0, time.UTC)
	recent := "2026-11-01T15:00:00+00:00" // 1 hour ago, not 12h quiet

	var ownerID, aptID, resID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at)
		VALUES ($1, 'x', 'host', 1, 1, $2) RETURNING id`,
		fmt.Sprintf("host-imm-%d@example.test", time.Now().UnixNano()), recent).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	seedLegalAcceptance(t, pool, ownerID, now)
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, uby_name, permalink_token, active, created_at, automation_mode)
		VALUES ($1, 'Host Imm Flat', 'Host Imm Flat', $2, 1, $3, 'manual') RETURNING id`,
		ownerID, fmt.Sprintf("tokhostimm%d", ownerID), recent).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, uid, status, source, date_from, date_to, declared_guests, created_at, updated_at)
		VALUES ($1, $2, 'active', 'manual', '2026-11-01', '2026-11-03', 2, $3, $3) RETURNING id`,
		aptID, fmt.Sprintf("uid-imm-%d", ownerID), recent).Scan(&resID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO guest (reservation_id, first_name, surname, birth_date, nationality, doc_number,
		res_street, res_city, res_country, purpose, stay_from, stay_to, is_lead, entered_by, signature_png, submit_state, created_at, updated_at)
		VALUES ($1, 'Anna', 'HostGuest', '01011990', 'CZE', 'ID123456', 'Main 1', 'Prague', 'CZE', '10', '2026-11-01', '2026-11-03', 1, 'host', 'imported', 'not_required', $2, $2)`,
		resID, recent); err != nil {
		t.Fatal(err)
	}

	hooks := &spyCompletionHooks{}
	getenv := func(k string) string {
		if k == "UBYHOST_HEADCOUNT_LEAD_LIVE" {
			return "1"
		}
		return createGetenv(k)
	}
	mux := http.NewServeMux()
	RegisterEditPosts(mux, pool, getenv, func() time.Time { return now },
		func(_ string, h http.HandlerFunc) http.Handler { return h }, hooks)

	rec := editCSRFPost(t, mux, now, fmt.Sprintf("/reservations/%d/remove-empty-slot", resID),
		"nonce-host-imm", ownerID, map[string]string{"expected": "2"}, nil)
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), fmt.Sprintf("/reservations/%d", resID)) {
		t.Fatalf("remove-empty-slot status=%d loc=%q body=%q", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}

	var compAt sql.NullString
	if err := pool.QueryRow(ctx, `SELECT registration_completed_at FROM reservation WHERE id = $1`, resID).Scan(&compAt); err != nil {
		t.Fatal(err)
	}
	if !compAt.Valid || compAt.String == "" {
		var ov sql.NullInt64
		_ = pool.QueryRow(ctx, `SELECT expected_guests_override FROM reservation WHERE id = $1`, resID).Scan(&ov)
		t.Fatalf("registration_completed_at was not stamped immediately on host RemoveEmptySlot (loc=%q override=%+v hooks=%+v)",
			rec.Header().Get("Location"), ov, hooks)
	}
	if len(hooks.onComplete) != 1 || hooks.onComplete[0] != resID {
		t.Fatalf("OnRegistrationComplete calls = %v, want [%d]", hooks.onComplete, resID)
	}
	if len(hooks.notified) != 1 || hooks.notified[0] != resID {
		t.Fatalf("MaybeNotifyCompletion calls = %v, want [%d]", hooks.notified, resID)
	}
}

// TestEnqueueClaimMailBlocksDemoStay verifies that enqueueClaimMail never
// inserts into email_outbox for a source='demo' reservation.
func TestEnqueueClaimMailBlocksDemoStay(t *testing.T) {
	pool := dbPool(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 1, 16, 0, 0, 0, time.UTC)
	stamp := isoStamp(now)

	var ownerID, aptID, resID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at)
		VALUES ($1, 'x', 'host', 1, 1, $2) RETURNING id`,
		fmt.Sprintf("demo-claim-%d@example.test", time.Now().UnixNano()), stamp).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, uby_name, permalink_token, active, created_at)
		VALUES ($1, 'Demo Flat', 'Demo Flat', $2, 1, $3) RETURNING id`,
		ownerID, fmt.Sprintf("tokdemomail%d", ownerID), stamp).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, uid, status, source, date_from, date_to, created_at, updated_at)
		VALUES ($1, $2, 'active', 'demo', '2026-11-01', '2026-11-03', $3, $3) RETURNING id`,
		aptID, fmt.Sprintf("uid-demomail-%d", ownerID), stamp).Scan(&resID); err != nil {
		t.Fatal(err)
	}

	d := claimOpsDeps{pool: pool, getenv: createGetenv, now: func() time.Time { return now }}
	err := enqueueClaimMail(ctx, d,
		&claimStay{id: resID, apartmentID: aptID, status: "active"},
		&claimApt{id: aptID, ownerID: ownerID, name: "Demo Flat", permalink: "tokdemomail"},
		"guest@example.test", "en", "secret-token-value", 1, false,
		"https://example.test/l/tok/1/claim#c=CLAIM_SECRET", stamp)
	if err != nil {
		t.Fatalf("enqueueClaimMail(demo) returned error: %v", err)
	}

	var outboxCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM email_outbox WHERE reservation_id = $1`, resID).Scan(&outboxCount); err != nil {
		t.Fatal(err)
	}
	if outboxCount != 0 {
		t.Fatalf("demo stay enqueued %d claim mails, want 0", outboxCount)
	}
}
