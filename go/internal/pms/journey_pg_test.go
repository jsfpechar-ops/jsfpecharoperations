package pms

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeBookingSender struct {
	mu    sync.Mutex
	sent  []struct{ bookingID, body string }
	err   error
	nextN int
}

func (f *fakeBookingSender) SendBookingMessageWithID(_ context.Context, bookingID, body string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return "", f.err
	}
	f.nextN++
	f.sent = append(f.sent, struct{ bookingID, body string }{bookingID, body})
	return "chx-j-" + strconv.Itoa(f.nextN), nil
}

func TestJourneyRunnerWelcomeReminderIdempotencyAndGatingPG(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	var ownerID, aptOn, aptOff int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('journey@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Karlin Suite', 1, 'karlin-tok', '111111', '2026-01-01T00:00:00Z') RETURNING id`, ownerID,
	).Scan(&aptOn); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Muted Flat', 1, 'muted-tok', '111111', '2026-01-01T00:00:00Z') RETURNING id`, ownerID,
	).Scan(&aptOff); err != nil {
		t.Fatal(err)
	}

	// aptOn has auto_welcome + auto_reminder enabled; aptOff has both false.
	if _, err := pool.Exec(ctx, `INSERT INTO pms_property_map (
		apartment_id, owner_user_id, provider, external_property_id, external_room_type_id, external_rate_plan_id,
		chat_enabled, auto_welcome_enabled, auto_reminder_enabled, status, created_at, updated_at
	) VALUES
		($1, $3, 'channex', 'ext-on', 'rt1', 'rp1', true, true, true, 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z'),
		($2, $3, 'channex', 'ext-off', 'rt2', 'rp2', true, false, false, 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z')`,
		aptOn, aptOff, ownerID); err != nil {
		t.Fatal(err)
	}

	// Res 1: aptOn, Czech guest arriving tomorrow (incomplete -> gets BOTH welcome & T-24h reminder!).
	// Res 2: aptOn, German guest arriving in 5 days (gets ONLY welcome in EN!).
	// Res 3: aptOn, arriving tomorrow with registration ALREADY complete (gets welcome, NO reminder!).
	// Res 4: aptOff, arriving tomorrow (gated off -> gets ZERO messages!).
	insertRes := func(apt int64, uid, from, to, country, extBk string, completed bool) int64 {
		var rid int64
		var compAt any
		if completed {
			compAt = "2026-12-08T18:00:00Z"
		}
		if err := pool.QueryRow(ctx, `INSERT INTO reservation (
			apartment_id, source, uid, date_from, date_to, declared_guests, registration_completed_at, status, created_at, updated_at
		) VALUES ($1, 'channex', $2, $3, $4, 2, $5, 'active', '2026-12-09T09:00:00Z', '2026-12-09T09:00:00Z') RETURNING id`,
			apt, uid, from, to, compAt).Scan(&rid); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO reservation_external_source (
			reservation_id, owner_user_id, provider, external_booking_id, ota_name, guest_country_iso, created_at, updated_at
		) VALUES ($1, $2, 'channex', $3, 'Airbnb', $4, '2026-12-09T09:00:00Z', '2026-12-09T09:00:00Z')`,
			rid, ownerID, extBk, country); err != nil {
			t.Fatal(err)
		}
		return rid
	}

	res1 := insertRes(aptOn, "bk-1", "2026-12-10", "2026-12-13", "CZ", "ext-bk-1", false)
	res2 := insertRes(aptOn, "bk-2", "2026-12-14", "2026-12-16", "DE", "ext-bk-2", false)
	res3 := insertRes(aptOn, "bk-3", "2026-12-10", "2026-12-12", "US", "ext-bk-3", true)
	_ = insertRes(aptOff, "bk-4", "2026-12-10", "2026-12-12", "CZ", "ext-bk-4", false)

	sender := &fakeBookingSender{}
	runner := &JourneyRunner{
		Pool:         pool,
		Sender:       sender,
		ProviderName: "channex",
		PublicBase:   "https://ubyhost.com",
		Now:          func() time.Time { return now },
	}

	sent, failed, err := runner.ProcessPendingJourneys(ctx)
	if err != nil || failed != 0 {
		t.Fatalf("first sweep: sent=%d failed=%d err=%v", sent, failed, err)
	}
	// Expect 3 welcomes (res1, res2, res3) + 1 reminder (res1 only) = 4 total. Expanded stages are off by default.
	if sent != 4 || len(sender.sent) != 4 {
		t.Fatalf("sent = %d (calls=%d), want 4", sent, len(sender.sent))
	}

	// Verify Czech localization + permanent check-in URL on res1, English on res2, zero on ext-bk-4.
	var sawCZWelcome, sawENWelcome, sawCZReminder bool
	for _, m := range sender.sent {
		if m.bookingID == "ext-bk-4" {
			t.Fatal("sent message to property with auto_welcome_enabled=false")
		}
		if m.bookingID == "ext-bk-1" && strings.Contains(m.body, "Dobrý den, děkujeme") && strings.Contains(m.body, "https://ubyhost.com/l/karlin-tok/"+strconv.FormatInt(res1, 10)) {
			sawCZWelcome = true
		}
		if m.bookingID == "ext-bk-1" && strings.Contains(m.body, "zítřejší příjezd") {
			sawCZReminder = true
		}
		if m.bookingID == "ext-bk-2" && strings.Contains(m.body, "Hello, thank you for booking Karlin Suite") && strings.Contains(m.body, "https://ubyhost.com/l/karlin-tok/"+strconv.FormatInt(res2, 10)) {
			sawENWelcome = true
		}
		if m.bookingID == "ext-bk-3" && strings.Contains(m.body, "tomorrow") {
			t.Fatal("sent T-24h reminder to stay whose registration was already complete")
		}
	}
	if !sawCZWelcome || !sawENWelcome || !sawCZReminder {
		t.Fatalf("missing expected messages: czW=%v enW=%v czR=%v (sent=%+v)", sawCZWelcome, sawENWelcome, sawCZReminder, sender.sent)
	}
	_ = res3

	// Second sweep MUST send ZERO duplicates!
	sent2, failed2, err := runner.ProcessPendingJourneys(ctx)
	if err != nil || sent2 != 0 || failed2 != 0 || len(sender.sent) != 4 {
		t.Fatalf("second sweep duplicated sends: sent=%d failed=%d total=%d err=%v", sent2, failed2, len(sender.sent), err)
	}

	// Ambiguous provider failure on a new booking marks unknown_outcome and NEVER retries.
	res5 := insertRes(aptOn, "bk-5", "2026-12-15", "2026-12-17", "GB", "ext-bk-5", false)
	sender.err = errors.Join(ErrUpstream, errors.New("network reset"))
	sent3, failed3, err := runner.ProcessPendingJourneys(ctx)
	if err != nil || sent3 != 0 || failed3 != 1 {
		t.Fatalf("ambiguous failure sweep: sent=%d failed=%d err=%v", sent3, failed3, err)
	}
	var st string
	if err := pool.QueryRow(ctx, `SELECT state FROM pms_journey_message WHERE reservation_id = $1 AND kind = 'welcome'`, res5).Scan(&st); err != nil {
		t.Fatal(err)
	}
	if st != "unknown_outcome" {
		t.Fatalf("ambiguous journey failure state = %q, want unknown_outcome", st)
	}
	// Even after provider recovers, unknown_outcome row prevents automatic duplicate retry!
	sender.err = nil
	sent4, failed4, _ := runner.ProcessPendingJourneys(ctx)
	if sent4 != 0 || failed4 != 0 {
		t.Fatalf("retried unknown_outcome journey: sent=%d failed=%d", sent4, failed4)
	}
}

func TestJourneyOwnOrPooledSiblingSQLRequiresCanonicalRoomType(t *testing.T) {
	sql := journeyOwnOrPooledSiblingSQL("src.owner_user_id")
	for _, want := range []string{
		"pm.apartment_id = r.apartment_id",
		"pms_space_category",
		"external_property_id",
		"external_room_type_id",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("predicate missing %q", want)
		}
	}
}

func TestJourneyStayWindowsUsePragueLocalDates(t *testing.T) {
	prague := func(y int, m time.Month, d, h, min int) time.Time {
		return time.Date(y, m, d, h, min, 0, 0, pragueLoc)
	}
	cases := []struct {
		name       string
		kind       string
		dateFrom   string
		dateTo     string
		registered bool
		local      time.Time
		want       bool
	}{
		{"checkout 01:00 Prague on checkout day is suppressed", JourneyKindCheckoutMorning, "2026-12-05", "2026-12-10", true, prague(2026, 12, 10, 1, 0), false},
		{"UTC midnight is 01:30 Prague and stays suppressed", JourneyKindCheckoutMorning, "2026-12-05", "2026-12-10", true, time.Date(2026, 12, 10, 0, 30, 0, 0, time.UTC).In(pragueLoc), false},
		{"checkout morning opens at 07:00", JourneyKindCheckoutMorning, "2026-12-05", "2026-12-10", true, prague(2026, 12, 10, 7, 0), true},
		{"checkout morning still open at 10:59", JourneyKindCheckoutMorning, "2026-12-05", "2026-12-10", true, prague(2026, 12, 10, 10, 59), true},
		{"checkout morning closes at 11:00", JourneyKindCheckoutMorning, "2026-12-05", "2026-12-10", true, prague(2026, 12, 10, 11, 0), false},
		{"checkout morning needs checkout day", JourneyKindCheckoutMorning, "2026-12-05", "2026-12-11", true, prague(2026, 12, 10, 8, 0), false},
		{"spring forward 03:30 CEST is before the window", JourneyKindCheckoutMorning, "2026-03-25", "2026-03-29", true, prague(2026, 3, 29, 3, 30), false},
		{"spring forward 07:30 CEST opens the window", JourneyKindCheckoutMorning, "2026-03-25", "2026-03-29", true, prague(2026, 3, 29, 7, 30), true},
		{"fall back 07:00 CET opens the window", JourneyKindCheckoutMorning, "2026-10-20", "2026-10-25", true, prague(2026, 10, 25, 7, 0), true},
		{"late registration at 21:00 on arrival day is access-ready", JourneyKindAccessReady, "2026-12-10", "2026-12-12", true, prague(2026, 12, 10, 21, 0), true},
		{"access-ready closes at checkout time on checkout day", JourneyKindAccessReady, "2026-12-05", "2026-12-10", true, prague(2026, 12, 10, 11, 0), false},
		{"access-ready open before checkout time on checkout day", JourneyKindAccessReady, "2026-12-05", "2026-12-10", true, prague(2026, 12, 10, 10, 30), true},
		{"access-ready needs registration", JourneyKindAccessReady, "2026-12-10", "2026-12-12", false, prague(2026, 12, 10, 9, 0), false},
		{"post-stay pulse fires on the day after checkout", JourneyKindPostStayPulse, "2026-12-05", "2026-12-09", true, prague(2026, 12, 10, 0, 30), true},
	}
	for _, tc := range cases {
		if got := journeyStayWindowOpen(tc.kind, tc.dateFrom, tc.dateTo, tc.registered, tc.local); got != tc.want {
			t.Errorf("%s: journeyStayWindowOpen = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestTitleOnlyCategoryDoesNotInheritSiblingJourneyPG: calendar grouping
// categories have no canonical Channex room type. A muted listing in that group
// must not inherit a sibling's auto-welcome settings.
func TestTitleOnlyCategoryDoesNotInheritSiblingJourneyPG(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	nowStr := now.Format(time.RFC3339)

	var ownerID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('journey-group@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	store := &PGStore{Pool: pool}
	catID, err := store.CreateSpaceCategory(ctx, SpaceCategory{
		OwnerUserID: ownerID, Title: "Old Town", CreatedAt: nowStr, UpdatedAt: nowStr,
	})
	if err != nil {
		t.Fatal(err)
	}

	insertApt := func(name, token string) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx,
			`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at, space_category_id)
			 VALUES ($1, $2, 1, $3, '111111', '2026-01-01T00:00:00Z', $4) RETURNING id`,
			ownerID, name, token, catID,
		).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	aptOn := insertApt("Karlin Suite", "karlin-group")
	aptOff := insertApt("Muted Flat", "muted-group")

	if _, err := pool.Exec(ctx, `INSERT INTO pms_property_map (
		apartment_id, owner_user_id, provider, external_property_id, external_room_type_id, external_rate_plan_id,
		chat_enabled, auto_welcome_enabled, auto_reminder_enabled, status, created_at, updated_at
	) VALUES
		($1, $3, 'channex', 'ext-on', 'rt-on', 'rp-on', true, true, true, 'active', $4, $4),
		($2, $3, 'channex', 'ext-off', 'rt-off', 'rp-off', true, false, false, 'active', $4, $4)`,
		aptOn, aptOff, ownerID, nowStr); err != nil {
		t.Fatal(err)
	}

	insertRes := func(apt int64, uid, extBk string) {
		t.Helper()
		var rid int64
		if err := pool.QueryRow(ctx, `INSERT INTO reservation (
			apartment_id, source, uid, date_from, date_to, declared_guests, status, created_at, updated_at
		) VALUES ($1, 'channex', $2, '2026-12-10', '2026-12-13', 2, 'active', $3, $3) RETURNING id`,
			apt, uid, nowStr).Scan(&rid); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO reservation_external_source (
			reservation_id, owner_user_id, provider, external_booking_id, ota_name, guest_country_iso, created_at, updated_at
		) VALUES ($1, $2, 'channex', $3, 'Airbnb', 'CZ', $4, $4)`,
			rid, ownerID, extBk, nowStr); err != nil {
			t.Fatal(err)
		}
	}
	insertRes(aptOn, "bk-group-on", "ext-bk-group-on")
	insertRes(aptOff, "bk-group-off", "ext-bk-group-off")

	sender := &fakeBookingSender{}
	runner := &JourneyRunner{
		Pool:         pool,
		Sender:       sender,
		ProviderName: "channex",
		PublicBase:   "https://ubyhost.com",
		Now:          func() time.Time { return now },
	}
	sent, failed, err := runner.ProcessPendingJourneys(ctx)
	if err != nil || failed != 0 {
		t.Fatalf("sweep: sent=%d failed=%d err=%v", sent, failed, err)
	}
	var sawOn bool
	for _, m := range sender.sent {
		if m.bookingID == "ext-bk-group-off" {
			t.Fatal("title-only grouping inherited sibling auto-welcome onto a muted listing")
		}
		if m.bookingID == "ext-bk-group-on" {
			sawOn = true
		}
	}
	if !sawOn {
		t.Fatalf("wanted welcome for the opted-in listing, sent=%d calls=%v", sent, sender.sent)
	}
}
