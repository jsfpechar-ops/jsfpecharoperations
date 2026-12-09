package pms

import (
	"context"
	"errors"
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
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Stage Test Flat', 1, $2, '111111', '2026-01-01T00:00:00Z') RETURNING id`, ownerID, token,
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
		Pool:         pool,
		Sender:       sender,
		ProviderName: "channex",
		PublicBase:   "https://ubyhost.com",
		Now:          func() time.Time { return now },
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
	if got := journeyStagesState(t, pool, noLock, JourneyKindAccessReady); got != "sent" {
		t.Fatalf("registered stay without door code: access_ready state=%q, want sent", got)
	}
	if got := journeyStagesState(t, pool, noReg, JourneyKindAccessReady); got != "" {
		t.Fatalf("unregistered stay: access_ready state=%q, want none", got)
	}
	if got := journeyStagesState(t, pool, pending, JourneyKindAccessReady); got != "" {
		t.Fatalf("registered stay with pending code: access_ready state=%q, want none", got)
	}
	var accessEvents int
	if err := pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM stay_event WHERE owner_user_id = $1 AND stage = 'ota_access_ready_sent'`, ownerID).Scan(&accessEvents); err != nil || accessEvents != 2 {
		t.Fatalf("stay_event ota_access_ready_sent count = %d err=%v, want 2", accessEvents, err)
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

func TestJourneyCheckoutMorningAndPostStayPulseGatedByDatePG(t *testing.T) {
	pool := pmsTestPool(t)
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	ownerID, aptID := journeyStagesOwner(t, pool, "stay-edges@example.com", "edge-tok")

	checkoutToday := journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-checkout", OTA: "Airbnb", Country: "CZ", DateFrom: "2026-12-05", DateTo: "2026-12-09",
	})
	checkoutTomorrow := journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-not-yet", OTA: "Airbnb", DateFrom: "2026-12-05", DateTo: "2026-12-10",
	})
	departed := journeyStagesInsertStay(t, pool, ownerID, aptID, journeyStayFixture{
		ExtBookingID: "ext-departed", OTA: "Booking.com", DateFrom: "2026-12-03", DateTo: "2026-12-08",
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
