package pms

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestICalGuardOverlapsAndDisablePG(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	store := &PGStore{Pool: pool}

	var ownerID, aptID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('ical-guard@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Old Town Flat', 1, 'ot-ical', '123456', '2026-01-01T00:00:00Z') RETURNING id`,
		ownerID,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}

	// Seed an active overlapping iCal stay, a back-to-back non-overlapping iCal stay,
	// a cancelled iCal stay, and an active iCal feed.
	var overlapID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, status, created_at, updated_at)
		 VALUES ($1, 'ical', 'ical-ov-1', '2026-12-10', '2026-12-13', 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z') RETURNING id`,
		aptID,
	).Scan(&overlapID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, status, created_at, updated_at) VALUES
		 ($1, 'ical', 'ical-b2b', '2026-12-13', '2026-12-15', 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z'),
		 ($1, 'ical', 'ical-canc', '2026-12-11', '2026-12-12', 'cancelled', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z')`,
		aptID,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO ical_feed (apartment_id, url, active, created_at)
		 VALUES ($1, 'https://airbnb.example/cal.ics', 1, '2026-12-01T00:00:00Z')`,
		aptID,
	); err != nil {
		t.Fatal(err)
	}

	from := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	got, err := store.FindLegacyICalOverlaps(ctx, aptID, from, to)
	if err != nil {
		t.Fatalf("FindLegacyICalOverlaps: %v", err)
	}
	if len(got) != 1 || got[0] != overlapID {
		t.Fatalf("FindLegacyICalOverlaps = %v, want [%d]", got, overlapID)
	}

	// DisableLegacyICalFeeds refuses when liveSyncConfirmed is false.
	if n, err := store.DisableLegacyICalFeeds(ctx, aptID, false); !errors.Is(err, ErrLiveSyncNotConfirmed) || n != 0 {
		t.Fatalf("DisableLegacyICalFeeds(false) = (%d, %v), want (0, ErrLiveSyncNotConfirmed)", n, err)
	}
	// Once live sync is confirmed, active iCal feeds flip to active=0.
	if n, err := store.DisableLegacyICalFeeds(ctx, aptID, true); err != nil || n != 1 {
		t.Fatalf("DisableLegacyICalFeeds(true) = (%d, %v), want (1, nil)", n, err)
	}
	var activeCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM ical_feed WHERE apartment_id = $1 AND active = 1`, aptID).Scan(&activeCount); err != nil || activeCount != 0 {
		t.Fatalf("active ical_feed count = %d err=%v, want 0", activeCount, err)
	}

	// UpsertFromRevision MUST create the Channex booking (never drop it) AND raise pms_ical_overlap.
	if err := store.UpsertPropertyMap(ctx, PropertyMapRecord{
		ApartmentID: aptID, OwnerUserID: ownerID, Provider: "channex",
		ExternalPropertyID: "chx-prop-ical", ExternalRoomTypeID: "rt-1", ExternalRatePlanID: "rp-1",
		Status: "active",
	}); err != nil {
		t.Fatal(err)
	}
	rev := BookingRevision{
		ID: "rev-ical-overlap-1", BookingID: "bk-ical-overlap-1", PropertyID: "chx-prop-ical",
		Status: "new", OTAName: "Airbnb", ArrivalDate: "2026-12-11", DepartureDate: "2026-12-13",
		InsertedAt: "2026-12-09T10:00:00Z",
	}
	if err := store.UpsertFromRevision(ctx, BookingInput{
		OwnerUserID: ownerID, ApartmentID: aptID, Provider: "channex", Revision: rev,
	}); err != nil {
		t.Fatalf("UpsertFromRevision with iCal overlap: %v", err)
	}
	var chxResCount, excCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM reservation WHERE apartment_id = $1 AND source = 'channex' AND uid = 'channex:bk-ical-overlap-1'`, aptID).Scan(&chxResCount); err != nil || chxResCount != 1 {
		t.Fatalf("channex reservation count = %d err=%v, want 1 (booking must never be dropped)", chxResCount, err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM agent_exception WHERE owner_user_id = $1 AND apartment_id = $2 AND code = 'pms_ical_overlap'`, ownerID, aptID).Scan(&excCount); err != nil || excCount != 1 {
		t.Fatalf("pms_ical_overlap exception count = %d err=%v, want 1", excCount, err)
	}
}

type forbiddenPusher struct{}

func (forbiddenPusher) PushAvailability(context.Context, []AvailabilityUpdate) error {
	return ErrForbidden
}
func (forbiddenPusher) PushRestrictions(context.Context, []RestrictionUpdate) error {
	return ErrForbidden
}

func TestARIWorkerMarksPropertyErrorOnForbiddenPG(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	store := &PGStore{Pool: pool}

	var ownerID, aptID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('ari-401@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Smichov Flat', 1, 'sm-401', '123456', '2026-01-01T00:00:00Z') RETURNING id`,
		ownerID,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertPropertyMap(ctx, PropertyMapRecord{
		ApartmentID: aptID, OwnerUserID: ownerID, Provider: "channex",
		ExternalPropertyID: "chx-prop-401", ExternalRoomTypeID: "rt-401", ExternalRatePlanID: "rp-401",
		Status: "active",
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	if _, err := store.EnqueueARIOutbox(ctx, ARIOutboxItem{
		OwnerUserID: ownerID, ApartmentID: aptID, Kind: ariKindAvail,
		PayloadJSON: `[{"property_id":"chx-prop-401","room_type_id":"rt-401","date_from":"2026-12-10","date_to":"2026-12-10","availability":1}]`,
		AvailableAt: stamp(now),
	}); err != nil {
		t.Fatal(err)
	}

	w := &ARIWorker{
		Queue:      store,
		Pusher:     forbiddenPusher{},
		Exceptions: store,
		Limiter:    NewRateLimiter(100, time.Minute),
		Now:        func() time.Time { return now },
	}
	if err := w.Drain(ctx); err != nil {
		t.Fatalf("Drain: %v", err)
	}

	pm, err := store.GetPropertyMap(ctx, ownerID, aptID, "channex")
	if err != nil {
		t.Fatal(err)
	}
	if pm.Status != "error" {
		t.Fatalf("property map status = %q, want error", pm.Status)
	}
	var outboxState string
	if err := pool.QueryRow(ctx, `SELECT state FROM pms_ari_outbox WHERE apartment_id = $1`, aptID).Scan(&outboxState); err != nil || outboxState != "failed" {
		t.Fatalf("outbox state = %q err=%v, want failed (no retry storm on 401/403)", outboxState, err)
	}
	var excCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM agent_exception WHERE owner_user_id = $1 AND code = 'pms_channel_reconnect'`, ownerID).Scan(&excCount); err != nil || excCount != 1 {
		t.Fatalf("pms_channel_reconnect exception count = %d err=%v, want 1", excCount, err)
	}
}
