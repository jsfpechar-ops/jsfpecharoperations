package pms

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	RatePlanKindFlexible      = "flexible"
	RatePlanKindNonRefundable = "non_refundable"
	RatePlanKindDerived       = "derived"

	pricingChannelAll = "ALL"
	basisPointsDenom  = 10000
)

type SpaceCategory struct {
	ID                 int64
	OwnerUserID        int64
	Provider           string
	ExternalPropertyID string
	ExternalRoomTypeID string
	Title              string
	CreatedAt          string
	UpdatedAt          string
}

// DerivedRatePlan is one row of property_rate_plan. Base plans have ParentRatePlanID 0.
// Derived plans apply OffsetBps (basis points of the parent price) and then OffsetMinor.
type DerivedRatePlan struct {
	ID                 int64
	OwnerUserID        int64
	ApartmentID        int64
	ParentRatePlanID   int64
	Kind               string
	ChannelCode        string
	Title              string
	Currency           string
	ExternalRatePlanID string
	OffsetBps          int
	OffsetMinor        int64
	CreatedAt          string
	UpdatedAt          string
}

// PricingRule adjusts a price on matching days and channels. ChannelCode "ALL"
// matches every channel. DateFrom and DateTo are inclusive YYYY-MM-DD bounds and
// empty means unbounded. DaysOfWeek is a comma-separated list of time.Weekday
// numbers (0 = Sunday .. 6 = Saturday) and empty means every day. ApartmentID nil
// means the rule applies to every apartment of the owner.
type PricingRule struct {
	ID              int64
	OwnerUserID     int64
	ApartmentID     *int64
	Title           string
	RuleKind        string
	ChannelCode     string
	DateFrom        string
	DateTo          string
	DaysOfWeek      string
	AdjustmentBps   int
	AdjustmentMinor int64
	Priority        int
	Enabled         bool
	CreatedAt       string
	UpdatedAt       string
}

// ComputeEffectivePriceMinor applies, in order, the derived plan offset and then
// every enabled rule that matches day and channelCode, lowest priority first.
// Rules must already be scoped to the apartment. Each step rounds half to even
// in integer minor units and the result is clamped at zero.
func ComputeEffectivePriceMinor(baseMinor int64, plan *DerivedRatePlan, rules []PricingRule, day time.Time, channelCode string) int64 {
	price := baseMinor
	if plan != nil {
		price = applyBasisPoints(price, plan.OffsetBps) + plan.OffsetMinor
	}
	ordered := append([]PricingRule(nil), rules...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Priority != ordered[j].Priority {
			return ordered[i].Priority < ordered[j].Priority
		}
		return ordered[i].ID < ordered[j].ID
	})
	dayStr := day.Format(time.DateOnly)
	for _, rule := range ordered {
		if !rule.Enabled || !pricingRuleMatches(rule, dayStr, day.Weekday(), channelCode) {
			continue
		}
		price = applyBasisPoints(price, rule.AdjustmentBps) + rule.AdjustmentMinor
	}
	if price < 0 {
		return 0
	}
	return price
}

func pricingRuleMatches(rule PricingRule, day string, weekday time.Weekday, channelCode string) bool {
	if rule.ChannelCode != pricingChannelAll && rule.ChannelCode != channelCode {
		return false
	}
	if rule.DateFrom != "" && day < rule.DateFrom {
		return false
	}
	if rule.DateTo != "" && day > rule.DateTo {
		return false
	}
	if rule.DaysOfWeek != "" && !containsWeekday(rule.DaysOfWeek, weekday) {
		return false
	}
	return true
}

func containsWeekday(list string, weekday time.Weekday) bool {
	for _, part := range strings.Split(list, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(part))
		if err == nil && n == int(weekday) {
			return true
		}
	}
	return false
}

// applyBasisPoints rounds the adjusted total (amount * (10000 + bps) / 10000)
// half to even, so odd-base ties such as 101 + 50% (151.5 -> 152) and
// 101 - 50% (50.5 -> 50) round the final total cleanly.
func applyBasisPoints(amount int64, bps int) int64 {
	return divRoundHalfEven(amount*(basisPointsDenom+int64(bps)), basisPointsDenom)
}

func divRoundHalfEven(num, den int64) int64 {
	q := num / den
	r := num % den
	if r == 0 {
		return q
	}
	absR, absDen := r, den
	if absR < 0 {
		absR = -absR
	}
	if absDen < 0 {
		absDen = -absDen
	}
	sign := int64(1)
	if (num < 0) != (den < 0) {
		sign = -1
	}
	twice := 2 * absR
	if twice > absDen || (twice == absDen && q%2 != 0) {
		q += sign
	}
	return q
}

// PropagateDerivedRatePlansTx recomputes every derived child of parentRatePlanID
// for the given dates from basePrices, upserts the child property_calendar_day
// prices, and enqueues one compressed restrictions push for the apartment. Rules
// are evaluated for the "ALL" channel. Caller should hold the apartment inventory
// lock. It no-ops when the apartment has no pms_property_map for provider.
func PropagateDerivedRatePlansTx(ctx context.Context, tx pgx.Tx, ownerID, apartmentID, parentRatePlanID int64, dates []string, basePrices map[string]int64, provider string, now time.Time) error {
	var parentExists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM property_rate_plan
		WHERE id = $1 AND owner_user_id = $2 AND apartment_id = $3)`, parentRatePlanID, ownerID, apartmentID).Scan(&parentExists); err != nil {
		return err
	}
	if !parentExists {
		return ErrNotFound
	}
	var extPropID string
	err := tx.QueryRow(ctx, `SELECT external_property_id FROM pms_property_map
		WHERE owner_user_id = $1 AND apartment_id = $2 AND provider = $3`, ownerID, apartmentID, provider).Scan(&extPropID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && extPropID == "") {
		return nil
	}
	if err != nil {
		return err
	}

	children, err := queryAll(ctx, tx, scanRatePlan, ratePlanSelect+` WHERE owner_user_id = $1 AND apartment_id = $2
		AND parent_rate_plan_id = $3 AND plan_kind IN ('derived', 'non_refundable') ORDER BY id`, ownerID, apartmentID, parentRatePlanID)
	if err != nil {
		return err
	}
	var parentExtID, parentChannel string
	_ = tx.QueryRow(ctx, `SELECT COALESCE(external_rate_plan_id, ''), COALESCE(channel_code, 'ALL')
		FROM property_rate_plan WHERE id = $1 AND owner_user_id = $2`, parentRatePlanID, ownerID).Scan(&parentExtID, &parentChannel)
	if len(children) == 0 && parentExtID == "" {
		return nil
	}
	rules, err := queryAll(ctx, tx, scanPricingRule, pricingRuleSelect+`
		WHERE owner_user_id = $1 AND (apartment_id IS NULL OR apartment_id = $2) AND enabled
		ORDER BY priority, id`, ownerID, apartmentID)
	if err != nil {
		return err
	}

	sortedDates := append([]string(nil), dates...)
	sort.Strings(sortedDates)
	today := now.UTC().Format(time.DateOnly)
	nowStr := stamp(now)
	var updates []RestrictionUpdate
	for _, day := range sortedDates {
		base, ok := basePrices[day]
		if !ok {
			continue
		}
		parsed, err := time.Parse(time.DateOnly, day)
		if err != nil {
			return err
		}
		// Apply matching rules directly to the sellable parent/flexible plan when it
		// has an external_rate_plan_id (without mutating its stored base price).
		if parentExtID != "" && base > 0 {
			pch := parentChannel
			if pch == "" {
				pch = pricingChannelAll
			}
			pRate := ComputeEffectivePriceMinor(base, nil, rules, parsed, pch)
			updates = append(updates, RestrictionUpdate{PropertyID: extPropID, RatePlanID: parentExtID,
				DateFrom: day, DateTo: day, Rate: &pRate})
		}
		for i := range children {
			child := children[i]
			ch := child.ChannelCode
			if ch == "" {
				ch = pricingChannelAll
			}
			price := ComputeEffectivePriceMinor(base, &child, rules, parsed, ch)
			if _, err := tx.Exec(ctx, `INSERT INTO property_calendar_day (apartment_id, rate_plan_id, owner_user_id,
				day, availability, price_minor, min_stay, max_stay, cta, ctd, stop_sell, updated_at)
				VALUES ($1, $2, $3, $4, 1, $5, 1, 0, false, false, false, $6)
				ON CONFLICT (apartment_id, rate_plan_id, day) DO UPDATE SET price_minor = EXCLUDED.price_minor,
					updated_at = EXCLUDED.updated_at`,
				apartmentID, child.ID, ownerID, day, price, nowStr); err != nil {
				return err
			}
			if child.ExternalRatePlanID != "" {
				rate := price
				updates = append(updates, RestrictionUpdate{PropertyID: extPropID, RatePlanID: child.ExternalRatePlanID,
					DateFrom: day, DateTo: day, Rate: &rate})
			}
		}
	}
	sort.SliceStable(updates, func(i, j int) bool {
		if updates[i].RatePlanID != updates[j].RatePlanID {
			return updates[i].RatePlanID < updates[j].RatePlanID
		}
		return updates[i].DateFrom < updates[j].DateFrom
	})
	compressed := CompressRestrictions(updates, today)
	if len(compressed) == 0 {
		return nil
	}
	payload, err := json.Marshal(compressed)
	if err != nil {
		return err
	}
	canonicalAptID, err := resolveCanonicalMapApartmentTx(ctx, tx, ownerID, apartmentID, provider, extPropID)
	if err != nil {
		return err
	}
	return enqueueARIOutboxTx(ctx, tx, ownerID, canonicalAptID, ariKindRestr, payload, now)
}

const pricingRuleSelect = `SELECT id, owner_user_id, apartment_id, title, rule_kind, channel_code, date_from, date_to,
	days_of_week, adjustment_bps, adjustment_minor, priority, enabled, created_at, updated_at FROM pms_pricing_rule`

const ratePlanSelect = `SELECT id, owner_user_id, apartment_id, COALESCE(parent_rate_plan_id, 0), plan_kind,
	COALESCE(channel_code, 'ALL'), title, currency, external_rate_plan_id, derive_offset_bps, derive_offset_minor, created_at, updated_at FROM property_rate_plan`

type rowScanner interface {
	Scan(dest ...any) error
}

type sqlQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func queryAll[T any](ctx context.Context, q sqlQuerier, scan func(rowScanner) (T, error), sql string, args ...any) ([]T, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func scanSpaceCategory(r rowScanner) (SpaceCategory, error) {
	var c SpaceCategory
	err := r.Scan(&c.ID, &c.OwnerUserID, &c.Provider, &c.ExternalPropertyID, &c.ExternalRoomTypeID, &c.Title, &c.CreatedAt, &c.UpdatedAt)
	return c, err
}

func scanRatePlan(r rowScanner) (DerivedRatePlan, error) {
	var p DerivedRatePlan
	err := r.Scan(&p.ID, &p.OwnerUserID, &p.ApartmentID, &p.ParentRatePlanID, &p.Kind, &p.ChannelCode, &p.Title, &p.Currency,
		&p.ExternalRatePlanID, &p.OffsetBps, &p.OffsetMinor, &p.CreatedAt, &p.UpdatedAt)
	return p, err
}

func scanPricingRule(r rowScanner) (PricingRule, error) {
	var p PricingRule
	err := r.Scan(&p.ID, &p.OwnerUserID, &p.ApartmentID, &p.Title, &p.RuleKind, &p.ChannelCode, &p.DateFrom,
		&p.DateTo, &p.DaysOfWeek, &p.AdjustmentBps, &p.AdjustmentMinor, &p.Priority, &p.Enabled, &p.CreatedAt, &p.UpdatedAt)
	return p, err
}

func (s *PGStore) ListSpaceCategories(ctx context.Context, ownerID int64) ([]SpaceCategory, error) {
	return queryAll(ctx, s.Pool, scanSpaceCategory, `SELECT id, owner_user_id, provider, external_property_id,
		external_room_type_id, title, created_at, updated_at FROM pms_space_category
		WHERE owner_user_id = $1 ORDER BY id`, ownerID)
}

func (s *PGStore) CreateSpaceCategory(ctx context.Context, rec SpaceCategory) (int64, error) {
	provider := rec.Provider
	if provider == "" {
		provider = "channex"
	}
	var id int64
	err := s.Pool.QueryRow(ctx, `INSERT INTO pms_space_category (owner_user_id, provider, external_property_id,
		external_room_type_id, title, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
		rec.OwnerUserID, provider, rec.ExternalPropertyID, rec.ExternalRoomTypeID, rec.Title, rec.CreatedAt, rec.UpdatedAt).Scan(&id)
	return id, err
}

// SetApartmentSpaceCategory assigns or clears (categoryID nil) an apartment's
// category atomically with inventory locking and availability outbox enqueueing
// for both the previous and target pools across the sellable horizon.
func (s *PGStore) SetApartmentSpaceCategory(ctx context.Context, ownerID, apartmentID int64, categoryID *int64) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := lockApartmentKeyTx(ctx, tx, apartmentID); err != nil {
		return err
	}
	var prevCatID *int64
	if err := tx.QueryRow(ctx, `SELECT space_category_id FROM apartment WHERE id = $1 AND owner_user_id = $2`,
		apartmentID, ownerID).Scan(&prevCatID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	cats := make([]int64, 0, 2)
	if prevCatID != nil {
		cats = append(cats, *prevCatID)
	}
	if categoryID != nil && (prevCatID == nil || *prevCatID != *categoryID) {
		cats = append(cats, *categoryID)
	}
	sort.Slice(cats, func(i, j int) bool { return cats[i] < cats[j] })
	for _, c := range cats {
		if err := LockSpaceCategoryTx(ctx, tx, c); err != nil {
			return err
		}
	}

	tag, err := tx.Exec(ctx, `UPDATE apartment SET space_category_id = $3::bigint
		WHERE id = $2::bigint AND owner_user_id = $1::bigint
		  AND ($3::bigint IS NULL OR EXISTS (SELECT 1 FROM pms_space_category c
			WHERE c.id = $3::bigint AND c.owner_user_id = $1::bigint))`,
		ownerID, apartmentID, categoryID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}

	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	daySet := make(map[string]struct{}, PricingRecalcHorizonDays)
	for i := 0; i < PricingRecalcHorizonDays; i++ {
		daySet[today.AddDate(0, 0, i).Format(time.DateOnly)] = struct{}{}
	}
	if err := EnqueueEffectiveAvailabilityTx(ctx, tx, ownerID, apartmentID, "channex", daySet, now); err != nil {
		return err
	}
	if prevCatID != nil && (categoryID == nil || *prevCatID != *categoryID) {
		var prevSibling int64
		err := tx.QueryRow(ctx, `SELECT id FROM apartment
			WHERE owner_user_id = $1 AND space_category_id = $2 AND active = 1 AND archived_at IS NULL
			ORDER BY id ASC LIMIT 1`, ownerID, *prevCatID).Scan(&prevSibling)
		if err == nil && prevSibling > 0 {
			if err := EnqueueEffectiveAvailabilityTx(ctx, tx, ownerID, prevSibling, "channex", daySet, now); err != nil {
				return err
			}
		} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *PGStore) ListRatePlans(ctx context.Context, ownerID, apartmentID int64) ([]DerivedRatePlan, error) {
	return queryAll(ctx, s.Pool, scanRatePlan, ratePlanSelect+` WHERE owner_user_id = $1 AND apartment_id = $2 ORDER BY id`,
		ownerID, apartmentID)
}

// CreateDerivedRatePlan adds a derived child of a non-derived parent plan in the
// same tenant and apartment. Base price is 0 because derived prices come from the
// parent through PropagateDerivedRatePlansTx.
func (s *PGStore) CreateDerivedRatePlan(ctx context.Context, rec DerivedRatePlan) (int64, error) {
	kind := rec.Kind
	if kind != RatePlanKindNonRefundable && kind != RatePlanKindDerived {
		kind = RatePlanKindDerived
	}
	ch := strings.ToUpper(strings.TrimSpace(rec.ChannelCode))
	if ch == "" {
		ch = pricingChannelAll
	}
	var id int64
	err := s.Pool.QueryRow(ctx, `INSERT INTO property_rate_plan (owner_user_id, apartment_id, title, currency,
		external_rate_plan_id, base_price_minor, default_min_stay, is_default, created_at, updated_at,
		parent_rate_plan_id, plan_kind, channel_code, derive_offset_bps, derive_offset_minor)
		SELECT p.owner_user_id, p.apartment_id, $3::text, $4::text, $5::text, 0, 1, false, $6::text, $7::text,
			p.id, $11::text, $12::text, $8::integer, $9::bigint
		FROM property_rate_plan p
		WHERE p.id = $10::bigint AND p.owner_user_id = $1::bigint AND p.apartment_id = $2::bigint
			AND p.plan_kind = 'flexible'
		RETURNING id`,
		rec.OwnerUserID, rec.ApartmentID, rec.Title, rec.Currency, rec.ExternalRatePlanID,
		rec.CreatedAt, rec.UpdatedAt, rec.OffsetBps, rec.OffsetMinor, rec.ParentRatePlanID, kind, ch).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

func (s *PGStore) ListPricingRules(ctx context.Context, ownerID int64) ([]PricingRule, error) {
	return queryAll(ctx, s.Pool, scanPricingRule, pricingRuleSelect+` WHERE owner_user_id = $1 ORDER BY priority, id`, ownerID)
}

// ListPricingRulesScoped returns pricing rules visible to a caller scoped to
// allowedAptIDs. An empty slice represents full workspace access; a non-empty
// slice restricts results to rules explicitly targeting those apartments.
func (s *PGStore) ListPricingRulesScoped(ctx context.Context, ownerID int64, allowedAptIDs []int64) ([]PricingRule, error) {
	if len(allowedAptIDs) == 0 {
		return s.ListPricingRules(ctx, ownerID)
	}
	return queryAll(ctx, s.Pool, scanPricingRule,
		pricingRuleSelect+` WHERE owner_user_id = $1 AND apartment_id = ANY($2) ORDER BY priority, id`,
		ownerID, allowedAptIDs)
}

// UpsertPricingRule inserts when rec.ID is 0 and updates otherwise. A rule scoped
// to an apartment is refused unless that apartment belongs to the owner.
func (s *PGStore) UpsertPricingRule(ctx context.Context, rec PricingRule) (int64, error) {
	var id int64
	var err error
	if rec.ID == 0 {
		err = s.Pool.QueryRow(ctx, `INSERT INTO pms_pricing_rule (owner_user_id, apartment_id, title, rule_kind,
			channel_code, date_from, date_to, days_of_week, adjustment_bps, adjustment_minor, priority, enabled,
			created_at, updated_at)
			SELECT $1::bigint, $2::bigint, $3::text, $4::text, $5::text, $6::text, $7::text, $8::text,
				$9::integer, $10::bigint, $11::integer, $12::boolean, $13::text, $13::text
			WHERE $2::bigint IS NULL OR EXISTS (SELECT 1 FROM apartment WHERE id = $2::bigint AND owner_user_id = $1::bigint)
			RETURNING id`,
			rec.OwnerUserID, rec.ApartmentID, rec.Title, rec.RuleKind, rec.ChannelCode, rec.DateFrom, rec.DateTo,
			rec.DaysOfWeek, rec.AdjustmentBps, rec.AdjustmentMinor, rec.Priority, rec.Enabled, rec.CreatedAt).Scan(&id)
	} else {
		err = s.Pool.QueryRow(ctx, `UPDATE pms_pricing_rule SET apartment_id = $2::bigint, title = $3::text,
			rule_kind = $4::text, channel_code = $5::text, date_from = $6::text, date_to = $7::text,
			days_of_week = $8::text, adjustment_bps = $9::integer, adjustment_minor = $10::bigint,
			priority = $11::integer, enabled = $12::boolean, updated_at = $13::text
			WHERE id = $14::bigint AND owner_user_id = $1::bigint
				AND ($2::bigint IS NULL OR EXISTS (SELECT 1 FROM apartment WHERE id = $2::bigint AND owner_user_id = $1::bigint))
			RETURNING id`,
			rec.OwnerUserID, rec.ApartmentID, rec.Title, rec.RuleKind, rec.ChannelCode, rec.DateFrom, rec.DateTo,
			rec.DaysOfWeek, rec.AdjustmentBps, rec.AdjustmentMinor, rec.Priority, rec.Enabled, rec.UpdatedAt, rec.ID).Scan(&id)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

func (s *PGStore) DeletePricingRule(ctx context.Context, ownerID, ruleID int64) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM pms_pricing_rule WHERE id = $2 AND owner_user_id = $1`, ownerID, ruleID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// PricingRecalcHorizonDays covers the full 365-day sellable calendar window.
const PricingRecalcHorizonDays = 365

func allowedInScope(allowed []int64, aptID *int64) bool {
	if len(allowed) == 0 {
		return true
	}
	if aptID == nil {
		return false
	}
	for _, id := range allowed {
		if id == *aptID {
			return true
		}
	}
	return false
}

// UpsertPricingRuleScoped inserts or updates a pricing rule while atomically
// authorizing BOTH the existing rule's property scope (on update) and the new
// target property scope inside one transaction. Returns the saved rule ID and
// the previous apartment_id (nil for workspace-wide or on insert).
func (s *PGStore) UpsertPricingRuleScoped(ctx context.Context, rec PricingRule, allowedAptIDs []int64) (int64, *int64, error) {
	if !allowedInScope(allowedAptIDs, rec.ApartmentID) {
		return 0, nil, ErrForbidden
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var prevAptID *int64
	if rec.ID > 0 {
		err = tx.QueryRow(ctx, `SELECT apartment_id FROM pms_pricing_rule
			WHERE id = $1 AND owner_user_id = $2 FOR UPDATE`, rec.ID, rec.OwnerUserID).Scan(&prevAptID)
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil, ErrNotFound
		}
		if err != nil {
			return 0, nil, err
		}
		if !allowedInScope(allowedAptIDs, prevAptID) {
			return 0, nil, ErrForbidden
		}
	}

	var id int64
	if rec.ID == 0 {
		err = tx.QueryRow(ctx, `INSERT INTO pms_pricing_rule (owner_user_id, apartment_id, title, rule_kind,
			channel_code, date_from, date_to, days_of_week, adjustment_bps, adjustment_minor, priority, enabled,
			created_at, updated_at)
			SELECT $1::bigint, $2::bigint, $3::text, $4::text, $5::text, $6::text, $7::text, $8::text,
				$9::integer, $10::bigint, $11::integer, $12::boolean, $13::text, $13::text
			WHERE $2::bigint IS NULL OR EXISTS (SELECT 1 FROM apartment WHERE id = $2::bigint AND owner_user_id = $1::bigint)
			RETURNING id`,
			rec.OwnerUserID, rec.ApartmentID, rec.Title, rec.RuleKind, rec.ChannelCode, rec.DateFrom, rec.DateTo,
			rec.DaysOfWeek, rec.AdjustmentBps, rec.AdjustmentMinor, rec.Priority, rec.Enabled, rec.CreatedAt).Scan(&id)
	} else {
		err = tx.QueryRow(ctx, `UPDATE pms_pricing_rule SET apartment_id = $2::bigint, title = $3::text,
			rule_kind = $4::text, channel_code = $5::text, date_from = $6::text, date_to = $7::text,
			days_of_week = $8::text, adjustment_bps = $9::integer, adjustment_minor = $10::bigint,
			priority = $11::integer, enabled = $12::boolean, updated_at = $13::text
			WHERE id = $14::bigint AND owner_user_id = $1::bigint
				AND ($2::bigint IS NULL OR EXISTS (SELECT 1 FROM apartment WHERE id = $2::bigint AND owner_user_id = $1::bigint))
			RETURNING id`,
			rec.OwnerUserID, rec.ApartmentID, rec.Title, rec.RuleKind, rec.ChannelCode, rec.DateFrom, rec.DateTo,
			rec.DaysOfWeek, rec.AdjustmentBps, rec.AdjustmentMinor, rec.Priority, rec.Enabled, rec.UpdatedAt, rec.ID).Scan(&id)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil, ErrNotFound
	}
	if err != nil {
		return 0, nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, nil, err
	}
	return id, prevAptID, nil
}

// DeletePricingRuleScoped atomically authorizes and deletes one pricing rule,
// requiring workspace-wide permission (empty allowedAptIDs) to delete a
// workspace-wide rule (apartment_id IS NULL). Returns the deleted rule's
// apartment_id so callers recalculate the exact affected scope.
func (s *PGStore) DeletePricingRuleScoped(ctx context.Context, ownerID, ruleID int64, allowedAptIDs []int64) (*int64, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var prevAptID *int64
	err = tx.QueryRow(ctx, `SELECT apartment_id FROM pms_pricing_rule
		WHERE id = $1 AND owner_user_id = $2 FOR UPDATE`, ruleID, ownerID).Scan(&prevAptID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !allowedInScope(allowedAptIDs, prevAptID) {
		return nil, ErrForbidden
	}
	if _, err := tx.Exec(ctx, `DELETE FROM pms_pricing_rule WHERE id = $1 AND owner_user_id = $2`, ruleID, ownerID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return prevAptID, nil
}

// CreateDerivedRatePlanAndRecalculate atomically inserts a derived rate plan
// and recalculates its apartment's 365-day derived rates and ARI outbox inside
// one database transaction.
func (s *PGStore) CreateDerivedRatePlanAndRecalculate(ctx context.Context, rec DerivedRatePlan, provider string, now time.Time, horizonDays int) (int64, error) {
	kind := rec.Kind
	if kind != RatePlanKindNonRefundable && kind != RatePlanKindDerived {
		kind = RatePlanKindDerived
	}
	ch := strings.ToUpper(strings.TrimSpace(rec.ChannelCode))
	if ch == "" {
		ch = pricingChannelAll
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var id int64
	err = tx.QueryRow(ctx, `INSERT INTO property_rate_plan (owner_user_id, apartment_id, title, currency,
		external_rate_plan_id, base_price_minor, default_min_stay, is_default, created_at, updated_at,
		parent_rate_plan_id, plan_kind, channel_code, derive_offset_bps, derive_offset_minor)
		SELECT p.owner_user_id, p.apartment_id, $3::text, $4::text, $5::text, 0, 1, false, $6::text, $7::text,
			p.id, $11::text, $12::text, $8::integer, $9::bigint
		FROM property_rate_plan p
		WHERE p.id = $10::bigint AND p.owner_user_id = $1::bigint AND p.apartment_id = $2::bigint
			AND p.plan_kind = 'flexible'
		RETURNING id`,
		rec.OwnerUserID, rec.ApartmentID, rec.Title, rec.Currency, rec.ExternalRatePlanID,
		rec.CreatedAt, rec.UpdatedAt, rec.OffsetBps, rec.OffsetMinor, rec.ParentRatePlanID, kind, ch).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	if err := s.recalculateApartmentsTx(ctx, tx, rec.OwnerUserID, []int64{rec.ApartmentID}, provider, now, horizonDays); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return id, nil
}

// UpsertPricingRuleAndRecalculate atomically authorizes both the existing rule's
// property scope (on update) and the new target property scope, persists the
// rule mutation, and recomputes every affected apartment's derived calendar days
// and ARI restriction outbox entries in a single PostgreSQL transaction. Any
// failure rolls back both the rule change and all partial rate/outbox writes so
// retries are safe and never leave stale OTA rates behind.
func (s *PGStore) UpsertPricingRuleAndRecalculate(ctx context.Context, rec PricingRule, allowedAptIDs []int64, provider string, now time.Time, horizonDays int) (int64, error) {
	if !allowedInScope(allowedAptIDs, rec.ApartmentID) {
		return 0, ErrForbidden
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var prevAptID *int64
	if rec.ID > 0 {
		err = tx.QueryRow(ctx, `SELECT apartment_id FROM pms_pricing_rule
			WHERE id = $1 AND owner_user_id = $2 FOR UPDATE`, rec.ID, rec.OwnerUserID).Scan(&prevAptID)
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrNotFound
		}
		if err != nil {
			return 0, err
		}
		if !allowedInScope(allowedAptIDs, prevAptID) {
			return 0, ErrForbidden
		}
	}

	var id int64
	if rec.ID == 0 {
		err = tx.QueryRow(ctx, `INSERT INTO pms_pricing_rule (owner_user_id, apartment_id, title, rule_kind,
			channel_code, date_from, date_to, days_of_week, adjustment_bps, adjustment_minor, priority, enabled,
			created_at, updated_at)
			SELECT $1::bigint, $2::bigint, $3::text, $4::text, $5::text, $6::text, $7::text, $8::text,
				$9::integer, $10::bigint, $11::integer, $12::boolean, $13::text, $13::text
			WHERE $2::bigint IS NULL OR EXISTS (SELECT 1 FROM apartment WHERE id = $2::bigint AND owner_user_id = $1::bigint)
			RETURNING id`,
			rec.OwnerUserID, rec.ApartmentID, rec.Title, rec.RuleKind, rec.ChannelCode, rec.DateFrom, rec.DateTo,
			rec.DaysOfWeek, rec.AdjustmentBps, rec.AdjustmentMinor, rec.Priority, rec.Enabled, rec.CreatedAt).Scan(&id)
	} else {
		err = tx.QueryRow(ctx, `UPDATE pms_pricing_rule SET apartment_id = $2::bigint, title = $3::text,
			rule_kind = $4::text, channel_code = $5::text, date_from = $6::text, date_to = $7::text,
			days_of_week = $8::text, adjustment_bps = $9::integer, adjustment_minor = $10::bigint,
			priority = $11::integer, enabled = $12::boolean, updated_at = $13::text
			WHERE id = $14::bigint AND owner_user_id = $1::bigint
				AND ($2::bigint IS NULL OR EXISTS (SELECT 1 FROM apartment WHERE id = $2::bigint AND owner_user_id = $1::bigint))
			RETURNING id`,
			rec.OwnerUserID, rec.ApartmentID, rec.Title, rec.RuleKind, rec.ChannelCode, rec.DateFrom, rec.DateTo,
			rec.DaysOfWeek, rec.AdjustmentBps, rec.AdjustmentMinor, rec.Priority, rec.Enabled, rec.UpdatedAt, rec.ID).Scan(&id)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}

	var scopes []int64
	if rec.ApartmentID == nil || (rec.ID > 0 && prevAptID == nil) {
		scopes = nil // workspace-wide: recalculate every active mapped apartment
	} else if rec.ID > 0 && prevAptID != nil && *prevAptID != *rec.ApartmentID {
		scopes = []int64{*prevAptID, *rec.ApartmentID}
	} else {
		scopes = []int64{*rec.ApartmentID}
	}
	if err := s.recalculateApartmentsTx(ctx, tx, rec.OwnerUserID, scopes, provider, now, horizonDays); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return id, nil
}

// DeletePricingRuleAndRecalculate atomically authorizes and deletes one pricing
// rule and recalculates all affected apartments' derived calendar days and ARI
// outbox rows in a single PostgreSQL transaction. Any failure rolls back the
// deletion so retries converge cleanly without leaving stale OTA rates.
func (s *PGStore) DeletePricingRuleAndRecalculate(ctx context.Context, ownerID, ruleID int64, allowedAptIDs []int64, provider string, now time.Time, horizonDays int) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var prevAptID *int64
	err = tx.QueryRow(ctx, `SELECT apartment_id FROM pms_pricing_rule
		WHERE id = $1 AND owner_user_id = $2 FOR UPDATE`, ruleID, ownerID).Scan(&prevAptID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !allowedInScope(allowedAptIDs, prevAptID) {
		return ErrForbidden
	}
	if _, err := tx.Exec(ctx, `DELETE FROM pms_pricing_rule WHERE id = $1 AND owner_user_id = $2`, ruleID, ownerID); err != nil {
		return err
	}

	var scopes []int64
	if prevAptID != nil {
		scopes = []int64{*prevAptID}
	}
	if err := s.recalculateApartmentsTx(ctx, tx, ownerID, scopes, provider, now, horizonDays); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *PGStore) recalculateApartmentsTx(ctx context.Context, tx pgx.Tx, ownerID int64, aptIDs []int64, provider string, now time.Time, horizonDays int) error {
	if provider == "" {
		provider = "channex"
	}
	if horizonDays <= 0 {
		horizonDays = PricingRecalcHorizonDays
	}

	var targets []int64
	if len(aptIDs) == 0 {
		rows, err := tx.Query(ctx, `SELECT apartment_id FROM pms_property_map
			WHERE owner_user_id = $1 AND provider = $2 AND status = 'active' ORDER BY apartment_id`,
			ownerID, provider)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			targets = append(targets, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	} else {
		seen := make(map[int64]struct{}, len(aptIDs))
		for _, id := range aptIDs {
			if id <= 0 {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			targets = append(targets, id)
		}
		// Ascending apartment_id lock order prevents deadlocks across concurrent transactions.
		sort.Slice(targets, func(i, j int) bool { return targets[i] < targets[j] })
	}
	if len(targets) == 0 {
		return nil
	}

	today := time.Date(now.UTC().Year(), now.UTC().Month(), now.UTC().Day(), 0, 0, 0, 0, time.UTC)
	dates := make([]string, 0, horizonDays)
	for i := 0; i < horizonDays; i++ {
		dates = append(dates, today.AddDate(0, 0, i).Format(time.DateOnly))
	}
	fromStr, toStr := dates[0], dates[len(dates)-1]

	// Acquire all apartment locks first and all touched space-category locks second
	// using the global multi-unit inventory order so multi-property pricing never
	// deadlocks against concurrent booking or calendar updates on another unit in
	// the same category.
	if err := lockInventoryApartmentsTx(ctx, tx, targets...); err != nil {
		return err
	}

	for _, aptID := range targets {
		if s.beforeRecalcApartment != nil {
			if err := s.beforeRecalcApartment(ctx, aptID); err != nil {
				return err
			}
		}
		type parentPlanRow struct {
			id          int64
			basePrice   int64
			extPlanID   string
			channelCode string
		}
		pRows, err := tx.Query(ctx, `SELECT id, base_price_minor, COALESCE(external_rate_plan_id, ''), COALESCE(channel_code, 'ALL')
			FROM property_rate_plan
			WHERE owner_user_id = $1 AND apartment_id = $2 AND parent_rate_plan_id IS NULL
			ORDER BY is_default DESC, id ASC`, ownerID, aptID)
		if err != nil {
			return err
		}
		var parents []parentPlanRow
		for pRows.Next() {
			var p parentPlanRow
			if err := pRows.Scan(&p.id, &p.basePrice, &p.extPlanID, &p.channelCode); err != nil {
				pRows.Close()
				return err
			}
			parents = append(parents, p)
		}
		pRows.Close()
		if err := pRows.Err(); err != nil {
			return err
		}
		if len(parents) == 0 {
			continue
		}

		for _, parent := range parents {
			basePrices := make(map[string]int64, len(dates))
			for _, d := range dates {
				basePrices[d] = parent.basePrice
			}
			dRows, err := tx.Query(ctx, `SELECT day, price_minor FROM property_calendar_day
				WHERE owner_user_id = $1 AND apartment_id = $2 AND rate_plan_id = $3
				  AND day >= $4 AND day <= $5`, ownerID, aptID, parent.id, fromStr, toStr)
			if err != nil {
				return err
			}
			for dRows.Next() {
				var d string
				var pm int64
				if err := dRows.Scan(&d, &pm); err != nil {
					dRows.Close()
					return err
				}
				basePrices[d] = pm
			}
			dRows.Close()
			if err := dRows.Err(); err != nil {
				return err
			}
			if err := PropagateDerivedRatePlansTx(ctx, tx, ownerID, aptID, parent.id, dates, basePrices, provider, now); err != nil {
				return err
			}
		}
	}
	return nil
}

// RecalculatePricingRules recomputes derived & channel-specific rate plans across
// the full sellable horizon (default 365 days) for either one apartment or every
// mapped apartment of ownerID, upserting property_calendar_day and enqueueing
// compressed pms_ari_outbox restriction payloads.
func (s *PGStore) RecalculatePricingRules(ctx context.Context, ownerID int64, apartmentID *int64, provider string, now time.Time, horizonDays int) error {
	if s == nil || s.Pool == nil {
		return nil
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var scopes []int64
	if apartmentID != nil && *apartmentID > 0 {
		scopes = []int64{*apartmentID}
	}
	if err := s.recalculateApartmentsTx(ctx, tx, ownerID, scopes, provider, now, horizonDays); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
