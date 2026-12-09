package pms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

var m2Seq atomic.Int64

var m2Now = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func m2Owner(t *testing.T, pool *pgxpool.Pool, username string) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ($1, 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`, username).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func m2Apartment(t *testing.T, pool *pgxpool.Pool, owner int64, name string, categoryID *int64) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at, space_category_id)
		 VALUES ($1, $2, 1, $3, '1234', '2026-01-01T00:00:00Z', $4) RETURNING id`,
		owner, name, fmt.Sprintf("m2-tok-%d", m2Seq.Add(1)), categoryID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func m2Map(t *testing.T, pool *pgxpool.Pool, owner, apt int64, extProp, extRoomType, extRate string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `INSERT INTO pms_property_map (apartment_id, owner_user_id, provider,
		external_property_id, external_room_type_id, external_rate_plan_id, created_at, updated_at)
		VALUES ($1, $2, 'channex', $3, $4, $5, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
		apt, owner, extProp, extRoomType, extRate); err != nil {
		t.Fatal(err)
	}
}

func m2Reservation(t *testing.T, pool *pgxpool.Pool, apt int64, from, to, status string) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(), `INSERT INTO reservation (apartment_id, uid, date_from, date_to, status,
		created_at, updated_at) VALUES ($1, $2, $3, $4, $5, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z') RETURNING id`,
		apt, fmt.Sprintf("m2-res-%d", m2Seq.Add(1)), from, to, status).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func m2Guest(t *testing.T, pool *pgxpool.Pool, reservationID int64, submitState string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `INSERT INTO guest (reservation_id, submit_state, created_at, updated_at)
		VALUES ($1, $2, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, reservationID, submitState); err != nil {
		t.Fatal(err)
	}
}

func m2BasePlan(t *testing.T, pool *pgxpool.Pool, owner, apt int64, extRate string) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(), `INSERT INTO property_rate_plan (owner_user_id, apartment_id, title,
		currency, external_rate_plan_id, base_price_minor, default_min_stay, is_default, created_at, updated_at)
		VALUES ($1, $2, 'Base', 'CZK', $3, 10000, 1, true, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z') RETURNING id`,
		owner, apt, extRate).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func m2Block(t *testing.T, pool *pgxpool.Pool, owner, apt, planID int64, day string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `INSERT INTO property_calendar_day (apartment_id, rate_plan_id, owner_user_id,
		day, availability, price_minor, min_stay, max_stay, cta, ctd, stop_sell, updated_at)
		VALUES ($1, $2, $3, $4, 0, 0, 1, 0, false, false, false, '2026-01-01T00:00:00Z')`,
		apt, planID, owner, day); err != nil {
		t.Fatal(err)
	}
}

func m2EffectiveAvailability(t *testing.T, pool *pgxpool.Pool, owner, apt int64, day string) int {
	t.Helper()
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	got, err := ComputeEffectiveAvailabilityForApartmentTx(ctx, tx, owner, apt, day)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func m2LatestOutbox(t *testing.T, pool *pgxpool.Pool, apt int64, kind string) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(), `SELECT payload_json FROM pms_ari_outbox
		WHERE apartment_id = $1 AND kind = $2 ORDER BY id`, apt, kind)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPooledCategoryCapacityAndManualBlocks(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	store := &PGStore{Pool: pool}
	owner := m2Owner(t, pool, "m2-cap@example.com")
	catID, err := store.CreateSpaceCategory(ctx, SpaceCategory{OwnerUserID: owner, ExternalPropertyID: "P-CAP",
		ExternalRoomTypeID: "RT-CAP", Title: "Byt 2+kk", CreatedAt: stamp(m2Now), UpdatedAt: stamp(m2Now)})
	if err != nil {
		t.Fatal(err)
	}
	u1 := m2Apartment(t, pool, owner, "unit-1", &catID)
	u2 := m2Apartment(t, pool, owner, "unit-2", &catID)
	u3 := m2Apartment(t, pool, owner, "unit-3", &catID)
	for _, u := range []int64{u1, u2, u3} {
		m2Map(t, pool, owner, u, fmt.Sprintf("P-CAP-%d", u), "RT-CAP", "RP-CAP")
	}
	m2Reservation(t, pool, u1, "2026-12-10", "2026-12-12", "active")
	m2Reservation(t, pool, u2, "2026-12-10", "2026-12-11", "active")
	m2Reservation(t, pool, u2, "2026-12-11", "2026-12-12", "cancelled")
	m2Block(t, pool, owner, u3, m2BasePlan(t, pool, owner, u3, "RP-U3"), "2026-12-10")

	want := map[string]int{"2026-12-10": 0, "2026-12-11": 2, "2026-12-12": 3}
	for day, w := range want {
		if got := m2EffectiveAvailability(t, pool, owner, u1, day); got != w {
			t.Fatalf("pooled %s: got %d want %d", day, got, w)
		}
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := LockApartmentInventoryTx(ctx, tx, u1); err != nil {
		t.Fatal(err)
	}
	daySet := map[string]struct{}{"2026-12-10": {}, "2026-12-11": {}, "2026-12-12": {}}
	if err := EnqueueEffectiveAvailabilityTx(ctx, tx, owner, u1, "channex", daySet, m2Now); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	payloads := m2LatestOutbox(t, pool, u1, ariKindAvail)
	if len(payloads) != 1 {
		t.Fatalf("want 1 availability outbox row, got %d", len(payloads))
	}
	var pushed []AvailabilityUpdate
	if err := json.Unmarshal([]byte(payloads[0]), &pushed); err != nil {
		t.Fatal(err)
	}
	gotPush := map[string]int{}
	for _, u := range pushed {
		gotPush[u.DateFrom] = u.Availability
	}
	for day, w := range want {
		if gotPush[day] != w {
			t.Fatalf("outbox %s: got %d want %d (payload %s)", day, gotPush[day], w, payloads[0])
		}
	}
	for _, u := range pushed {
		if u.PropertyID != "P-CAP" || u.RoomTypeID != "RT-CAP" {
			t.Fatalf("outbox mapped to wrong room type: %+v", u)
		}
	}

	catSmall, err := store.CreateSpaceCategory(ctx, SpaceCategory{OwnerUserID: owner, ExternalPropertyID: "P-SM",
		ExternalRoomTypeID: "RT-SM", Title: "Studio", CreatedAt: stamp(m2Now), UpdatedAt: stamp(m2Now)})
	if err != nil {
		t.Fatal(err)
	}
	solo := m2Apartment(t, pool, owner, "studio-1", &catSmall)
	m2Reservation(t, pool, solo, "2026-12-10", "2026-12-11", "active")
	m2Reservation(t, pool, solo, "2026-12-10", "2026-12-11", "active")
	if got := m2EffectiveAvailability(t, pool, owner, solo, "2026-12-10"); got != 0 {
		t.Fatalf("overbooked pool must clamp to 0, got %d", got)
	}
}

func TestStandaloneAvailabilityUnchanged(t *testing.T) {
	pool := pmsTestPool(t)
	owner := m2Owner(t, pool, "m2-solo@example.com")
	apt := m2Apartment(t, pool, owner, "standalone", nil)
	m2Map(t, pool, owner, apt, "P-S", "RT-S", "RP-S")
	m2Reservation(t, pool, apt, "2026-12-10", "2026-12-11", "active")
	m2Block(t, pool, owner, apt, m2BasePlan(t, pool, owner, apt, "RP-S"), "2026-12-12")

	cases := map[string]int{"2026-12-10": 0, "2026-12-11": 1, "2026-12-12": 0}
	for day, w := range cases {
		if got := m2EffectiveAvailability(t, pool, owner, apt, day); got != w {
			t.Fatalf("standalone %s: got %d want %d", day, got, w)
		}
	}
}

func TestAssignReservationUnitGuards(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	owner := m2Owner(t, pool, "m2-assign@example.com")
	other := m2Owner(t, pool, "m2-assign-other@example.com")
	src := m2Apartment(t, pool, owner, "src", nil)
	dst := m2Apartment(t, pool, owner, "dst", nil)
	free := m2Apartment(t, pool, owner, "free", nil)
	foreign := m2Apartment(t, pool, other, "foreign", nil)
	for _, a := range []int64{src, dst, free} {
		m2Map(t, pool, owner, a, fmt.Sprintf("P-A-%d", a), "RT-A", "RP-A")
	}
	res := m2Reservation(t, pool, src, "2026-12-10", "2026-12-12", "active")
	m2Reservation(t, pool, dst, "2026-12-11", "2026-12-13", "active")

	if err := AssignReservationUnit(ctx, pool, owner, res, dst, "host@example.com", m2Now); !errors.Is(err, ErrUnitOverlap) {
		t.Fatalf("overlap: got %v", err)
	}
	if err := AssignReservationUnit(ctx, pool, owner, res, foreign, "host@example.com", m2Now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign target: got %v", err)
	}
	if err := AssignReservationUnit(ctx, pool, other, res, free, "host@example.com", m2Now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign reservation: got %v", err)
	}
	if err := AssignReservationUnit(ctx, pool, owner, res, src, "host@example.com", m2Now); err != nil {
		t.Fatalf("same unit must be a no-op: %v", err)
	}

	if err := AssignReservationUnit(ctx, pool, owner, res, free, "host@example.com", m2Now); err != nil {
		t.Fatalf("valid move: %v", err)
	}
	var current int64
	var assignedAt *string
	if err := pool.QueryRow(ctx, `SELECT apartment_id, assigned_unit_at FROM reservation WHERE id = $1`, res).Scan(&current, &assignedAt); err != nil {
		t.Fatal(err)
	}
	if current != free || assignedAt == nil {
		t.Fatalf("move not persisted: apartment=%d assigned_unit_at=%v", current, assignedAt)
	}
	var audits int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM audit WHERE action = 'pms_reservation_unit_assigned'
		AND owner_user_id = $1 AND actor = 'host@example.com'`, owner).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if audits != 1 {
		t.Fatalf("want 1 audit row, got %d", audits)
	}
	for _, a := range []int64{src, free} {
		if n := len(m2LatestOutbox(t, pool, a, ariKindAvail)); n == 0 {
			t.Fatalf("apartment %d was not re-enqueued", a)
		}
	}

	for _, state := range []string{"sent", "accepted"} {
		filed := m2Reservation(t, pool, free, "2026-12-20", "2026-12-22", "active")
		m2Guest(t, pool, filed, state)
		if err := AssignReservationUnit(ctx, pool, owner, filed, src, "host@example.com", m2Now); !errors.Is(err, ErrFiledStayLocked) {
			t.Fatalf("filed (%s) stay: got %v", state, err)
		}
		var still int64
		if err := pool.QueryRow(ctx, `SELECT apartment_id FROM reservation WHERE id = $1`, filed).Scan(&still); err != nil {
			t.Fatal(err)
		}
		if still != free {
			t.Fatalf("filed (%s) stay moved to %d", state, still)
		}
	}
}

func TestDivRoundHalfEven(t *testing.T) {
	cases := []struct{ num, den, want int64 }{
		{5, 2, 2}, {7, 2, 4}, {3, 2, 2}, {-5, 2, -2}, {-7, 2, -4}, {-3, 2, -2}, {333000, 10000, 33}, {-333000, 10000, -33},
	}
	for _, c := range cases {
		if got := divRoundHalfEven(c.num, c.den); got != c.want {
			t.Fatalf("divRoundHalfEven(%d,%d)=%d want %d", c.num, c.den, got, c.want)
		}
	}
	if got := applyBasisPoints(10, 500); got != 10 {
		t.Fatalf("10 +5%% half-even: got %d", got)
	}
	if got := applyBasisPoints(30, 500); got != 32 {
		t.Fatalf("30 +5%%: got %d", got)
	}
}

func TestComputeEffectivePriceMinor(t *testing.T) {
	thu := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	sat := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	sun := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	nonRef := &DerivedRatePlan{Kind: RatePlanKindDerived, OffsetBps: -1000}
	rules := []PricingRule{
		{ID: 1, Enabled: true, ChannelCode: "ALL", DaysOfWeek: "5,6", AdjustmentBps: 1000, Priority: 10},
		{ID: 2, Enabled: true, ChannelCode: "ALL", DateFrom: "2026-12-20", DateTo: "2026-12-31", AdjustmentMinor: 2000, Priority: 20},
		{ID: 3, Enabled: true, ChannelCode: "BDC", AdjustmentBps: 500, Priority: 30},
		{ID: 4, Enabled: false, ChannelCode: "ALL", AdjustmentMinor: 99999, Priority: 40},
	}
	cases := []struct {
		name    string
		base    int64
		plan    *DerivedRatePlan
		day     time.Time
		channel string
		want    int64
	}{
		{"base thursday", 10000, nil, thu, "ALL", 10000},
		{"non-refundable thursday", 10000, nonRef, thu, "ALL", 9000},
		{"non-refundable saturday weekend markup", 10000, nonRef, sat, "ALL", 9900},
		{"weekend markup saturday", 10000, nil, sat, "ALL", 11000},
		{"seasonal inside range", 10000, nil, sun, "ALL", 12000},
		{"seasonal before range", 10000, nil, time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC), "ALL", 10000},
		{"channel markup BDC", 10000, nil, thu, "BDC", 10500},
		{"channel markup ignored for ABB", 10000, nil, thu, "ABB", 10000},
		{"non-refundable rounds 33.3 down", 333, nonRef, thu, "ALL", 300},
		{"clamp at zero", 100, &DerivedRatePlan{OffsetMinor: -500}, thu, "ALL", 0},
	}
	for _, c := range cases {
		if got := ComputeEffectivePriceMinor(c.base, c.plan, rules, c.day, c.channel); got != c.want {
			t.Fatalf("%s: got %d want %d", c.name, got, c.want)
		}
	}
}

func TestDerivedRatePlanPropagationAndCRUD(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	store := &PGStore{Pool: pool}
	owner := m2Owner(t, pool, "m2-rates@example.com")
	other := m2Owner(t, pool, "m2-rates-other@example.com")
	apt := m2Apartment(t, pool, owner, "rates-apt", nil)
	m2Map(t, pool, owner, apt, "P-R", "RT-R", "RP-BASE")
	parent := m2BasePlan(t, pool, owner, apt, "RP-BASE")

	nrID, err := store.CreateDerivedRatePlan(ctx, DerivedRatePlan{OwnerUserID: owner, ApartmentID: apt,
		ParentRatePlanID: parent, Title: "Non-refundable", Currency: "CZK", ExternalRatePlanID: "RP-NR",
		OffsetBps: -1000, CreatedAt: stamp(m2Now), UpdatedAt: stamp(m2Now)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateDerivedRatePlan(ctx, DerivedRatePlan{OwnerUserID: other, ApartmentID: apt,
		ParentRatePlanID: parent, Title: "x", ExternalRatePlanID: "RP-X", CreatedAt: stamp(m2Now), UpdatedAt: stamp(m2Now)}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign parent: got %v", err)
	}
	plans, err := store.ListRatePlans(ctx, owner, apt)
	if err != nil || len(plans) != 2 {
		t.Fatalf("list plans: %d, %v", len(plans), err)
	}
	if plans[1].ID != nrID || plans[1].Kind != RatePlanKindDerived || plans[1].ParentRatePlanID != parent || plans[1].OffsetBps != -1000 {
		t.Fatalf("derived plan round trip: %+v", plans[1])
	}

	ruleID, err := store.UpsertPricingRule(ctx, PricingRule{OwnerUserID: owner, Title: "Weekend", RuleKind: "weekend",
		ChannelCode: "ALL", DaysOfWeek: "5,6", AdjustmentBps: 1000, Priority: 10, Enabled: true,
		CreatedAt: stamp(m2Now), UpdatedAt: stamp(m2Now)})
	if err != nil {
		t.Fatal(err)
	}
	foreignApt := m2Apartment(t, pool, other, "foreign-apt", nil)
	if _, err := store.UpsertPricingRule(ctx, PricingRule{OwnerUserID: owner, ApartmentID: &foreignApt, Title: "x",
		RuleKind: "seasonal", ChannelCode: "ALL", Priority: 1, Enabled: true, CreatedAt: stamp(m2Now), UpdatedAt: stamp(m2Now)}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign apartment rule: got %v", err)
	}
	if _, err := store.UpsertPricingRule(ctx, PricingRule{ID: ruleID, OwnerUserID: owner, Title: "Weekend",
		RuleKind: "weekend", ChannelCode: "ALL", DaysOfWeek: "5,6", AdjustmentBps: 1500, Priority: 10, Enabled: true,
		UpdatedAt: stamp(m2Now)}); err != nil {
		t.Fatal(err)
	}
	rules, err := store.ListPricingRules(ctx, owner)
	if err != nil || len(rules) != 1 || rules[0].AdjustmentBps != 1500 {
		t.Fatalf("rules after update: %+v, %v", rules, err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := LockApartmentInventoryTx(ctx, tx, apt); err != nil {
		t.Fatal(err)
	}
	if err := PropagateDerivedRatePlansTx(ctx, tx, owner, apt, parent, []string{"2026-12-12", "2026-12-10"},
		map[string]int64{"2026-12-10": 10000, "2026-12-12": 10000}, "channex", m2Now); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	prices := map[string]int64{}
	rows, err := pool.Query(ctx, `SELECT day, price_minor FROM property_calendar_day WHERE rate_plan_id = $1`, nrID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var day string
		var price int64
		if err := rows.Scan(&day, &price); err != nil {
			t.Fatal(err)
		}
		prices[day] = price
	}
	rows.Close()
	if prices["2026-12-10"] != 9000 || prices["2026-12-12"] != 10350 {
		t.Fatalf("derived calendar prices: %+v", prices)
	}

	payloads := m2LatestOutbox(t, pool, apt, ariKindRestr)
	if len(payloads) != 1 {
		t.Fatalf("want 1 restrictions outbox row, got %d", len(payloads))
	}
	var pushed []RestrictionUpdate
	if err := json.Unmarshal([]byte(payloads[0]), &pushed); err != nil {
		t.Fatal(err)
	}
	if len(pushed) != 4 {
		t.Fatalf("want 4 compressed restriction entries (2 RP-BASE + 2 RP-NR), got %+v", pushed)
	}
	byPlanDay := map[string]int64{}
	for _, u := range pushed {
		if u.PropertyID != "P-R" || u.Rate == nil {
			t.Fatalf("bad restriction entry: %+v", u)
		}
		byPlanDay[u.RatePlanID+":"+u.DateFrom] = *u.Rate
	}
	if byPlanDay["RP-BASE:2026-12-10"] != 10000 || byPlanDay["RP-BASE:2026-12-12"] != 11500 {
		t.Fatalf("parent RP-BASE restriction rates: %+v", byPlanDay)
	}
	if byPlanDay["RP-NR:2026-12-10"] != 9000 || byPlanDay["RP-NR:2026-12-12"] != 10350 {
		t.Fatalf("derived RP-NR restriction rates: %+v", byPlanDay)
	}

	if err := store.DeletePricingRule(ctx, other, ruleID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-tenant delete: got %v", err)
	}
	if err := store.DeletePricingRule(ctx, owner, ruleID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := store.DeletePricingRule(ctx, owner, ruleID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: got %v", err)
	}

	catID, err := store.CreateSpaceCategory(ctx, SpaceCategory{OwnerUserID: owner, ExternalPropertyID: "P-R",
		ExternalRoomTypeID: "RT-R", Title: "Pool", CreatedAt: stamp(m2Now), UpdatedAt: stamp(m2Now)})
	if err != nil {
		t.Fatal(err)
	}
	cats, err := store.ListSpaceCategories(ctx, owner)
	if err != nil || len(cats) != 1 || cats[0].ID != catID {
		t.Fatalf("list categories: %+v, %v", cats, err)
	}
	otherCat, err := store.CreateSpaceCategory(ctx, SpaceCategory{OwnerUserID: other, ExternalPropertyID: "P-O",
		ExternalRoomTypeID: "RT-O", Title: "Other", CreatedAt: stamp(m2Now), UpdatedAt: stamp(m2Now)})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetApartmentSpaceCategory(ctx, owner, apt, &otherCat); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign category assign: got %v", err)
	}
	if err := store.SetApartmentSpaceCategory(ctx, other, apt, &catID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-tenant apartment assign: got %v", err)
	}
	if err := store.SetApartmentSpaceCategory(ctx, owner, apt, &catID); err != nil {
		t.Fatalf("assign: %v", err)
	}
	var assigned *int64
	if err := pool.QueryRow(ctx, `SELECT space_category_id FROM apartment WHERE id = $1`, apt).Scan(&assigned); err != nil || assigned == nil || *assigned != catID {
		t.Fatalf("category not assigned: %v, %v", assigned, err)
	}
	if err := store.SetApartmentSpaceCategory(ctx, owner, apt, nil); err != nil {
		t.Fatalf("clear category: %v", err)
	}
}
