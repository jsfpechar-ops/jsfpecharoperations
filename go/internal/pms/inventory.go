package pms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrFiledStayLocked  = errors.New("pms: a guest on this reservation was already sent or accepted by UbyPort and the stay cannot move")
	ErrUnitOverlap      = errors.New("pms: target unit has an overlapping active reservation")
	ErrReservationMoved = errors.New("pms: reservation changed unit during reassignment, retry")
)

// LockApartmentInventoryTx acquires the per-apartment advisory transaction lock
// used across booking ingestion, calendar ARI edits, and local stay mutations.
// For an apartment in a Space Category it also takes the category lock, because
// pooled capacity is computed across every unit in that category.
func LockApartmentInventoryTx(ctx context.Context, tx pgx.Tx, apartmentID int64) error {
	if err := lockApartmentKeyTx(ctx, tx, apartmentID); err != nil {
		return err
	}
	var categoryID *int64
	err := tx.QueryRow(ctx, `SELECT space_category_id FROM apartment WHERE id = $1`, apartmentID).Scan(&categoryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil || categoryID == nil {
		return err
	}
	return LockSpaceCategoryTx(ctx, tx, *categoryID)
}

// LockSpaceCategoryTx serializes pooled capacity writers for one Space Category.
func LockSpaceCategoryTx(ctx context.Context, tx pgx.Tx, categoryID int64) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), $2)`, "pms_space_category", int32(categoryID))
	return err
}

func lockApartmentKeyTx(ctx context.Context, tx pgx.Tx, apartmentID int64) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), $2)`, "pms_inventory", int32(apartmentID))
	return err
}

// lockInventoryApartmentsTx takes every apartment lock in ascending id order and
// then every touched category lock in ascending id order. Multi-scope writers use
// this single global order so they cannot deadlock against each other.
func lockInventoryApartmentsTx(ctx context.Context, tx pgx.Tx, apartmentIDs ...int64) error {
	ids := append([]int64(nil), apartmentIDs...)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	categories := map[int64]struct{}{}
	for i, id := range ids {
		if i > 0 && ids[i-1] == id {
			continue
		}
		if err := lockApartmentKeyTx(ctx, tx, id); err != nil {
			return err
		}
		var categoryID *int64
		if err := tx.QueryRow(ctx, `SELECT space_category_id FROM apartment WHERE id = $1`, id).Scan(&categoryID); err != nil {
			return err
		}
		if categoryID != nil {
			categories[*categoryID] = struct{}{}
		}
	}
	catIDs := make([]int64, 0, len(categories))
	for c := range categories {
		catIDs = append(catIDs, c)
	}
	sort.Slice(catIDs, func(i, j int) bool { return catIDs[i] < catIDs[j] })
	for _, c := range catIDs {
		if err := LockSpaceCategoryTx(ctx, tx, c); err != nil {
			return err
		}
	}
	return nil
}

// CollectNightRange adds all YYYY-MM-DD nights in [from, to) that are >= today.
func CollectNightRange(dst map[string]struct{}, from, to, today string) {
	start, err1 := time.Parse(time.DateOnly, from)
	end, err2 := time.Parse(time.DateOnly, to)
	if err1 != nil || err2 != nil || !end.After(start) {
		return
	}
	for d := start; d.Before(end) && len(dst) < 400; d = d.AddDate(0, 0, 1) {
		iso := d.Format(time.DateOnly)
		if iso >= today {
			dst[iso] = struct{}{}
		}
	}
}

// CollectInclusiveRange adds all YYYY-MM-DD days in [from, to] that are >= today.
func CollectInclusiveRange(dst map[string]struct{}, from, to, today string) {
	start, err1 := time.Parse(time.DateOnly, from)
	end, err2 := time.Parse(time.DateOnly, to)
	if err1 != nil || err2 != nil || end.Before(start) {
		return
	}
	for d := start; !d.After(end) && len(dst) < 400; d = d.AddDate(0, 0, 1) {
		iso := d.Format(time.DateOnly)
		if iso >= today {
			dst[iso] = struct{}{}
		}
	}
}

// ComputeEffectiveAvailabilityForApartmentTx is the canonical availability for
// one apartment on one day. A standalone apartment is 1 minus its overlapping
// active reservations. An apartment in a Space Category is pooled: the category's
// active units minus the category's overlapping reservations minus the units
// manually blocked that day, clamped at zero. Any manual block on a standalone
// apartment forces zero. Caller should hold LockApartmentInventoryTx.
func ComputeEffectiveAvailabilityForApartmentTx(ctx context.Context, tx pgx.Tx, ownerID, apartmentID int64, day string) (int, error) {
	var categoryID *int64
	if err := tx.QueryRow(ctx, `SELECT space_category_id FROM apartment WHERE id = $1`, apartmentID).Scan(&categoryID); err != nil {
		return 0, err
	}
	if categoryID != nil {
		return computePooledAvailabilityTx(ctx, tx, ownerID, *categoryID, day)
	}
	var activeCount int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM reservation
		WHERE apartment_id = $1 AND status NOT IN ('cancelled', 'canceled') AND archived_at IS NULL
		  AND date_from <= $2 AND date_to > $2`, apartmentID, day).Scan(&activeCount); err != nil {
		return 0, err
	}
	var manuallyBlocked bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM property_calendar_day
		WHERE owner_user_id = $1 AND apartment_id = $2 AND day = $3 AND availability = 0)`,
		ownerID, apartmentID, day).Scan(&manuallyBlocked); err != nil {
		return 0, err
	}
	avail := 1 - activeCount
	if manuallyBlocked || avail < 0 {
		avail = 0
	}
	return avail, nil
}

func computePooledAvailabilityTx(ctx context.Context, tx pgx.Tx, ownerID, categoryID int64, day string) (int, error) {
	var totalUnits, bookedUnits, blockedUnits int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM apartment
		WHERE owner_user_id = $1 AND space_category_id = $2 AND active = 1 AND archived_at IS NULL`,
		ownerID, categoryID).Scan(&totalUnits); err != nil {
		return 0, err
	}
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM reservation r
		JOIN apartment a ON a.id = r.apartment_id
		WHERE a.owner_user_id = $1 AND a.space_category_id = $2
		  AND a.active = 1 AND a.archived_at IS NULL
		  AND r.status NOT IN ('cancelled', 'canceled') AND r.archived_at IS NULL
		  AND r.date_from <= $3 AND r.date_to > $3`, ownerID, categoryID, day).Scan(&bookedUnits); err != nil {
		return 0, err
	}
	// Exclude units already counted in bookedUnits so a unit with both a booking
	// and a manual block on the same night is never subtracted twice.
	if err := tx.QueryRow(ctx, `SELECT COUNT(DISTINCT pcd.apartment_id) FROM property_calendar_day pcd
		JOIN apartment a ON a.id = pcd.apartment_id
		WHERE pcd.owner_user_id = $1 AND a.space_category_id = $2
		  AND a.active = 1 AND a.archived_at IS NULL
		  AND pcd.day = $3 AND pcd.availability = 0
		  AND NOT EXISTS (
		      SELECT 1 FROM reservation r
		      WHERE r.apartment_id = a.id
		        AND r.status NOT IN ('cancelled', 'canceled') AND r.archived_at IS NULL
		        AND r.date_from <= $3 AND r.date_to > $3
		  )`,
		ownerID, categoryID, day).Scan(&blockedUnits); err != nil {
		return 0, err
	}
	avail := totalUnits - bookedUnits - blockedUnits
	if avail < 0 {
		avail = 0
	}
	return avail, nil
}

// EnqueueEffectiveAvailabilityTx computes canonical effective availability for
// each date >= today in daySet (see ComputeEffectiveAvailabilityForApartmentTx)
// and inserts a compressed availability push into pms_ari_outbox inside tx.
// Caller should hold LockApartmentInventoryTx.
func EnqueueEffectiveAvailabilityTx(ctx context.Context, tx pgx.Tx, ownerID, apartmentID int64, provider string, daySet map[string]struct{}, now time.Time) error {
	if len(daySet) == 0 {
		return nil
	}
	var extPropID, extRoomTypeID string
	err := tx.QueryRow(ctx, `SELECT external_property_id, external_room_type_id
		FROM pms_property_map WHERE owner_user_id = $1 AND apartment_id = $2 AND provider = $3`,
		ownerID, apartmentID, provider).Scan(&extPropID, &extRoomTypeID)
	if errors.Is(err, pgx.ErrNoRows) || extPropID == "" || extRoomTypeID == "" {
		return nil
	}
	if err != nil {
		return err
	}

	catPropID, catRoomTypeID, err := pooledRoomTypeTx(ctx, tx, ownerID, apartmentID)
	if err != nil {
		return err
	}
	if catPropID != "" && catRoomTypeID != "" {
		extPropID, extRoomTypeID = catPropID, catRoomTypeID
	}

	today := now.UTC().Format(time.DateOnly)
	days := make([]string, 0, len(daySet))
	for d := range daySet {
		if d >= today {
			days = append(days, d)
		}
	}
	if len(days) == 0 {
		return nil
	}
	sort.Strings(days)

	var updates []AvailabilityUpdate
	for _, day := range days {
		avail, err := ComputeEffectiveAvailabilityForApartmentTx(ctx, tx, ownerID, apartmentID, day)
		if err != nil {
			return err
		}
		updates = append(updates, AvailabilityUpdate{
			PropertyID: extPropID, RoomTypeID: extRoomTypeID,
			DateFrom: day, DateTo: day, Availability: avail,
		})
	}
	compressed := CompressAvailability(updates, today)
	if len(compressed) == 0 {
		return nil
	}
	payload, err := json.Marshal(compressed)
	if err != nil {
		return err
	}
	return enqueueARIOutboxTx(ctx, tx, ownerID, apartmentID, ariKindAvail, payload, now)
}

// pooledRoomTypeTx returns the Channex property and room type that a Space
// Category pushes to. Units of one category share a single room type, while
// pms_property_map allows only one apartment per external property. Empty
// strings mean the apartment is standalone or its category has no room type.
func pooledRoomTypeTx(ctx context.Context, tx pgx.Tx, ownerID, apartmentID int64) (string, string, error) {
	var propID, roomTypeID string
	err := tx.QueryRow(ctx, `SELECT c.external_property_id, c.external_room_type_id FROM apartment a
		JOIN pms_space_category c ON c.id = a.space_category_id AND c.owner_user_id = a.owner_user_id
		WHERE a.id = $1 AND a.owner_user_id = $2`, apartmentID, ownerID).Scan(&propID, &roomTypeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	return propID, roomTypeID, err
}

func enqueueARIOutboxTx(ctx context.Context, tx pgx.Tx, ownerID, apartmentID int64, kind string, payload []byte, now time.Time) error {
	nowStr := stamp(now)
	_, err := tx.Exec(ctx, `INSERT INTO pms_ari_outbox (owner_user_id, apartment_id, kind, payload_json,
		state, attempts, available_at, processed_at, last_error, created_at)
		VALUES ($1, $2, $3, $4, 'pending', 0, $5, NULL, '', $5)`,
		ownerID, apartmentID, kind, string(payload), nowStr)
	return err
}

// SyncApartmentAvailability acquires the shared inventory lock in a short
// transaction and enqueues effective availability for dates across [from, to)
// ranges (used by local stay mutations in go/internal/actions). Safely no-ops
// when pms_property_map does not exist or apartment is unmapped.
func SyncApartmentAvailability(ctx context.Context, pool *pgxpool.Pool, ownerID, apartmentID int64, provider string, ranges [][2]string, now time.Time) error {
	if pool == nil || apartmentID <= 0 {
		return nil
	}
	var reg *string
	if err := pool.QueryRow(ctx, `SELECT to_regclass('public.pms_property_map')::text`).Scan(&reg); err != nil || reg == nil {
		return nil
	}
	today := now.UTC().Format(time.DateOnly)
	daySet := map[string]struct{}{}
	for _, r := range ranges {
		CollectNightRange(daySet, r[0], r[1], today)
	}
	if len(daySet) == 0 {
		return nil
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := LockApartmentInventoryTx(ctx, tx, apartmentID); err != nil {
		return err
	}
	if err := EnqueueEffectiveAvailabilityTx(ctx, tx, ownerID, apartmentID, provider, daySet, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// AssignReservationUnit moves a reservation to another unit owned by ownerID.
// It refuses when the target has an overlapping active reservation, and when any
// guest on the stay already has submit_state sent or accepted on UbyPort. The
// move, its audit row, and availability for both units share one transaction.
func AssignReservationUnit(ctx context.Context, pool *pgxpool.Pool, ownerID, reservationID, targetApartmentID int64, actorUsername string, now time.Time) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var fromApartmentID int64
	err = tx.QueryRow(ctx, `SELECT r.apartment_id FROM reservation r
		JOIN apartment a ON a.id = r.apartment_id
		WHERE r.id = $1 AND a.owner_user_id = $2 AND r.archived_at IS NULL`,
		reservationID, ownerID).Scan(&fromApartmentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if fromApartmentID == targetApartmentID {
		return nil
	}
	var targetOwned bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM apartment WHERE id = $1 AND owner_user_id = $2)`,
		targetApartmentID, ownerID).Scan(&targetOwned); err != nil {
		return err
	}
	if !targetOwned {
		return ErrNotFound
	}

	if err := lockInventoryApartmentsTx(ctx, tx, fromApartmentID, targetApartmentID); err != nil {
		return err
	}

	var currentApartmentID int64
	var dateFrom, dateTo string
	err = tx.QueryRow(ctx, `SELECT apartment_id, date_from, date_to FROM reservation
		WHERE id = $1 FOR UPDATE`, reservationID).Scan(&currentApartmentID, &dateFrom, &dateTo)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if currentApartmentID != fromApartmentID {
		return ErrReservationMoved
	}

	var filed bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM guest
		WHERE reservation_id = $1 AND submit_state IN ('sent', 'accepted'))`, reservationID).Scan(&filed); err != nil {
		return err
	}
	if filed {
		return ErrFiledStayLocked
	}

	var overlap bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM reservation
		WHERE apartment_id = $1 AND id <> $2 AND status NOT IN ('cancelled', 'canceled') AND archived_at IS NULL
		  AND date_from < $4 AND date_to > $3)`, targetApartmentID, reservationID, dateFrom, dateTo).Scan(&overlap); err != nil {
		return err
	}
	if overlap {
		return ErrUnitOverlap
	}

	nowStr := stamp(now)
	if _, err := tx.Exec(ctx, `UPDATE reservation SET apartment_id = $2, assigned_unit_at = $3 WHERE id = $1`,
		reservationID, targetApartmentID, nowStr); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit (at, actor, action, detail, owner_user_id)
		VALUES ($1, $2, 'pms_reservation_unit_assigned', $3, $4)`,
		nowStr, actorUsername,
		fmt.Sprintf("reservation=%d from_apartment=%d to_apartment=%d", reservationID, fromApartmentID, targetApartmentID),
		ownerID); err != nil {
		return err
	}

	daySet := map[string]struct{}{}
	CollectNightRange(daySet, dateFrom, dateTo, now.UTC().Format(time.DateOnly))
	for _, aptID := range []int64{fromApartmentID, targetApartmentID} {
		if err := EnqueueEffectiveAvailabilityTx(ctx, tx, ownerID, aptID, "channex", daySet, now); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
