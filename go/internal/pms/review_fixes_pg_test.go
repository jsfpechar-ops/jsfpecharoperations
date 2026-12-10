package pms

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ubyport"
)

// TestHalfEvenOddBaseTies covers Finding #10: rounding the adjusted total
// half-to-even for positive and negative odd-base tie cases.
func TestHalfEvenOddBaseTies(t *testing.T) {
	day := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		base int64
		bps  int
		want int64
	}{
		{"101 + 50% (151.5 -> 152)", 101, 5000, 152},
		{"101 - 50% (50.5 -> 50)", 101, -5000, 50},
		{"103 + 50% (154.5 -> 154)", 103, 5000, 154},
		{"103 - 50% (51.5 -> 52)", 103, -5000, 52},
		{"105 + 10% (115.5 -> 116)", 105, 1000, 116},
		{"105 - 10% (94.5 -> 94)", 105, -1000, 94},
	}
	for _, tc := range cases {
		got := ComputeEffectivePriceMinor(tc.base, &DerivedRatePlan{OffsetBps: tc.bps}, nil, day, "ALL")
		if got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, got, tc.want)
		}
	}
}

// TestReassignmentCoordinatesWithUbyPortClaimPG covers Finding #4:
// (A) an active ubyport.ClaimSendable blocks AssignReservationUnit with ErrFiledStayLocked,
// (B) a completed AssignReservationUnit bumps reservation.updated_at so a pre-move
//
//	ClaimBuilt payload is rejected by ubyport.ClaimSendable, and
//
// (C) concurrent ClaimSendable and AssignReservationUnit never both succeed.
func TestReassignmentCoordinatesWithUbyPortClaimPG(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

	var ownerID, apt1, apt2 int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('conc-uby@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	for _, dst := range []struct {
		ptr  *int64
		name string
	}{{&apt1, "Unit 1"}, {&apt2, "Unit 2"}} {
		if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
			VALUES ($1, $2, 1, $2, '2026-01-01T00:00:00Z') RETURNING id`, ownerID, dst.name).Scan(dst.ptr); err != nil {
			t.Fatal(err)
		}
	}

	seedStay := func(uid string) (resID, guestID int64, resUpd, guestUpd string) {
		resUpd = "2026-12-09T10:00:00Z"
		guestUpd = "2026-12-09T10:00:00Z"
		if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, status, created_at, updated_at)
			VALUES ($1, 'channex', $2, '2026-12-10', '2026-12-12', 'active', $3, $3) RETURNING id`,
			apt1, uid, resUpd).Scan(&resID); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `INSERT INTO guest (reservation_id, is_lead, nationality, entered_by, stay_from, stay_to, submit_state, submit_attempts, created_at, updated_at)
			VALUES ($1, 1, 'DEU', 'guest', '2026-12-10', '2026-12-12', 'ready', 0, $2, $2) RETURNING id`,
			resID, guestUpd).Scan(&guestID); err != nil {
			t.Fatal(err)
		}
		return
	}

	// Ordering A: ClaimSendable runs first -> AssignReservationUnit MUST fail with ErrFiledStayLocked!
	resA, gA, rUpdA, gUpdA := seedStay("ord-a")
	tokA, keptA, err := ubyport.ClaimSendable(ctx, pool, []ubyport.ClaimPair{{
		GuestID: gA, SubmitState: "ready",
		Built: &ubyport.ClaimBuilt{StayFrom: "2026-12-10", StayTo: "2026-12-12", GuestUpdated: gUpdA, DateFrom: "2026-12-10", DateTo: "2026-12-12", ResUpdated: rUpdA},
	}})
	if err != nil || len(keptA) != 1 {
		t.Fatalf("ClaimSendable A failed: kept=%d err=%v", len(keptA), err)
	}
	if err := AssignReservationUnitWithActor(ctx, pool, ownerID, resA, apt2, ownerID, "host", now); !errors.Is(err, ErrFiledStayLocked) {
		t.Fatalf("AssignReservationUnit while claimed = %v, want ErrFiledStayLocked", err)
	}
	_ = ubyport.ReleaseSendableClaim(ctx, pool, tokA)

	// Ordering B: Payload built BEFORE move -> AssignReservationUnit commits -> ClaimSendable MUST reject stale payload!
	resB, gB, rUpdB, gUpdB := seedStay("ord-b")
	preMoveBuilt := &ubyport.ClaimBuilt{StayFrom: "2026-12-10", StayTo: "2026-12-12", GuestUpdated: gUpdB, DateFrom: "2026-12-10", DateTo: "2026-12-12", ResUpdated: rUpdB}
	if err := AssignReservationUnitWithActor(ctx, pool, ownerID, resB, apt2, ownerID, "host", now); err != nil {
		t.Fatalf("AssignReservationUnit B failed: %v", err)
	}
	_, keptB, err := ubyport.ClaimSendable(ctx, pool, []ubyport.ClaimPair{{GuestID: gB, SubmitState: "ready", Built: preMoveBuilt}})
	if err != nil || len(keptB) != 0 {
		t.Fatalf("ClaimSendable accepted pre-move stale payload: kept=%d err=%v", len(keptB), err)
	}

	// Concurrency C: Run ClaimSendable and AssignReservationUnit concurrently across 10 stays; NEVER both succeed!
	for i := 0; i < 10; i++ {
		resC, gC, rUpdC, gUpdC := seedStay("ord-c-" + string(rune('0'+i)))
		builtC := &ubyport.ClaimBuilt{StayFrom: "2026-12-10", StayTo: "2026-12-12", GuestUpdated: gUpdC, DateFrom: "2026-12-10", DateTo: "2026-12-12", ResUpdated: rUpdC}
		var wg sync.WaitGroup
		var claimKept int
		var claimTok string
		var moveErr error
		start := make(chan struct{})
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			var cerr error
			var kept []ubyport.ClaimPair
			claimTok, kept, cerr = ubyport.ClaimSendable(ctx, pool, []ubyport.ClaimPair{{GuestID: gC, SubmitState: "ready", Built: builtC}})
			if cerr == nil {
				claimKept = len(kept)
			}
		}()
		go func() {
			defer wg.Done()
			<-start
			moveErr = AssignReservationUnitWithActor(ctx, pool, ownerID, resC, apt2, ownerID, "host", now.Add(time.Duration(i)*time.Millisecond))
		}()
		close(start)
		wg.Wait()
		if claimTok != "" {
			_ = ubyport.ReleaseSendableClaim(ctx, pool, claimTok)
		}
		if claimKept == 1 && moveErr == nil {
			t.Fatalf("iteration %d: BOTH ClaimSendable and AssignReservationUnit succeeded concurrently!", i)
		}
		if claimKept == 0 && moveErr != nil {
			t.Fatalf("iteration %d: neither succeeded (moveErr=%v)", i, moveErr)
		}
	}
}

// TestPooledBookingAllocationAndLifecyclePG covers Finding #5: overlapping
// pooled arrivals allocate distinct units, 3rd overlapping booking is held
// explicitly unassigned with an exception, modification reallocates, and
// cancellation restores pooled capacity.
func TestPooledBookingAllocationAndLifecyclePG(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	store := &PGStore{Pool: pool}

	var ownerID, apt1, apt2 int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('pooled@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	catID, err := store.CreateSpaceCategory(ctx, SpaceCategory{
		OwnerUserID: ownerID, Provider: "channex", ExternalPropertyID: "ext-p", ExternalRoomTypeID: "ext-rt",
		Title: "Deluxe Studio", CreatedAt: stamp(now), UpdatedAt: stamp(now),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, dst := range []struct {
		ptr  *int64
		name string
	}{{&apt1, "Studio A"}, {&apt2, "Studio B"}} {
		if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, space_category_id, created_at)
			VALUES ($1, $2, 1, $2, $3, '2026-01-01T00:00:00Z') RETURNING id`, ownerID, dst.name, catID).Scan(dst.ptr); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO pms_property_map (apartment_id, owner_user_id, provider, external_property_id, external_room_type_id, external_rate_plan_id, status, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'ext-p', 'ext-rt', 'ext-rp', 'active', $3, $3)`, apt1, ownerID, stamp(now)); err != nil {
		t.Fatal(err)
	}

	ingestOne := func(revID, bkID, status, arr, dep, inserted string) {
		t.Helper()
		err := store.UpsertFromRevision(ctx, BookingInput{
			OwnerUserID: ownerID, ApartmentID: apt1, Provider: "channex",
			Revision: BookingRevision{
				ID: revID, BookingID: bkID, PropertyID: "ext-p", Status: status,
				OTAName: "Airbnb", ArrivalDate: arr, DepartureDate: dep, InsertedAt: inserted,
				Rooms: []RoomStay{{Occupancy: Occupancy{Adults: 2}}},
			},
		})
		if err != nil {
			t.Fatalf("ingest %s: %v", revID, err)
		}
	}

	// Two overlapping bookings -> MUST land on distinct physical units (apt1 & apt2)!
	ingestOne("r1", "bk1", "new", "2026-12-15", "2026-12-18", "2026-12-09T12:00:00Z")
	ingestOne("r2", "bk2", "new", "2026-12-15", "2026-12-18", "2026-12-09T12:01:00Z")

	var u1, u2 int64
	var st1, st2 string
	_ = pool.QueryRow(ctx, `SELECT apartment_id, unit_assignment_state FROM reservation WHERE uid = 'channex:bk1'`).Scan(&u1, &st1)
	_ = pool.QueryRow(ctx, `SELECT apartment_id, unit_assignment_state FROM reservation WHERE uid = 'channex:bk2'`).Scan(&u2, &st2)
	if u1 == u2 || st1 != "assigned" || st2 != "assigned" {
		t.Fatalf("overlapping pooled bookings collided: bk1=(%d,%s) bk2=(%d,%s)", u1, st1, u2, st2)
	}

	// Third overlapping booking -> MUST be held explicitly unassigned with exception raised!
	ingestOne("r3", "bk3", "new", "2026-12-16", "2026-12-17", "2026-12-09T12:02:00Z")
	var st3 string
	_ = pool.QueryRow(ctx, `SELECT unit_assignment_state FROM reservation WHERE uid = 'channex:bk3'`).Scan(&st3)
	if st3 != "unassigned" {
		t.Fatalf("3rd overlapping booking state = %q, want unassigned", st3)
	}
	var exCount int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM agent_exception WHERE owner_user_id = $1 AND code = 'pms_unit_unassigned'`, ownerID).Scan(&exCount)
	if exCount == 0 {
		t.Fatal("expected pms_unit_unassigned exception for unallocated pooled booking")
	}

	// Cancel bk2 -> pooled availability rises to 1 for 2026-12-15, and modifying bk3 allocates it onto the freed unit!
	ingestOne("r2-c", "bk2", "cancelled", "2026-12-15", "2026-12-18", "2026-12-09T12:05:00Z")
	ingestOne("r3-m", "bk3", "modified", "2026-12-16", "2026-12-18", "2026-12-09T12:06:00Z")
	var u3 int64
	_ = pool.QueryRow(ctx, `SELECT apartment_id, unit_assignment_state FROM reservation WHERE uid = 'channex:bk3'`).Scan(&u3, &st3)
	if st3 != "assigned" || u3 == u1 {
		t.Fatalf("amended bk3 should allocate freed unit %d (not %d), got (%d,%s)", u2, u1, u3, st3)
	}
}

// TestGroupingCategoryIngestStaysOnMappedApartment: a title-only space category
// must not reassign a Channex booking onto a sibling unit. That would file
// UbyPort against the wrong Czech IDUB and issue the wrong door code.
func TestGroupingCategoryIngestStaysOnMappedApartment(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	store := &PGStore{Pool: pool}
	now := time.Now().UTC()

	var ownerID, aptLow, aptMapped int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('group-ingest@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	catID, err := store.CreateSpaceCategory(ctx, SpaceCategory{
		OwnerUserID: ownerID, Title: "Calendar group", CreatedAt: stamp(now), UpdatedAt: stamp(now),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, space_category_id, created_at)
		VALUES ($1, 'Other Unit', 1, 'tok-gi-low', $2, '2026-01-01T00:00:00Z') RETURNING id`, ownerID, catID).Scan(&aptLow); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, space_category_id, created_at)
		VALUES ($1, 'Mapped Unit', 1, 'tok-gi-map', $2, '2026-01-01T00:00:00Z') RETURNING id`, ownerID, catID).Scan(&aptMapped); err != nil {
		t.Fatal(err)
	}
	if aptLow >= aptMapped {
		t.Fatalf("expected lower-id sibling %d < mapped %d so a pooled allocator would pick the sibling", aptLow, aptMapped)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO pms_property_map (apartment_id, owner_user_id, provider, external_property_id, external_room_type_id, external_rate_plan_id, status, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'ext-gi', 'rt-gi', 'rp-gi', 'active', $3, $3)`, aptMapped, ownerID, stamp(now)); err != nil {
		t.Fatal(err)
	}

	if err := store.UpsertFromRevision(ctx, BookingInput{
		OwnerUserID: ownerID, ApartmentID: aptMapped, Provider: "channex",
		Revision: BookingRevision{
			ID: "rev-gi-1", BookingID: "bk-gi-1", PropertyID: "ext-gi", Status: "new",
			OTAName: "Airbnb", ArrivalDate: "2026-12-20", DepartureDate: "2026-12-23",
			InsertedAt: "2026-12-10T12:00:00Z",
			Rooms:      []RoomStay{{Occupancy: Occupancy{Adults: 2}}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var gotApt int64
	var state string
	if err := pool.QueryRow(ctx, `SELECT apartment_id, unit_assignment_state FROM reservation WHERE uid = 'channex:bk-gi-1'`).Scan(&gotApt, &state); err != nil {
		t.Fatal(err)
	}
	if gotApt != aptMapped || state != "assigned" {
		t.Fatalf("grouping ingest assigned stay to apartment %d state %q; want mapped apartment %d assigned (not lower-id sibling %d)", gotApt, state, aptMapped, aptLow)
	}
}

// TestChannelRatePlanOutboundRecalculationPG covers Finding #6: OTA channel
// rules apply to channel-bound rate plans and RecalculatePricingRules enqueues
// updated outbound payloads after create, edit, and delete.
func TestChannelRatePlanOutboundRecalculationPG(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	store := &PGStore{Pool: pool}

	var ownerID, aptID, baseRP int64
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('ota-price@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&ownerID)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Price Flat', 1, 'pf-tok', '2026-01-01T00:00:00Z') RETURNING id`, ownerID).Scan(&aptID)
	_, _ = pool.Exec(ctx, `INSERT INTO pms_property_map (apartment_id, owner_user_id, provider, external_property_id, external_room_type_id, external_rate_plan_id, status, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'ext-p1', 'ext-rt1', 'ext-rp-base', 'active', $3, $3)`, aptID, ownerID, stamp(now))
	_ = pool.QueryRow(ctx, `INSERT INTO property_rate_plan (owner_user_id, apartment_id, title, currency, external_rate_plan_id, base_price_minor, default_min_stay, is_default, plan_kind, created_at, updated_at)
		VALUES ($1, $2, 'Flexible', 'CZK', 'ext-rp-base', 200000, 1, true, 'flexible', $3, $3) RETURNING id`, ownerID, aptID, stamp(now)).Scan(&baseRP)

	// Create a Booking.com derived rate plan (-10% non-refundable, channel=BDC, provider UUID mapped).
	_, err := store.CreateDerivedRatePlan(ctx, DerivedRatePlan{
		OwnerUserID: ownerID, ApartmentID: aptID, ParentRatePlanID: baseRP,
		Kind: RatePlanKindNonRefundable, ChannelCode: "BDC", Title: "BDC Non-Ref",
		Currency: "CZK", ExternalRatePlanID: "ext-rp-bdc", OffsetBps: -1000,
		CreatedAt: stamp(now), UpdatedAt: stamp(now),
	})
	if err != nil {
		t.Fatal(err)
	}

	latestBDCRate := func() int64 {
		t.Helper()
		var payload string
		if err := pool.QueryRow(ctx, `SELECT payload_json FROM pms_ari_outbox WHERE owner_user_id = $1 AND kind = 'restrictions' ORDER BY id DESC LIMIT 1`, ownerID).Scan(&payload); err != nil {
			t.Fatal(err)
		}
		var updates []RestrictionUpdate
		if err := json.Unmarshal([]byte(payload), &updates); err != nil {
			t.Fatal(err)
		}
		for _, u := range updates {
			if u.RatePlanID == "ext-rp-bdc" && u.Rate != nil {
				return *u.Rate
			}
		}
		t.Fatalf("no ext-rp-bdc rate in payload %s", payload)
		return 0
	}

	// 1. After plan creation: 200000 * 0.90 = 180000.
	if err := store.RecalculatePricingRules(ctx, ownerID, &aptID, "channex", now, 3); err != nil {
		t.Fatal(err)
	}
	if got := latestBDCRate(); got != 180000 {
		t.Fatalf("initial BDC rate = %d, want 180000", got)
	}

	// 2. Add BDC +15% channel markup rule -> 180000 * 1.15 = 207000! (ABB rule must NOT affect BDC!)
	ruleID, err := store.UpsertPricingRule(ctx, PricingRule{
		OwnerUserID: ownerID, ApartmentID: &aptID, Title: "BDC Markup", RuleKind: "channel_markup",
		ChannelCode: "BDC", AdjustmentBps: 1500, Priority: 10, Enabled: true, CreatedAt: stamp(now), UpdatedAt: stamp(now),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = store.UpsertPricingRule(ctx, PricingRule{
		OwnerUserID: ownerID, ApartmentID: &aptID, Title: "ABB Markup", RuleKind: "channel_markup",
		ChannelCode: "ABB", AdjustmentBps: 5000, Priority: 10, Enabled: true, CreatedAt: stamp(now), UpdatedAt: stamp(now),
	})
	if err := store.RecalculatePricingRules(ctx, ownerID, &aptID, "channex", now, 3); err != nil {
		t.Fatal(err)
	}
	if got := latestBDCRate(); got != 207000 {
		t.Fatalf("after BDC +15%% rule: got %d, want 207000", got)
	}

	// 3. Edit BDC rule to +20% -> 180000 * 1.20 = 216000!
	_, err = store.UpsertPricingRule(ctx, PricingRule{
		ID: ruleID, OwnerUserID: ownerID, ApartmentID: &aptID, Title: "BDC Markup", RuleKind: "channel_markup",
		ChannelCode: "BDC", AdjustmentBps: 2000, Priority: 10, Enabled: true, UpdatedAt: stamp(now),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RecalculatePricingRules(ctx, ownerID, &aptID, "channex", now, 3); err != nil {
		t.Fatal(err)
	}
	if got := latestBDCRate(); got != 216000 {
		t.Fatalf("after edit to +20%%: got %d, want 216000", got)
	}

	// 4. Delete BDC rule -> reverts to 180000!
	if err := store.DeletePricingRule(ctx, ownerID, ruleID); err != nil {
		t.Fatal(err)
	}
	if err := store.RecalculatePricingRules(ctx, ownerID, &aptID, "channex", now, 3); err != nil {
		t.Fatal(err)
	}
	if got := latestBDCRate(); got != 180000 {
		t.Fatalf("after delete BDC rule: got %d, want 180000", got)
	}
}
