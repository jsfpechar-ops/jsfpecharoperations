package pms

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// LockApartmentInventoryTx acquires the single shared per-apartment advisory
// transaction lock used across booking ingestion, calendar ARI edits, and
// local stay mutations so concurrent writers never push divergent availability.
func LockApartmentInventoryTx(ctx context.Context, tx pgx.Tx, apartmentID int64) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), $2)`, "pms_inventory", int32(apartmentID))
	return err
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

// EnqueueEffectiveAvailabilityTx computes canonical effective availability for
// each date >= today in dates (1 minus overlapping active reservations, forced
// to 0 if manually blocked in property_calendar_day, clamped >= 0) and inserts
// a compressed availability push into pms_ari_outbox inside tx.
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
		var activeCount int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM reservation
			WHERE apartment_id = $1 AND status NOT IN ('cancelled', 'canceled') AND archived_at IS NULL
			  AND date_from <= $2 AND date_to > $2`, apartmentID, day).Scan(&activeCount); err != nil {
			return err
		}
		var manuallyBlocked bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM property_calendar_day
			WHERE owner_user_id = $1 AND apartment_id = $2 AND day = $3 AND availability = 0)`,
			ownerID, apartmentID, day).Scan(&manuallyBlocked); err != nil {
			return err
		}
		avail := 1 - activeCount
		if manuallyBlocked || avail < 0 {
			avail = 0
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
	nowStr := stamp(now)
	_, err = tx.Exec(ctx, `INSERT INTO pms_ari_outbox (owner_user_id, apartment_id, kind, payload_json,
		state, attempts, available_at, processed_at, last_error, created_at)
		VALUES ($1, $2, 'availability', $3, 'pending', 0, $4, NULL, '', $4)`,
		ownerID, apartmentID, string(payload), nowStr)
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
