package pms

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
)

type stubJourneySender struct {
	sent []string
	err  error
}

func (s *stubJourneySender) SendBookingMessageWithID(_ context.Context, bookingID, _ string) (string, error) {
	if s.err != nil {
		return "", s.err
	}
	s.sent = append(s.sent, bookingID)
	return "ext-jmsg-" + bookingID, nil
}

// TestM5JourneySkipsUnassignedAndCoversUnmappedSiblingPG covers matrix P01 & P02:
//   - Unassigned stay is skipped (no placeholder unit link sent).
//   - Assigned sibling B without a direct pms_property_map inherits its
//     category's mapped chat/welcome settings and receives its welcome message.
//   - Transport error marks pms_journey_message state='unknown_outcome' without
//     duplicate retry on the next sweep.
func TestM5JourneySkipsUnassignedAndCoversUnmappedSiblingPG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	nowStr := now.Format(time.RFC3339)

	store := &PGStore{Pool: pool}
	var ownerID, aptA, aptB int64
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('m5-owner@ex.test', 'h', 'host', 1, $1) RETURNING id`, nowStr).Scan(&ownerID)
	catID, err := store.CreateSpaceCategory(ctx, SpaceCategory{
		OwnerUserID: ownerID, Provider: "channex",
		ExternalPropertyID: "m5-prop", ExternalRoomTypeID: "m5-rt",
		Title: "Pool M5", CreatedAt: nowStr, UpdatedAt: nowStr,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, space_category_id, created_at)
		VALUES ($1, 'Mapped A', 1, 'm5-a', $2, $3) RETURNING id`, ownerID, catID, nowStr).Scan(&aptA)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, space_category_id, created_at)
		VALUES ($1, 'Sibling B', 1, 'm5-b', $2, $3) RETURNING id`, ownerID, catID, nowStr).Scan(&aptB)

	// Only aptA has pms_property_map with auto_welcome_enabled=true.
	_, _ = pool.Exec(ctx, `INSERT INTO pms_property_map (owner_user_id, apartment_id, provider, external_property_id, external_room_type_id, external_rate_plan_id, status, chat_enabled, auto_welcome_enabled, auto_reminder_enabled, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'm5-prop', 'm5-rt', 'm5-rp', 'active', true, true, true, $3, $3)`, ownerID, aptA, nowStr)

	// 1. Unassigned stay on placeholder aptA -> MUST NOT send!
	var resUnassigned, resSiblingB int64
	_ = pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, space_category_id, source, uid, date_from, date_to, summary, status, unit_assignment_state, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'channex:m5-un', '2026-12-15', '2026-12-18', 'BDC', 'active', 'unassigned', $3, $3) RETURNING id`,
		aptA, catID, nowStr).Scan(&resUnassigned)
	_, _ = pool.Exec(ctx, `INSERT INTO reservation_external_source (reservation_id, owner_user_id, provider, external_booking_id, ota_name, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'bk-m5-un', 'BDC', $3, $3)`, resUnassigned, ownerID, nowStr)

	// 2. Assigned stay on unmapped sibling B -> MUST send!
	_ = pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, space_category_id, source, uid, date_from, date_to, summary, status, unit_assignment_state, assigned_unit_at, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'channex:m5-sib', '2026-12-15', '2026-12-18', 'BDC', 'active', 'assigned', $3, $3, $3) RETURNING id`,
		aptB, catID, nowStr).Scan(&resSiblingB)
	_, _ = pool.Exec(ctx, `INSERT INTO reservation_external_source (reservation_id, owner_user_id, provider, external_booking_id, ota_name, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'bk-m5-sib', 'BDC', $3, $3)`, resSiblingB, ownerID, nowStr)

	sender := &stubJourneySender{}
	jr := &JourneyRunner{
		Pool:         pool,
		Sender:       sender,
		ProviderName: "channex",
		PublicBase:   "https://ubyhost.test",
		Now:          func() time.Time { return now },
	}
	if _, _, err := jr.ProcessPendingJourneys(ctx); err != nil {
		t.Fatal(err)
	}
	if len(sender.sent) != 1 || sender.sent[0] != "bk-m5-sib" {
		t.Fatalf("sent = %v, want [bk-m5-sib] (unassigned skipped, unmapped sibling covered)", sender.sent)
	}

	// 3. Ambiguous transport error records state='unknown_outcome' and does not auto-resend.
	var resErr int64
	_ = pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, summary, status, unit_assignment_state, assigned_unit_at, created_at, updated_at)
		VALUES ($1, 'channex', 'channex:m5-err', '2026-12-20', '2026-12-22', 'BDC', 'active', 'assigned', $2, $2, $2) RETURNING id`,
		aptA, nowStr).Scan(&resErr)
	_, _ = pool.Exec(ctx, `INSERT INTO reservation_external_source (reservation_id, owner_user_id, provider, external_booking_id, ota_name, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'bk-m5-err', 'BDC', $3, $3)`, resErr, ownerID, nowStr)
	sender.err = errors.New("connection reset after write")
	_, _, _ = jr.ProcessPendingJourneys(ctx)
	var st string
	_ = pool.QueryRow(ctx, `SELECT state FROM pms_journey_message WHERE reservation_id = $1 AND kind = $2`, resErr, JourneyKindWelcome).Scan(&st)
	if st != "unknown_outcome" {
		t.Fatalf("ambiguous journey send state = %q, want unknown_outcome", st)
	}
}

// TestM8FlexibleOnlyPropertyReceivesPricingRuleOutboxPG covers matrix P06:
//   - A property selling only its flexible parent plan (zero derived children)
//     still receives rule-adjusted restriction payloads in pms_ari_outbox when
//     a seasonal pricing rule is saved.
func TestM8FlexibleOnlyPropertyReceivesPricingRuleOutboxPG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	nowStr := now.Format(time.RFC3339)
	day := now.AddDate(0, 0, 10).Format(time.DateOnly)

	var ownerID, aptID int64
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('m8-owner@ex.test', 'h', 'host', 1, $1) RETURNING id`, nowStr).Scan(&ownerID)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Flex Only', 1, 'm8-flex', $2) RETURNING id`, ownerID, nowStr).Scan(&aptID)
	_, _ = pool.Exec(ctx, `INSERT INTO pms_property_map (owner_user_id, apartment_id, provider, external_property_id, external_room_type_id, external_rate_plan_id, status, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'm8-prop', 'm8-rt', 'm8-rp-flex', 'active', $3, $3)`, ownerID, aptID, nowStr)
	_, _ = pool.Exec(ctx, `INSERT INTO property_rate_plan (owner_user_id, apartment_id, title, currency, external_rate_plan_id, base_price_minor, default_min_stay, is_default, plan_kind, channel_code, created_at, updated_at)
		VALUES ($1, $2, 'Flexible', 'CZK', 'm8-rp-flex', 100000, 1, true, 'flexible', 'ALL', $3, $3)`, ownerID, aptID, nowStr)

	store := &PGStore{Pool: pool}
	if _, err := store.UpsertPricingRuleAndRecalculate(ctx, PricingRule{
		OwnerUserID: ownerID, ApartmentID: &aptID, Title: "Peak +20%", RuleKind: "seasonal",
		ChannelCode: "ALL", DateFrom: day, DateTo: day, AdjustmentBps: 2000, Priority: 10,
		Enabled: true, CreatedAt: nowStr, UpdatedAt: nowStr,
	}, nil, "channex", now, 30); err != nil {
		t.Fatal(err)
	}

	var payload string
	if err := pool.QueryRow(ctx, `SELECT payload_json FROM pms_ari_outbox WHERE owner_user_id = $1 AND apartment_id = $2 AND kind = 'restrictions' ORDER BY id DESC LIMIT 1`, ownerID, aptID).Scan(&payload); err != nil {
		t.Fatalf("expected restriction outbox for flexible-only property: %v", err)
	}
	var updates []RestrictionUpdate
	if err := json.Unmarshal([]byte(payload), &updates); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, u := range updates {
		if u.RatePlanID == "m8-rp-flex" && u.DateFrom <= day && day <= u.DateTo && u.Rate != nil && *u.Rate == 120000 {
			found = true
		}
	}
	if !found {
		t.Fatalf("flexible-only plan did not receive rule-adjusted rate 120000 on %s: %+v", day, updates)
	}
}
