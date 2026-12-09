package pms

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const driftDefaultHorizonDays = 30

// DriftReport counts one reconcile pass. EnqueuedPushes counts apartments whose
// drifted days were handed to the ARI outbox. Errors counts apartments skipped
// because the readback or the local transaction failed.
type DriftReport struct {
	CheckedProperties int
	DriftedDays       int
	EnqueuedPushes    int
	Errors            int
}

type driftTarget struct {
	ownerID     int64
	apartmentID int64
	propertyID  string
	roomTypeID  string
}

type driftFetch struct {
	updates []AvailabilityUpdate
	err     error
}

const driftTargetsSQL = `SELECT m.apartment_id, m.owner_user_id,
	CASE WHEN COALESCE(c.external_property_id, '') <> '' AND COALESCE(c.external_room_type_id, '') <> ''
		THEN c.external_property_id ELSE m.external_property_id END,
	CASE WHEN COALESCE(c.external_property_id, '') <> '' AND COALESCE(c.external_room_type_id, '') <> ''
		THEN c.external_room_type_id ELSE m.external_room_type_id END
	FROM pms_property_map m
	JOIN apartment a ON a.id = m.apartment_id
	LEFT JOIN pms_space_category c ON c.id = a.space_category_id AND c.owner_user_id = a.owner_user_id
	WHERE m.provider = $1 AND m.status = 'active'
	ORDER BY m.apartment_id`

// ReconcileARIDrift compares the live channel availability for the next horizonDays
// against canonical effective availability and enqueues corrective ARI pushes only
// for days that differ or are missing from the readback.
func ReconcileARIDrift(ctx context.Context, pool *pgxpool.Pool, prov DoctorReadbackProvider, providerName string, now time.Time, horizonDays int) (DriftReport, error) {
	if horizonDays <= 0 {
		horizonDays = driftDefaultHorizonDays
	}
	targets, err := listDriftTargets(ctx, pool, providerName)
	if err != nil {
		return DriftReport{}, err
	}
	today := time.Date(now.UTC().Year(), now.UTC().Month(), now.UTC().Day(), 0, 0, 0, 0, time.UTC)
	days := make([]string, 0, horizonDays)
	for i := range horizonDays {
		days = append(days, today.AddDate(0, 0, i).Format(doctorDayLayout))
	}
	fromS, toS := days[0], days[len(days)-1]

	var rep DriftReport
	fetched := map[string]driftFetch{}
	for _, t := range targets {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		rep.CheckedProperties++
		f, ok := fetched[t.propertyID]
		if !ok {
			f.updates, f.err = prov.GetAvailability(ctx, t.propertyID, fromS, toS)
			fetched[t.propertyID] = f
		}
		if f.err != nil {
			rep.Errors++
			continue
		}
		live, err := driftLiveDays(f.updates, t.roomTypeID)
		if err != nil {
			rep.Errors++
			continue
		}
		drifted, err := reconcileDriftTarget(ctx, pool, t, days, live, providerName, now)
		if err != nil {
			rep.Errors++
			continue
		}
		if drifted > 0 {
			rep.DriftedDays += drifted
			rep.EnqueuedPushes++
		}
	}
	return rep, nil
}

func listDriftTargets(ctx context.Context, pool *pgxpool.Pool, providerName string) ([]driftTarget, error) {
	rows, err := pool.Query(ctx, driftTargetsSQL, providerName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []driftTarget
	for rows.Next() {
		var t driftTarget
		if err := rows.Scan(&t.apartmentID, &t.ownerID, &t.propertyID, &t.roomTypeID); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func driftLiveDays(updates []AvailabilityUpdate, roomTypeID string) (map[string]int, error) {
	live := map[string]int{}
	for _, u := range updates {
		if u.RoomTypeID != roomTypeID {
			continue
		}
		if err := expandDoctorDays(u.DateFrom, u.DateTo, func(d string) { live[d] = u.Availability }); err != nil {
			return nil, err
		}
	}
	return live, nil
}

// reconcileDriftTarget holds the apartment inventory lock while it reads canonical
// availability and enqueues corrections, so a concurrent booking cannot race the check.
func reconcileDriftTarget(ctx context.Context, pool *pgxpool.Pool, t driftTarget, days []string, live map[string]int, providerName string, now time.Time) (int, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := LockApartmentInventoryTx(ctx, tx, t.apartmentID); err != nil {
		return 0, err
	}
	drifted := map[string]struct{}{}
	for _, day := range days {
		want, err := ComputeEffectiveAvailabilityForApartmentTx(ctx, tx, t.ownerID, t.apartmentID, day)
		if err != nil {
			return 0, err
		}
		if got, ok := live[day]; !ok || got != want {
			drifted[day] = struct{}{}
		}
	}
	if len(drifted) == 0 {
		return 0, tx.Commit(ctx)
	}
	if err := EnqueueEffectiveAvailabilityTx(ctx, tx, t.ownerID, t.apartmentID, providerName, drifted, now); err != nil {
		return 0, err
	}
	return len(drifted), tx.Commit(ctx)
}
