package pms

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
)

// TestPricingRuleAtomicMoveAndDeleteRecoveryPG proves Round-3 P1:
//   - A cross-property rule move (apt1 -> apt2) interrupted mid-recalculation
//     after pms_pricing_rule has been updated and apt1 recalculated rolls back
//     atomically, leaving zero stale/divergent rule, calendar, or outbox rows.
//   - Retrying the move after recovery atomically reverts apt1 to base (200000)
//     and applies the seasonal adjustment (+25% -> 250000) to apt2 across the
//     full 365-day horizon (verified at day +63, beyond day 30), enqueuing
//     matching outbox restriction payloads for both apartments.
//   - Repeating an already-committed move is safe and idempotent.
//   - A rule deletion interrupted mid-recalculation rolls back atomically, and
//     retrying removes the rule and restores apt2 to base (200000).
//   - Scoped authorization remains enforced (ErrForbidden with zero DB/outbox
//     mutations when moving or deleting outside allowedAptIDs).
func TestPricingRuleAtomicMoveAndDeleteRecoveryPG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	nowStr := now.Format(time.RFC3339)
	targetDay := now.AddDate(0, 0, 63).Format(time.DateOnly) // 2027-02-10, beyond day 30

	var ownerID, apt1, apt2 int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, email, password_hash, role, active, session_version, created_at)
		VALUES ('atomic-pricing@ex.test', 'atomic-pricing@ex.test', 'h', 'host', 1, 1, $1) RETURNING id`, nowStr).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Apt Alpha', 1, 'atom-a', $2) RETURNING id`, ownerID, nowStr).Scan(&apt1); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Apt Beta', 1, 'atom-b', $2) RETURNING id`, ownerID, nowStr).Scan(&apt2); err != nil {
		t.Fatal(err)
	}

	childPlanByApt := map[int64]int64{}
	for idx, aptID := range []int64{apt1, apt2} {
		extProp := "ext-prop-a"
		extRoom := "ext-room-a"
		extBase := "ext-base-a"
		extChild := "ext-child-a"
		if idx == 1 {
			extProp, extRoom, extBase, extChild = "ext-prop-b", "ext-room-b", "ext-base-b", "ext-child-b"
		}
		if _, err := pool.Exec(ctx, `INSERT INTO pms_property_map (owner_user_id, apartment_id, provider, external_property_id, external_room_type_id, external_rate_plan_id, status, created_at, updated_at)
			VALUES ($1, $2, 'channex', $3, $4, $5, 'active', $6, $6)`, ownerID, aptID, extProp, extRoom, extBase, nowStr); err != nil {
			t.Fatal(err)
		}
		var basePlanID int64
		if err := pool.QueryRow(ctx, `INSERT INTO property_rate_plan (owner_user_id, apartment_id, title, currency, external_rate_plan_id, base_price_minor, default_min_stay, is_default, plan_kind, channel_code, created_at, updated_at)
			VALUES ($1, $2, 'Flex', 'CZK', $3, 200000, 1, true, 'flexible', 'ALL', $4, $4) RETURNING id`,
			ownerID, aptID, extBase, nowStr).Scan(&basePlanID); err != nil {
			t.Fatal(err)
		}
		var childID int64
		if err := pool.QueryRow(ctx, `INSERT INTO property_rate_plan (owner_user_id, apartment_id, title, currency, external_rate_plan_id, base_price_minor, default_min_stay, is_default, parent_rate_plan_id, plan_kind, channel_code, derive_offset_bps, derive_offset_minor, created_at, updated_at)
			VALUES ($1, $2, 'Derived', 'CZK', $3, 0, 1, false, $4, 'derived', 'ALL', 0, 0, $5, $5) RETURNING id`,
			ownerID, aptID, extChild, basePlanID, nowStr).Scan(&childID); err != nil {
			t.Fatal(err)
		}
		childPlanByApt[aptID] = childID
	}

	calPrice := func(aptID int64) int64 {
		t.Helper()
		var p int64
		if err := pool.QueryRow(ctx, `SELECT price_minor FROM property_calendar_day
			WHERE owner_user_id = $1 AND apartment_id = $2 AND rate_plan_id = $3 AND day = $4`,
			ownerID, aptID, childPlanByApt[aptID], targetDay).Scan(&p); err != nil {
			t.Fatalf("read calendar price apt=%d day=%s: %v", aptID, targetDay, err)
		}
		return p
	}
	latestOutboxRate := func(aptID int64) (int64, bool) {
		t.Helper()
		var raw string
		err := pool.QueryRow(ctx, `SELECT payload_json FROM pms_ari_outbox
			WHERE owner_user_id = $1 AND apartment_id = $2 AND kind = 'restrictions'
			ORDER BY id DESC LIMIT 1`, ownerID, aptID).Scan(&raw)
		if err != nil {
			return 0, false
		}
		var updates []RestrictionUpdate
		if err := json.Unmarshal([]byte(raw), &updates); err != nil {
			t.Fatalf("unmarshal outbox apt=%d: %v", aptID, err)
		}
		for _, u := range updates {
			if u.DateFrom <= targetDay && targetDay <= u.DateTo && u.Rate != nil {
				return *u.Rate, true
			}
		}
		return 0, false
	}
	outboxCount := func() int {
		var n int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM pms_ari_outbox WHERE owner_user_id = $1`, ownerID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	store := &PGStore{Pool: pool}

	// Step 1: Create seasonal +25% rule on apt1 for day +63 (atomic create + 365-day recalc).
	apt1Ref := apt1
	ruleID, err := store.UpsertPricingRuleAndRecalculate(ctx, PricingRule{
		OwnerUserID:   ownerID,
		ApartmentID:   &apt1Ref,
		Title:         "Winter Peak",
		RuleKind:      "seasonal",
		ChannelCode:   "ALL",
		DateFrom:      targetDay,
		DateTo:        targetDay,
		AdjustmentBps: 2500,
		Priority:      100,
		Enabled:       true,
		CreatedAt:     nowStr,
		UpdatedAt:     nowStr,
	}, nil, "channex", now, PricingRecalcHorizonDays)
	if err != nil {
		t.Fatalf("create rule on apt1: %v", err)
	}
	// Seed apt2 baseline so we can verify apt2 starts at 200000.
	apt2Ref := apt2
	if err := store.RecalculatePricingRules(ctx, ownerID, &apt2Ref, "channex", now, PricingRecalcHorizonDays); err != nil {
		t.Fatalf("baseline recalc apt2: %v", err)
	}
	if got := calPrice(apt1); got != 250000 {
		t.Fatalf("initial apt1 cal price at %s = %d, want 250000", targetDay, got)
	}
	if got := calPrice(apt2); got != 200000 {
		t.Fatalf("initial apt2 cal price at %s = %d, want 200000", targetDay, got)
	}

	// Step 2: Scoped authorization check — manager scoped to [apt1] cannot move rule to apt2 or workspace-wide.
	beforeForbiddenOutbox := outboxCount()
	if _, err := store.UpsertPricingRuleAndRecalculate(ctx, PricingRule{
		ID:            ruleID,
		OwnerUserID:   ownerID,
		ApartmentID:   &apt2Ref,
		Title:         "Cross Scope Move",
		RuleKind:      "seasonal",
		ChannelCode:   "ALL",
		DateFrom:      targetDay,
		DateTo:        targetDay,
		AdjustmentBps: 2500,
		Priority:      100,
		Enabled:       true,
		UpdatedAt:     nowStr,
	}, []int64{apt1}, "channex", now, PricingRecalcHorizonDays); !errors.Is(err, ErrForbidden) {
		t.Fatalf("scoped manager cross-property move err = %v, want ErrForbidden", err)
	}
	if outboxCount() != beforeForbiddenOutbox {
		t.Fatalf("forbidden move mutated outbox: got %d want %d", outboxCount(), beforeForbiddenOutbox)
	}

	// Step 3: Interrupt cross-property move (apt1 -> apt2) AFTER rule UPDATE and
	// apt1 recalculation, right before apt2 recalculation!
	errSimulated := errors.New("simulated mid-recalc DB interruption")
	outboxBeforeInterruptedMove := outboxCount()
	var seenApt1InTx bool
	store.beforeRecalcApartment = func(_ context.Context, aptID int64) error {
		if aptID == apt1 {
			seenApt1InTx = true
			return nil
		}
		if aptID == apt2 {
			return errSimulated
		}
		return nil
	}
	moveRec := PricingRule{
		ID:            ruleID,
		OwnerUserID:   ownerID,
		ApartmentID:   &apt2Ref,
		Title:         "Winter Peak",
		RuleKind:      "seasonal",
		ChannelCode:   "ALL",
		DateFrom:      targetDay,
		DateTo:        targetDay,
		AdjustmentBps: 2500,
		Priority:      100,
		Enabled:       true,
		UpdatedAt:     nowStr,
	}
	if _, err := store.UpsertPricingRuleAndRecalculate(ctx, moveRec, nil, "channex", now, PricingRecalcHorizonDays); !errors.Is(err, errSimulated) {
		t.Fatalf("interrupted move err = %v, want %v", err, errSimulated)
	}
	if !seenApt1InTx {
		t.Fatalf("expected apt1 to run before apt2 failed inside tx")
	}
	// Verify full atomic rollback: rule still points to apt1, rates & outbox untouched!
	var ruleAptAfterFail int64
	if err := pool.QueryRow(ctx, `SELECT apartment_id FROM pms_pricing_rule WHERE id = $1`, ruleID).Scan(&ruleAptAfterFail); err != nil {
		t.Fatal(err)
	}
	if ruleAptAfterFail != apt1 {
		t.Fatalf("rule apartment_id after interrupted move = %d, want rollback to apt1=%d", ruleAptAfterFail, apt1)
	}
	if got := calPrice(apt1); got != 250000 {
		t.Fatalf("apt1 price after rollback = %d, want 250000", got)
	}
	if got := calPrice(apt2); got != 200000 {
		t.Fatalf("apt2 price after rollback = %d, want 200000", got)
	}
	if outboxCount() != outboxBeforeInterruptedMove {
		t.Fatalf("outbox count mutated on rolled-back move: got %d want %d", outboxCount(), outboxBeforeInterruptedMove)
	}

	// Step 4: Recovery retry of the cross-property move succeeds atomically!
	store.beforeRecalcApartment = nil
	if _, err := store.UpsertPricingRuleAndRecalculate(ctx, moveRec, nil, "channex", now, PricingRecalcHorizonDays); err != nil {
		t.Fatalf("retry move after recovery: %v", err)
	}
	if got := calPrice(apt1); got != 200000 {
		t.Fatalf("apt1 cal price after recovered move = %d, want base 200000", got)
	}
	if rate, ok := latestOutboxRate(apt1); !ok || rate != 200000 {
		t.Fatalf("apt1 outbox rate at %s after recovered move = (%d, %v), want (200000, true)", targetDay, rate, ok)
	}
	if got := calPrice(apt2); got != 250000 {
		t.Fatalf("apt2 cal price after recovered move = %d, want 250000", got)
	}
	if rate, ok := latestOutboxRate(apt2); !ok || rate != 250000 {
		t.Fatalf("apt2 outbox rate at %s after recovered move = (%d, %v), want (250000, true)", targetDay, rate, ok)
	}

	// Step 5: Safe idempotent retry of the already-committed move leaves both properties converged.
	if _, err := store.UpsertPricingRuleAndRecalculate(ctx, moveRec, nil, "channex", now, PricingRecalcHorizonDays); err != nil {
		t.Fatalf("idempotent retry move: %v", err)
	}
	if got := calPrice(apt1); got != 200000 {
		t.Fatalf("apt1 after idempotent retry = %d, want 200000", got)
	}
	if got := calPrice(apt2); got != 250000 {
		t.Fatalf("apt2 after idempotent retry = %d, want 250000", got)
	}

	// Step 6: Scoped manager on [apt1] is denied deleting the rule now on apt2.
	if err := store.DeletePricingRuleAndRecalculate(ctx, ownerID, ruleID, []int64{apt1}, "channex", now, PricingRecalcHorizonDays); !errors.Is(err, ErrForbidden) {
		t.Fatalf("scoped manager out-of-scope delete err = %v, want ErrForbidden", err)
	}

	// Step 7: Interrupt deletion mid-recalculation, verify rollback, then retry and confirm convergence!
	outboxBeforeInterruptedDel := outboxCount()
	store.beforeRecalcApartment = func(_ context.Context, aptID int64) error {
		if aptID == apt2 {
			return errSimulated
		}
		return nil
	}
	if err := store.DeletePricingRuleAndRecalculate(ctx, ownerID, ruleID, nil, "channex", now, PricingRecalcHorizonDays); !errors.Is(err, errSimulated) {
		t.Fatalf("interrupted delete err = %v, want %v", err, errSimulated)
	}
	var stillExists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pms_pricing_rule WHERE id = $1)`, ruleID).Scan(&stillExists); err != nil {
		t.Fatal(err)
	}
	if !stillExists {
		t.Fatalf("rule disappeared despite interrupted deletion rollback")
	}
	if got := calPrice(apt2); got != 250000 {
		t.Fatalf("apt2 price changed on rolled-back delete: got %d want 250000", got)
	}
	if outboxCount() != outboxBeforeInterruptedDel {
		t.Fatalf("outbox changed on rolled-back delete: got %d want %d", outboxCount(), outboxBeforeInterruptedDel)
	}

	// Retry deletion after recovery -> rule deleted AND apt2 reverted to base 200000!
	store.beforeRecalcApartment = nil
	if err := store.DeletePricingRuleAndRecalculate(ctx, ownerID, ruleID, nil, "channex", now, PricingRecalcHorizonDays); err != nil {
		t.Fatalf("retry delete after recovery: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pms_pricing_rule WHERE id = $1)`, ruleID).Scan(&stillExists); err != nil {
		t.Fatal(err)
	}
	if stillExists {
		t.Fatalf("rule still exists after recovered deletion")
	}
	if got := calPrice(apt2); got != 200000 {
		t.Fatalf("apt2 cal price after recovered delete = %d, want base 200000", got)
	}
	if rate, ok := latestOutboxRate(apt2); !ok || rate != 200000 {
		t.Fatalf("apt2 outbox rate at %s after recovered delete = (%d, %v), want (200000, true)", targetDay, rate, ok)
	}
	// Repeating delete after commit returns ErrNotFound without disturbing rates.
	if err := store.DeletePricingRuleAndRecalculate(ctx, ownerID, ruleID, nil, "channex", now, PricingRecalcHorizonDays); !errors.Is(err, ErrNotFound) {
		t.Fatalf("repeat delete after commit err = %v, want ErrNotFound", err)
	}
}

// TestPricingMultiPropertyNoDeadlockWithSameCategoryInventoryUpdatePG proves
// that multi-property pricing recalculation acquires all apartment advisory
// locks before any space-category lock (matching lockInventoryApartmentsTx), so
// it never deadlocks against a concurrent booking or calendar inventory update
// targeting a second unit in the same space category.
func TestPricingMultiPropertyNoDeadlockWithSameCategoryInventoryUpdatePG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	nowStr := now.Format(time.RFC3339)
	day := now.AddDate(0, 0, 5).Format(time.DateOnly)

	store := &PGStore{Pool: pool}
	var ownerID, apt1, apt2 int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, email, password_hash, role, active, session_version, created_at)
		VALUES ('lockorder@ex.test', 'lockorder@ex.test', 'h', 'host', 1, 1, $1) RETURNING id`, nowStr).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	catID, err := store.CreateSpaceCategory(ctx, SpaceCategory{
		OwnerUserID:        ownerID,
		Provider:           "channex",
		ExternalPropertyID: "lo-prop",
		ExternalRoomTypeID: "lo-room",
		Title:              "Shared Category",
		CreatedAt:          nowStr,
		UpdatedAt:          nowStr,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, space_category_id, created_at)
		VALUES ($1, 'Unit 1', 1, 'lock-u1', $2, $3) RETURNING id`, ownerID, catID, nowStr).Scan(&apt1); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, space_category_id, created_at)
		VALUES ($1, 'Unit 2', 1, 'lock-u2', $2, $3) RETURNING id`, ownerID, catID, nowStr).Scan(&apt2); err != nil {
		t.Fatal(err)
	}
	if apt1 >= apt2 {
		t.Fatalf("expected apt1 < apt2, got %d >= %d", apt1, apt2)
	}

	childPlan := map[int64]int64{}
	for idx, aptID := range []int64{apt1, apt2} {
		extProp, extRoom, extBase, extChild := "lo-prop-1", "lo-room-1", "lo-base-1", "lo-child-1"
		if idx == 1 {
			extProp, extRoom, extBase, extChild = "lo-prop-2", "lo-room-2", "lo-base-2", "lo-child-2"
		}
		if _, err := pool.Exec(ctx, `INSERT INTO pms_property_map (owner_user_id, apartment_id, provider, external_property_id, external_room_type_id, external_rate_plan_id, status, created_at, updated_at)
			VALUES ($1, $2, 'channex', $3, $4, $5, 'active', $6, $6)`, ownerID, aptID, extProp, extRoom, extBase, nowStr); err != nil {
			t.Fatal(err)
		}
		var basePlanID, childID int64
		if err := pool.QueryRow(ctx, `INSERT INTO property_rate_plan (owner_user_id, apartment_id, title, currency, external_rate_plan_id, base_price_minor, default_min_stay, is_default, plan_kind, channel_code, created_at, updated_at)
			VALUES ($1, $2, 'Flex', 'CZK', $3, 100000, 1, true, 'flexible', 'ALL', $4, $4) RETURNING id`,
			ownerID, aptID, extBase, nowStr).Scan(&basePlanID); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `INSERT INTO property_rate_plan (owner_user_id, apartment_id, title, currency, external_rate_plan_id, base_price_minor, default_min_stay, is_default, parent_rate_plan_id, plan_kind, channel_code, derive_offset_bps, derive_offset_minor, created_at, updated_at)
			VALUES ($1, $2, 'Derived', 'CZK', $3, 0, 1, false, $4, 'derived', 'ALL', 0, 0, $5, $5) RETURNING id`,
			ownerID, aptID, extChild, basePlanID, nowStr).Scan(&childID); err != nil {
			t.Fatal(err)
		}
		childPlan[aptID] = childID
	}

	// Phase 1: Deterministic lock-order proof.
	// txInv holds apt2's apartment lock first (as a booking/calendar update on
	// unit 2 does before taking the shared category lock). While txInv holds
	// apt2, multi-property pricing starts for [apt1, apt2]. Pricing must acquire
	// apt1 and then wait on apt2 BEFORE acquiring catID; if it took catID after
	// apt1, txInv's subsequent LockSpaceCategoryTx(catID) would deadlock (40P01).
	txInv, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = txInv.Rollback(ctx) }()
	if err := lockApartmentKeyTx(ctx, txInv, apt2); err != nil {
		t.Fatalf("lock apt2: %v", err)
	}

	pricingDone := make(chan error, 1)
	go func() {
		_, err := store.UpsertPricingRuleAndRecalculate(ctx, PricingRule{
			OwnerUserID:   ownerID,
			Title:         "Workspace +10%",
			RuleKind:      "seasonal",
			ChannelCode:   "ALL",
			DateFrom:      day,
			DateTo:        day,
			AdjustmentBps: 1000,
			Priority:      100,
			Enabled:       true,
			CreatedAt:     nowStr,
			UpdatedAt:     nowStr,
		}, nil, "channex", now, 14)
		pricingDone <- err
	}()

	// Wait until the pricing transaction is actively holding apt1's lock (and
	// blocked waiting for apt2's lock).
	deadline := time.Now().Add(5 * time.Second)
	for {
		var acquired bool
		if err := pool.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext($1), $2)`, "pms_inventory", int32(apt1)).Scan(&acquired); err != nil {
			t.Fatal(err)
		}
		if !acquired {
			break
		}
		_, _ = pool.Exec(ctx, `SELECT pg_advisory_unlock(hashtext($1), $2)`, "pms_inventory", int32(apt1))
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for pricing transaction to acquire apt1 lock")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Now txInv acquires the shared category lock (completing its normal
	// apt2 -> category lock path). With apartment-before-category lock order,
	// this succeeds immediately with zero deadlock.
	if err := LockSpaceCategoryTx(ctx, txInv, catID); err != nil {
		t.Fatalf("txInv LockSpaceCategoryTx deadlocked or failed: %v", err)
	}
	if err := EnqueueEffectiveAvailabilityTx(ctx, txInv, ownerID, apt2, "channex", map[string]struct{}{day: {}}, now); err != nil {
		t.Fatalf("txInv EnqueueEffectiveAvailabilityTx: %v", err)
	}
	if err := txInv.Commit(ctx); err != nil {
		t.Fatalf("txInv commit: %v", err)
	}

	if err := <-pricingDone; err != nil {
		t.Fatalf("multi-property pricing failed: %v", err)
	}
	for _, aptID := range []int64{apt1, apt2} {
		var price int64
		if err := pool.QueryRow(ctx, `SELECT price_minor FROM property_calendar_day
			WHERE owner_user_id = $1 AND apartment_id = $2 AND rate_plan_id = $3 AND day = $4`,
			ownerID, aptID, childPlan[aptID], day).Scan(&price); err != nil {
			t.Fatalf("read price apt=%d: %v", aptID, err)
		}
		if price != 110000 {
			t.Fatalf("apt=%d price=%d, want 110000", aptID, price)
		}
	}

	// Phase 2: Concurrent stress between multi-property pricing recalc and
	// single-unit inventory updates on apt2 in the same category.
	errCh := make(chan error, 2)
	go func() {
		for i := 0; i < 15; i++ {
			if err := store.RecalculatePricingRules(ctx, ownerID, nil, "channex", now, 7); err != nil {
				errCh <- err
				return
			}
		}
		errCh <- nil
	}()
	go func() {
		for i := 0; i < 15; i++ {
			tx, err := pool.Begin(ctx)
			if err != nil {
				errCh <- err
				return
			}
			if err := LockApartmentInventoryTx(ctx, tx, apt2); err != nil {
				_ = tx.Rollback(ctx)
				errCh <- err
				return
			}
			if err := EnqueueEffectiveAvailabilityTx(ctx, tx, ownerID, apt2, "channex", map[string]struct{}{day: {}}, now); err != nil {
				_ = tx.Rollback(ctx)
				errCh <- err
				return
			}
			if err := tx.Commit(ctx); err != nil {
				errCh <- err
				return
			}
		}
		errCh <- nil
	}()
	for i := 0; i < 2; i++ {
		if err := <-errCh; err != nil {
			t.Fatalf("concurrent pricing vs inventory update failed: %v", err)
		}
	}
}
