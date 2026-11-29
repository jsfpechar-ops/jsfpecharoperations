package stays

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestStartClaim_ResendDoesNotPromoteUnclaimedOrProvisional(t *testing.T) {
	t.Setenv("UBYHOST_MAIL_BACKEND", "console")
	pool := dbPool(t)
	ctx := context.Background()
	baseNow := time.Date(2026, 6, 15, 14, 0, 0, 0, time.UTC)
	curNow := baseNow
	stamp := isoStamp(baseNow)

	var ownerID, entityID, aptID, resID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at)
		VALUES ('resend-sec-host','x','host',1,1,$1) RETURNING id`, stamp).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO legal_entity (name, seat, owner_user_id, created_at, contact_email, contact_phone)
		VALUES ('Resend Host s.r.o.', 'Prague 1', $1, $2, 'reply@resend-host.test', '+420777111222') RETURNING id`, ownerID, stamp).Scan(&entityID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, legal_entity_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, $2, 'Resend Flat', 1, 'tokresendsec', $3) RETURNING id`, ownerID, entityID, stamp).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, uid, date_from, date_to, status, source, created_at, updated_at)
		VALUES ($1, 'uid-resend-sec', '2026-06-20', '2026-06-22', 'active', 'manual', $2, $2) RETURNING id`, aptID, stamp).Scan(&resID); err != nil {
		t.Fatal(err)
	}

	getenv := func(k string) string {
		switch k {
		case "PUBLIC_BASE_URL":
			return "https://ubyhost.example"
		case "UBYHOST_DATA_KEYS":
			return "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
		case "UBYHOST_DATA_KEY_LEGACY":
			return "off"
		default:
			return os.Getenv(k)
		}
	}
	d := ClaimSeedDeps{Pool: pool, Getenv: getenv, Now: func() time.Time { return curNow }}
	res := SeedReservation{ID: resID, ApartmentID: aptID, Status: "active"}
	// LegalEntityID intentionally nil on first call to verify DB fallback in enqueueClaimMail.
	aptNoEntity := SeedApartment{ID: aptID, OwnerUserID: ownerID, Name: "Resend Flat", PermalinkToken: "tokresendsec"}

	// 1. Unclaimed stay with resend=true must start a PROVISIONAL claim (never promote to claimed)
	// and store declared_guests = partySize.
	ok, code, sec1, err := StartClaim(ctx, d, res, aptNoEntity, "alice@example.test", 3, "en", true)
	if err != nil || !ok || code != "" || sec1 == "" {
		t.Fatalf("unclaimed resend: ok=%v code=%q err=%v", ok, code, err)
	}
	var state, email string
	var until *string
	var declared *int64
	if err := pool.QueryRow(ctx, `SELECT state, email, provisional_until, declared_guests FROM reservation_claim WHERE reservation_id = $1`, resID).
		Scan(&state, &email, &until, &declared); err != nil {
		t.Fatal(err)
	}
	if state != claimStateProvisional {
		t.Fatalf("unclaimed resend promoted state=%q, want %q", state, claimStateProvisional)
	}
	if email != "alice@example.test" || until == nil || *until == "" || declared == nil || *declared != 3 {
		t.Fatalf("unclaimed resend row mismatch: email=%q until=%v declared=%v", email, until, declared)
	}

	// Verify DB fallback populated reply_to and host footer in outbox.
	var payload1 string
	if err := pool.QueryRow(ctx, `SELECT payload FROM email_outbox WHERE idempotency_key = $1`, fmt.Sprintf("claim:%d:v1", resID)).Scan(&payload1); err != nil {
		t.Fatalf("outbox v1: %v", err)
	}
	var parts1 map[string]any
	if err := json.Unmarshal([]byte(payload1), &parts1); err != nil {
		t.Fatal(err)
	}
	if parts1["reply_to"] != "reply@resend-host.test" {
		t.Fatalf("reply_to fallback missing: %v", parts1["reply_to"])
	}
	if !strings.Contains(fmt.Sprint(parts1["text"]), "Resend Host s.r.o.") {
		t.Fatalf("host footer missing from claim email text: %v", parts1["text"])
	}

	// 2. Provisional stay + resend=true with DIFFERENT email within grace window -> rejected "held" (no hijack!).
	curNow = baseNow.Add(15 * time.Second)
	ok, code, _, err = StartClaim(ctx, d, res, aptNoEntity, "attacker@evil.test", 1, "en", true)
	if err != nil || ok || code != "held" {
		t.Fatalf("provisional hijack via resend=true: ok=%v code=%q err=%v; want ok=false code=held", ok, code, err)
	}
	if err := pool.QueryRow(ctx, `SELECT state, email FROM reservation_claim WHERE reservation_id = $1`, resID).Scan(&state, &email); err != nil {
		t.Fatal(err)
	}
	if state != claimStateProvisional || email != "alice@example.test" {
		t.Fatalf("attacker modified row: state=%q email=%q", state, email)
	}

	// 3. Legitimate resend by SAME email on provisional stay after cooldown -> stays provisional,
	// refreshes provisional_until, keeps declared_guests = new partySize (headcount preserved!).
	curNow = baseNow.Add(90 * time.Second)
	aptWithEntity := SeedApartment{ID: aptID, OwnerUserID: ownerID, Name: "Resend Flat", PermalinkToken: "tokresendsec", LegalEntityID: &entityID}
	ok, code, sec2, err := StartClaim(ctx, d, res, aptWithEntity, "alice@example.test", 4, "en", true)
	if err != nil || !ok || code != "" || sec2 == "" {
		t.Fatalf("provisional same-email resend: ok=%v code=%q err=%v", ok, code, err)
	}
	var until2 *string
	if err := pool.QueryRow(ctx, `SELECT state, provisional_until, declared_guests FROM reservation_claim WHERE reservation_id = $1`, resID).
		Scan(&state, &until2, &declared); err != nil {
		t.Fatal(err)
	}
	if state != claimStateProvisional {
		t.Fatalf("provisional resend promoted state=%q, want %q", state, claimStateProvisional)
	}
	if until2 == nil || *until2 <= *until {
		t.Fatalf("provisional_until not refreshed: before=%v after=%v", until, until2)
	}
	if declared == nil || *declared != 4 {
		t.Fatalf("provisional resend lost declared_guests: got %v, want 4", declared)
	}

	// 4. Confirm the provisional link -> becomes claimed and applies declared_guests=4.
	if ok, err := ConfirmClaim(ctx, d, res, sec2); err != nil || !ok {
		t.Fatalf("ConfirmClaim: ok=%v err=%v", ok, err)
	}
	var resDeclared *int64
	if err := pool.QueryRow(ctx, `SELECT declared_guests FROM reservation WHERE id = $1`, resID).Scan(&resDeclared); err != nil {
		t.Fatal(err)
	}
	if resDeclared == nil || *resDeclared != 4 {
		t.Fatalf("reservation.declared_guests=%v, want 4", resDeclared)
	}

	// 5. Claimed stay + resend=true with DIFFERENT email -> rejected "already_claimed".
	curNow = baseNow.Add(5 * time.Minute)
	ok, code, _, err = StartClaim(ctx, d, res, aptWithEntity, "other@example.test", 2, "en", true)
	if err != nil || ok || code != "already_claimed" {
		t.Fatalf("claimed other email resend: ok=%v code=%q err=%v", ok, code, err)
	}

	// 6. Claimed stay + resend=true with SAME email -> stays claimed, declared_guests stays NULL on claim row.
	ok, code, sec3, err := StartClaim(ctx, d, res, aptWithEntity, "alice@example.test", 2, "en", true)
	if err != nil || !ok || code != "" || sec3 == "" {
		t.Fatalf("claimed same email resend: ok=%v code=%q err=%v", ok, code, err)
	}
	if err := pool.QueryRow(ctx, `SELECT state, declared_guests FROM reservation_claim WHERE reservation_id = $1`, resID).
		Scan(&state, &declared); err != nil {
		t.Fatal(err)
	}
	if state != claimStateClaimed || declared != nil {
		t.Fatalf("claimed resend row mismatch: state=%q declared=%v", state, declared)
	}
}
