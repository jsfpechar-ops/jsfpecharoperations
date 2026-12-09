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
	// Expect 3 welcomes (res1, res2, res3) + 1 reminder (res1 only) + 1 access_ready (res3, registration complete, no door code) = 5 total!
	if sent != 5 || len(sender.sent) != 5 {
		t.Fatalf("sent = %d (calls=%d), want 5", sent, len(sender.sent))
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
	if err != nil || sent2 != 0 || failed2 != 0 || len(sender.sent) != 5 {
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
