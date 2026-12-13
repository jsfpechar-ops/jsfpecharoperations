package pms

import (
	"context"
	"testing"
	"time"
)

func TestJourneyRunnerSameDayArrivalCollapsesToSingleWelcomePG(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	var ownerID, aptID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('sameday@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Vinohrady Loft', 1, 'vino-tok', '111111', '2026-01-01T00:00:00Z') RETURNING id`, ownerID,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO pms_property_map (
		apartment_id, owner_user_id, provider, external_property_id, external_room_type_id, external_rate_plan_id,
		chat_enabled, auto_welcome_enabled, auto_reminder_enabled, status, created_at, updated_at
	) VALUES ($1, $2, 'channex', 'ext-sd', 'rt-sd', 'rp-sd', true, true, true, 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z')`,
		aptID, ownerID); err != nil {
		t.Fatal(err)
	}

	insertRes := func(from, to, extBk string) {
		var rid int64
		if err := pool.QueryRow(ctx, `INSERT INTO reservation (
			apartment_id, source, uid, date_from, date_to, declared_guests, status, created_at, updated_at
		) VALUES ($1, 'channex', $2, $3, $4, 1, 'active', '2026-12-09T09:00:00Z', '2026-12-09T09:00:00Z') RETURNING id`,
			aptID, extBk, from, to).Scan(&rid); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO reservation_external_source (
			reservation_id, owner_user_id, provider, external_booking_id, ota_name, guest_country_iso, created_at, updated_at
		) VALUES ($1, $2, 'channex', $3, 'Booking.com', 'CZ', '2026-12-09T09:00:00Z', '2026-12-09T09:00:00Z')`,
			rid, ownerID, extBk); err != nil {
			t.Fatal(err)
		}
	}

	insertRes("2026-12-09", "2026-12-11", "ext-same-day")
	insertRes("2026-12-10", "2026-12-12", "ext-next-day")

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

	counts := map[string]int{}
	for _, m := range sender.sent {
		counts[m.bookingID]++
	}
	if counts["ext-same-day"] != 1 {
		t.Fatalf("same-day arrival got %d messages, want exactly 1 collapsed welcome", counts["ext-same-day"])
	}
	if counts["ext-next-day"] != 2 {
		t.Fatalf("next-day arrival got %d messages, want welcome + T-24h reminder", counts["ext-next-day"])
	}

	again, _, err := runner.ProcessPendingJourneys(ctx)
	if err != nil || again != 0 {
		t.Fatalf("second sweep sent=%d err=%v, want 0 (at-most-once)", again, err)
	}
}
