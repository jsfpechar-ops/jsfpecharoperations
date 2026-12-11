package pms

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const journeyStagesPIN = "PIN-SENTINEL-4711"

type journeyStayFixture struct {
	ExtBookingID string
	OTA          string
	Country      string
	DateFrom     string
	DateTo       string
	RegisteredAt string
	DoorState    string
}

func journeyStagesOwner(t *testing.T, pool *pgxpool.Pool, username, token string) (ownerID, aptID int64) {
	t.Helper()
	ctx := context.Background()
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ($1, 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`, username,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at, ota_expanded_stages_enabled)
		 VALUES ($1, 'Stage Test Flat', 1, $2, '111111', '2026-01-01T00:00:00Z', true) RETURNING id`, ownerID, token,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO pms_property_map (
		apartment_id, owner_user_id, provider, external_property_id, external_room_type_id, external_rate_plan_id,
		chat_enabled, auto_welcome_enabled, auto_reminder_enabled, status, created_at, updated_at
	) VALUES ($1, $2, 'channex', 'ext-stage', 'rt-stage', 'rp-stage', true, true, true, 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z')`,
		aptID, ownerID); err != nil {
		t.Fatal(err)
	}
	return ownerID, aptID
}

func journeyStagesInsertStay(t *testing.T, pool *pgxpool.Pool, ownerID, aptID int64, f journeyStayFixture) int64 {
	t.Helper()
	ctx := context.Background()
	var rid int64
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (
		apartment_id, source, uid, date_from, date_to, declared_guests, status, created_at, updated_at, registration_completed_at
	) VALUES ($1, 'channex', $2, $3, $4, 1, 'active', '2026-12-09T09:00:00Z', '2026-12-09T09:00:00Z', $5) RETURNING id`,
		aptID, f.ExtBookingID, f.DateFrom, f.DateTo, f.RegisteredAt).Scan(&rid); err != nil {
		t.Fatal(err)
	}
	country := f.Country
	if country == "" {
		country = "GB"
	}
	if _, err := pool.Exec(ctx, `INSERT INTO reservation_external_source (
		reservation_id, owner_user_id, provider, external_booking_id, ota_name, guest_country_iso, created_at, updated_at
	) VALUES ($1, $2, 'channex', $3, $4, $5, '2026-12-09T09:00:00Z', '2026-12-09T09:00:00Z')`,
		rid, ownerID, f.ExtBookingID, f.OTA, country); err != nil {
		t.Fatal(err)
	}
	if f.DoorState != "" {
		if _, err := pool.Exec(ctx, `INSERT INTO door_code (
			reservation_id, apartment_id, lock_id, state, pin_enc, created_at, updated_at
		) VALUES ($1, $2, 'lock-stage', $3, $4, '2026-12-09T09:00:00Z', '2026-12-09T09:00:00Z')`,
			rid, aptID, f.DoorState, journeyStagesPIN); err != nil {
			t.Fatal(err)
		}
	}
	return rid
}

func journeyStagesSeedRow(t *testing.T, pool *pgxpool.Pool, ownerID, aptID, reservationID int64, kind, state string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `INSERT INTO pms_journey_message (
		owner_user_id, reservation_id, apartment_id, provider, external_booking_id,
		kind, lang, state, external_message_id, last_error, created_at, sent_at
	) VALUES ($1, $2, $3, 'channex', 'ext-seeded', $4, 'en', $5, '', '', '2026-12-09T09:00:00Z', NULL)`,
		ownerID, reservationID, aptID, kind, state); err != nil {
		t.Fatal(err)
	}
}

func journeyStagesState(t *testing.T, pool *pgxpool.Pool, reservationID int64, kind string) string {
	t.Helper()
	var st string
	err := pool.QueryRow(context.Background(),
		`SELECT state FROM pms_journey_message WHERE reservation_id = $1 AND kind = $2`, reservationID, kind).Scan(&st)
	if errors.Is(err, pgx.ErrNoRows) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func journeyStagesRunner(pool *pgxpool.Pool, sender *fakeBookingSender, now time.Time) *JourneyRunner {
	return &JourneyRunner{
		Pool:           pool,
		Sender:         sender,
		ProviderName:   "channex",
		PublicBase:     "https://ubyhost.com",
		Now:            func() time.Time { return now },
		ExpandedStages: true,
	}
}

func TestJourneyAccessReadyGatedOnRegistrationAndDoorCodePG(t *testing.T) {
	pool := pmsTestPool(t)
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	ownerID, aptID := journeyStagesOwner(t, pool, "access-ready@example.com", "access-tok")
	registered := "2026-12-09T08:00:00Z"

	ready := journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-access-ready", OTA: "Airbnb", DateFrom: "2026-12-10", DateTo: "2026-12-12",
		RegisteredAt: registered, DoorState: "issued",
	})
	noReg := journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-access-no-reg", OTA: "Booking.com", DateFrom: "2026-12-10", DateTo: "2026-12-12",
		RegisteredAt: "", DoorState: "issued",
	})
	pending := journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-access-pending-code", OTA: "Booking.com", DateFrom: "2026-12-10", DateTo: "2026-12-12",
		RegisteredAt: registered, DoorState: "pending",
	})
	noLock := journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-access-no-lock", OTA: "Booking.com", DateFrom: "2026-12-10", DateTo: "2026-12-12",
		RegisteredAt: registered,
	})

	sender := &fakeBookingSender{}
	sent, failed, err := journeyStagesRunner(pool, sender, now).ProcessPendingJourneys(context.Background())
	if err != nil || failed != 0 {
		t.Fatalf("sweep: sent=%d failed=%d err=%v", sent, failed, err)
	}

	if got := journeyStagesState(t, pool, ready, JourneyKindAccessReady); got != "sent" {
		t.Fatalf("registered stay with issued code: access_ready state=%q, want sent", got)
	}
	if got := journeyStagesState(t, pool, noLock, JourneyKindAccessReady); got != "" {
		t.Fatalf("registered stay without a door code row: access_ready state=%q, want none (no default-to-issued)", got)
	}
	if got := journeyStagesState(t, pool, noReg, JourneyKindAccessReady); got != "" {
		t.Fatalf("unregistered stay: access_ready state=%q, want none", got)
	}
	if got := journeyStagesState(t, pool, pending, JourneyKindAccessReady); got != "" {
		t.Fatalf("registered stay with pending code: access_ready state=%q, want none", got)
	}
	var accessEvents int
	if err := pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM stay_event WHERE owner_user_id = $1 AND stage = 'ota_access_ready_sent'`, ownerID).Scan(&accessEvents); err != nil || accessEvents != 1 {
		t.Fatalf("stay_event ota_access_ready_sent count = %d err=%v, want 1", accessEvents, err)
	}

	for _, m := range sender.sent {
		if strings.Contains(m.body, journeyStagesPIN) || strings.Contains(m.body, "111111") {
			t.Fatalf("OTA body for %s leaks a raw PIN: %q", m.bookingID, m.body)
		}
	}
	for _, m := range sender.sent {
		if m.bookingID == "ext-access-ready" && strings.Contains(m.body, "/l/access-tok/") && !strings.Contains(m.body, "arrival") && !strings.Contains(m.body, "příjezd") {
			t.Fatalf("access_ready body missing arrival wording: %q", m.body)
		}
	}
}

func TestJourneyCheckoutAndPostStayEligibleWithoutDoorCodePG(t *testing.T) {
	pool := pmsTestPool(t)
	now := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	ownerID, aptID := journeyStagesOwner(t, pool, "keyless-edges@example.com", "keyless-tok")

	checkoutKeyless := journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-keyless-checkout", OTA: "Booking.com", DateFrom: "2026-12-05", DateTo: "2026-12-09",
	})
	departedKeyless := journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-keyless-departed", OTA: "Booking.com", DateFrom: "2026-12-03", DateTo: "2026-12-08",
	})

	sender := &fakeBookingSender{}
	if _, failed, err := journeyStagesRunner(pool, sender, now).ProcessPendingJourneys(context.Background()); err != nil || failed != 0 {
		t.Fatalf("sweep: failed=%d err=%v", failed, err)
	}
	if got := journeyStagesState(t, pool, checkoutKeyless, JourneyKindCheckoutMorning); got != "sent" {
		t.Fatalf("keyless checkout day: checkout_morning state=%q, want sent", got)
	}
	if got := journeyStagesState(t, pool, departedKeyless, JourneyKindPostStayPulse); got != "sent" {
		t.Fatalf("keyless departed yesterday: post_stay_pulse state=%q, want sent", got)
	}
}

func TestExpandedStagesConsentGatesCandidatesPG(t *testing.T) {
	pool := pmsTestPool(t)
	now := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	ownerID, aptID := journeyStagesOwner(t, pool, "consent-off@example.com", "consent-tok")
	if _, err := pool.Exec(context.Background(), `UPDATE apartment SET ota_expanded_stages_enabled = false WHERE id = $1`, aptID); err != nil {
		t.Fatal(err)
	}
	checkout := journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-consent-checkout", OTA: "Airbnb", DateFrom: "2026-12-05", DateTo: "2026-12-09", DoorState: "issued",
	})
	departed := journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-consent-departed", OTA: "Airbnb", DateFrom: "2026-12-03", DateTo: "2026-12-08", DoorState: "issued",
	})

	sender := &fakeBookingSender{}
	if _, failed, err := journeyStagesRunner(pool, sender, now).ProcessPendingJourneys(context.Background()); err != nil || failed != 0 {
		t.Fatalf("sweep: failed=%d err=%v", failed, err)
	}
	if got := journeyStagesState(t, pool, checkout, JourneyKindCheckoutMorning); got != "" {
		t.Fatalf("consent off: checkout_morning state=%q, want none", got)
	}
	if got := journeyStagesState(t, pool, departed, JourneyKindPostStayPulse); got != "" {
		t.Fatalf("consent off: post_stay_pulse state=%q, want none", got)
	}
}

func TestExpandedSendRevalidationBlocksWithoutSendingPG(t *testing.T) {
	pool := pmsTestPool(t)
	now := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	ownerID, aptID := journeyStagesOwner(t, pool, "send-revalidate@example.com", "revalidate-tok")
	rid := journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-revalidate", OTA: "Airbnb", DateFrom: "2026-12-05", DateTo: "2026-12-09",
	})
	if _, err := pool.Exec(context.Background(), `UPDATE apartment SET ota_expanded_stages_enabled = false WHERE id = $1`, aptID); err != nil {
		t.Fatal(err)
	}

	sender := &fakeBookingSender{}
	c := journeyCandidate{OwnerUserID: ownerID, ReservationID: rid, ApartmentID: aptID, ExternalBookingID: "ext-revalidate", LinkKey: "revalidate-tok"}
	ok, err := journeyStagesRunner(pool, sender, now).sendOne(context.Background(), c, JourneyKindCheckoutMorning, "https://ubyhost.com", now)
	if ok || err != nil {
		t.Fatalf("sendOne ok=%v err=%v, want refused without error", ok, err)
	}
	if got := journeyStagesState(t, pool, rid, JourneyKindCheckoutMorning); got != "blocked" {
		t.Fatalf("refused send: checkout_morning state=%q, want blocked", got)
	}
	if len(sender.sent) != 0 {
		t.Fatalf("sender called %d times for a refused stay, want 0", len(sender.sent))
	}
}

func TestRecoverBlockedDeletesOnlyStaleRowsPG(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	ownerID, aptID := journeyStagesOwner(t, pool, "recover-blocked@example.com", "recover-tok")
	stale := journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-stale-blocked", OTA: "Airbnb", DateFrom: "2026-12-05", DateTo: "2026-12-09",
	})
	fresh := journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-fresh-blocked", OTA: "Airbnb", DateFrom: "2026-12-05", DateTo: "2026-12-09",
	})
	journeyStagesSeedRow(t, pool, ownerID, aptID, stale, JourneyKindCheckoutMorning, "blocked")
	journeyStagesSeedRow(t, pool, ownerID, aptID, fresh, JourneyKindCheckoutMorning, "blocked")
	if _, err := pool.Exec(ctx, `UPDATE pms_journey_message SET created_at = '2026-12-09T11:30:00Z' WHERE reservation_id = $1`, fresh); err != nil {
		t.Fatal(err)
	}

	if err := (&JourneyRunner{Pool: pool}).recoverBlocked(ctx, now); err != nil {
		t.Fatal(err)
	}
	if got := journeyStagesState(t, pool, stale, JourneyKindCheckoutMorning); got != "" {
		t.Fatalf("stale blocked row: state=%q, want deleted", got)
	}
	if got := journeyStagesState(t, pool, fresh, JourneyKindCheckoutMorning); got != "blocked" {
		t.Fatalf("fresh blocked row: state=%q, want blocked", got)
	}
}

func TestJourneyCheckoutMorningAndPostStayPulseGatedByDatePG(t *testing.T) {
	pool := pmsTestPool(t)
	// 08:00 UTC is 09:00 Prague, inside the 07:00-11:00 checkout-morning window.
	now := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	ownerID, aptID := journeyStagesOwner(t, pool, "stay-edges@example.com", "edge-tok")

	checkoutToday := journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-checkout", OTA: "Airbnb", Country: "CZ", DateFrom: "2026-12-05", DateTo: "2026-12-09", DoorState: "issued",
	})
	checkoutTomorrow := journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-not-yet", OTA: "Airbnb", DateFrom: "2026-12-05", DateTo: "2026-12-10", DoorState: "issued",
	})
	departed := journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-departed", OTA: "Booking.com", DateFrom: "2026-12-03", DateTo: "2026-12-08", DoorState: "issued",
	})

	sender := &fakeBookingSender{}
	runner := journeyStagesRunner(pool, sender, now)
	sent, failed, err := runner.ProcessPendingJourneys(context.Background())
	if err != nil || failed != 0 {
		t.Fatalf("sweep: sent=%d failed=%d err=%v", sent, failed, err)
	}

	if got := journeyStagesState(t, pool, checkoutToday, JourneyKindCheckoutMorning); got != "sent" {
		t.Fatalf("checkout day: checkout_morning state=%q, want sent", got)
	}
	if got := journeyStagesState(t, pool, checkoutTomorrow, JourneyKindCheckoutMorning); got != "" {
		t.Fatalf("checkout tomorrow: checkout_morning state=%q, want none", got)
	}
	if got := journeyStagesState(t, pool, departed, JourneyKindPostStayPulse); got != "sent" {
		t.Fatalf("departed yesterday: post_stay_pulse state=%q, want sent", got)
	}
	if got := journeyStagesState(t, pool, checkoutToday, JourneyKindPostStayPulse); got != "" {
		t.Fatalf("checkout today: post_stay_pulse state=%q, want none", got)
	}
	if got := journeyStagesState(t, pool, checkoutTomorrow, JourneyKindPostStayPulse); got != "" {
		t.Fatalf("checkout tomorrow: post_stay_pulse state=%q, want none", got)
	}

	foundCS := false
	for _, m := range sender.sent {
		if m.bookingID == "ext-checkout" && strings.Contains(m.body, "den odjezdu") {
			foundCS = true
		}
		if strings.Contains(m.body, "—") {
			t.Fatalf("stage body has an em dash: %q", m.body)
		}
	}
	if !foundCS {
		t.Fatal("CZ checkout day body did not use the cs checkout template")
	}

	again, _, err := runner.ProcessPendingJourneys(context.Background())
	if err != nil || again != 0 {
		t.Fatalf("second sweep sent=%d err=%v, want 0 (at-most-once)", again, err)
	}

	// Verify 00045 stay_event_stage_check allowed ota_*_sent stages to land in stay_event.
	for _, wantStage := range []string{"ota_checkout_morning_sent", "ota_post_stay_pulse_sent"} {
		var cnt int
		if err := pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM stay_event WHERE owner_user_id = $1 AND stage = $2`, ownerID, wantStage).Scan(&cnt); err != nil || cnt == 0 {
			t.Fatalf("stay_event stage %q count = %d err=%v, want >= 1", wantStage, cnt, err)
		}
	}
}

func TestJourneyExpandedStagesOffByDefaultPG(t *testing.T) {
	pool := pmsTestPool(t)
	now := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	ownerID, aptID := journeyStagesOwner(t, pool, "expanded-off@example.com", "off-tok")
	rid := journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-off-checkout", OTA: "Airbnb", DateFrom: "2026-12-05", DateTo: "2026-12-09",
		RegisteredAt: "2026-12-05T08:00:00Z", DoorState: "issued",
	})

	runner := journeyStagesRunner(pool, &fakeBookingSender{}, now)
	runner.ExpandedStages = false
	if _, failed, err := runner.ProcessPendingJourneys(context.Background()); err != nil || failed != 0 {
		t.Fatalf("sweep failed=%d err=%v", failed, err)
	}
	for _, kind := range []string{JourneyKindAccessReady, JourneyKindCheckoutMorning, JourneyKindPostStayPulse} {
		if got := journeyStagesState(t, pool, rid, kind); got != "" {
			t.Fatalf("%s sent with expanded stages off: state=%q", kind, got)
		}
	}
}

func TestJourneyFailedWelcomeLeavesSameDayReminderEligiblePG(t *testing.T) {
	pool := pmsTestPool(t)
	now := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	ownerID, aptID := journeyStagesOwner(t, pool, "welcome-failed@example.com", "failed-tok")

	refused := journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-wf-refused", OTA: "Airbnb", DateFrom: "2026-12-09", DateTo: "2026-12-11",
	})
	journeyStagesSeedRow(t, pool, ownerID, aptID, refused, JourneyKindWelcome, "failed")
	ambiguous := journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-wf-ambiguous", OTA: "Booking.com", DateFrom: "2026-12-09", DateTo: "2026-12-11",
	})
	journeyStagesSeedRow(t, pool, ownerID, aptID, ambiguous, JourneyKindWelcome, "unknown_outcome")
	delivered := journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-wf-delivered", OTA: "Booking.com", DateFrom: "2026-12-09", DateTo: "2026-12-11",
	})
	journeyStagesSeedRow(t, pool, ownerID, aptID, delivered, JourneyKindWelcome, "sent")

	if !isConfirmedFailure("failed") || isConfirmedDelivered("failed") || !isConfirmedDelivered("sent") {
		t.Fatal("confirmed delivery and failure helpers disagree with the journey states")
	}

	if _, failed, err := journeyStagesRunner(pool, &fakeBookingSender{}, now).ProcessPendingJourneys(context.Background()); err != nil || failed != 0 {
		t.Fatalf("sweep failed=%d err=%v", failed, err)
	}
	if got := journeyStagesState(t, pool, refused, JourneyKindReminder24h); got != "sent" {
		t.Fatalf("definitive welcome failure: reminder state=%q, want sent (fallback eligible)", got)
	}
	if got := journeyStagesState(t, pool, ambiguous, JourneyKindReminder24h); got != "" {
		t.Fatalf("ambiguous welcome: reminder state=%q, want none (at-most-once)", got)
	}
	if got := journeyStagesState(t, pool, delivered, JourneyKindReminder24h); got != "" {
		t.Fatalf("delivered welcome: reminder state=%q, want none", got)
	}
}

func TestJourneyRollbackRelabelsStageRowsWithoutDeletingPG(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	ownerID, aptID := journeyStagesOwner(t, pool, "rollback@example.com", "rollback-tok")
	rid := journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-rollback", OTA: "Airbnb", DateFrom: "2026-12-10", DateTo: "2026-12-12",
	})

	newStages := []string{"ota_welcome_sent", "ota_reminder_sent", "ota_access_ready_sent", "ota_checkout_morning_sent", "ota_post_stay_pulse_sent"}
	for _, stage := range newStages {
		if _, err := pool.Exec(ctx, `INSERT INTO stay_event (
			owner_user_id, apartment_id, reservation_id, stage, actor_type, grant_id, meta_json, occurred_at
		) VALUES ($1, $2, $3, $4, 'system', '', '{}', '2026-12-09T09:00:00Z')`, ownerID, aptID, rid, stage); err != nil {
			t.Fatal(err)
		}
	}
	newKinds := []string{JourneyKindAccessReady, JourneyKindCheckoutMorning, JourneyKindPostStayPulse}
	for _, kind := range newKinds {
		journeyStagesSeedRow(t, pool, ownerID, aptID, rid, kind, "sent")
	}

	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "migrations_pg", "00045_pms_journey_stage_kinds.sql"))
	if err != nil {
		t.Fatal(err)
	}
	const downMarker = "-- +goose Down"
	idx := strings.Index(string(raw), downMarker)
	if idx < 0 {
		t.Fatal("00045 has no Down section")
	}
	if _, err := pool.Exec(ctx, string(raw)[idx+len(downMarker):]); err != nil {
		t.Fatalf("00045 Down failed on seeded rows: %v", err)
	}

	var stayTotal, stayInvited, stayNew int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*), COUNT(*) FILTER (WHERE stage = 'invited'), COUNT(*) FILTER (WHERE stage = ANY($2))
		FROM stay_event WHERE owner_user_id = $1`, ownerID, newStages).Scan(&stayTotal, &stayInvited, &stayNew); err != nil {
		t.Fatal(err)
	}
	if stayTotal != len(newStages) || stayInvited != len(newStages) || stayNew != 0 {
		t.Fatalf("stay_event after Down: total=%d invited=%d expanded-left=%d, want %d/%d/0",
			stayTotal, stayInvited, stayNew, len(newStages), len(newStages))
	}

	var kindRows int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM pms_journey_message WHERE reservation_id = $1`, rid).Scan(&kindRows); err != nil || kindRows != len(newKinds) {
		t.Fatalf("pms_journey_message rows after Down = %d err=%v, want %d preserved", kindRows, err, len(newKinds))
	}
}

func TestJourneyLinkStrippingFallbackOnAirbnbBookingPG(t *testing.T) {
	pool := pmsTestPool(t)
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	ownerID, aptID := journeyStagesOwner(t, pool, "fallback@example.com", "fallback-tok")

	journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-fb-airbnb", OTA: "Airbnb", Country: "CZ", DateFrom: "2026-12-10", DateTo: "2026-12-12",
	})
	journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-fb-booking", OTA: "Booking.com", DateFrom: "2026-12-10", DateTo: "2026-12-12",
	})
	journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-fb-expedia", OTA: "Expedia", DateFrom: "2026-12-10", DateTo: "2026-12-12",
	})

	sender := &fakeBookingSender{}
	if _, failed, err := journeyStagesRunner(pool, sender, now).ProcessPendingJourneys(context.Background()); err != nil || failed != 0 {
		t.Fatalf("sweep failed=%d err=%v", failed, err)
	}

	bodies := map[string]string{}
	for _, m := range sender.sent {
		if m.bookingID == "ext-fb-airbnb" || m.bookingID == "ext-fb-booking" || m.bookingID == "ext-fb-expedia" {
			if _, seen := bodies[m.bookingID]; !seen {
				bodies[m.bookingID] = m.body
			}
		}
	}
	for _, id := range []string{"ext-fb-airbnb", "ext-fb-booking"} {
		body := bodies[id]
		if !strings.Contains(body, "/l/fallback-tok/") {
			t.Fatalf("%s: check-in URL missing from body: %q", id, body)
		}
		if !strings.Contains(body, "odpovězte") && !strings.Contains(body, "reply to this message") {
			t.Fatalf("%s: plain-text link-stripping fallback missing: %q", id, body)
		}
	}
	if strings.Contains(bodies["ext-fb-expedia"], "reply to this message and we will send it") ||
		strings.Contains(bodies["ext-fb-expedia"], "pošleme vám ho znovu") {
		t.Fatalf("non-Airbnb/Booking OTA got the fallback sentence: %q", bodies["ext-fb-expedia"])
	}
}
