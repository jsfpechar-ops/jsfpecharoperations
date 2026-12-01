package calendar

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/deadlines"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ubyport"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/validation"
)

// AptActivityMeta holds per-apartment metadata used by the shared calm-notification
// policy to decide whether empty (0-guest) stays should trigger host alerts or emails.
type AptActivityMeta struct {
	EarliestFeedDate string // YYYY-MM-DD in Europe/Prague, empty if no iCal feed
	HasActivity      bool   // true if apartment has >=1 claimed reservation OR >=1 live non-demo guest
}

// EmptyStayPolicyInput is the input to ShouldSuppressEmptyStay.
type EmptyStayPolicyInput struct {
	Filled    int
	Source    string
	DateFrom  string
	DateTo    string
	Today     time.Time
	Meta      AptActivityMeta
	Dismissed bool
}

// StayDismissedKey returns the canonical dedupe_key for a host-dismissed stay.
func StayDismissedKey(reservationID int64) string {
	return fmt.Sprintf("stay_dismissed:%d", reservationID)
}

const aptActivityMetaSQL = `
SELECT a.id,
       COALESCE((
           SELECT MIN(f.created_at)
           FROM ical_feed f
           WHERE f.apartment_id = a.id
             AND f.created_at IS NOT NULL
             AND f.created_at != ''
       ), ''),
       (
           EXISTS (
               SELECT 1
               FROM reservation_claim c
               JOIN reservation r ON r.id = c.reservation_id
               WHERE r.apartment_id = a.id
                 AND COALESCE(r.source, '') != 'demo'
                 AND c.state = 'claimed'
           )
           OR EXISTS (
               SELECT 1
               FROM guest g
               JOIN reservation r ON r.id = g.reservation_id
               WHERE r.apartment_id = a.id
                 AND COALESCE(r.source, '') != 'demo'
                 AND g.archived_at IS NULL
           )
       )
FROM apartment a
WHERE a.active = 1
  AND a.archived_at IS NULL
  AND ($1::bigint IS NULL OR a.owner_user_id IS NOT DISTINCT FROM $1::bigint)`

// LoadAptActivityMeta loads earliest iCal feed date (Prague YYYY-MM-DD) and
// whether each active non-archived apartment has real guest activity.
// When owner is nil, all active non-archived apartments are loaded.
func LoadAptActivityMeta(ctx context.Context, pool *pgxpool.Pool, owner *int64) (map[int64]AptActivityMeta, error) {
	rows, err := pool.Query(ctx, aptActivityMetaSQL, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[int64]AptActivityMeta)
	for rows.Next() {
		var aptID int64
		var earliestRaw string
		var hasActivity bool
		if err := rows.Scan(&aptID, &earliestRaw, &hasActivity); err != nil {
			return nil, err
		}
		out[aptID] = AptActivityMeta{
			EarliestFeedDate: pragueDateFromStored(earliestRaw),
			HasActivity:      hasActivity,
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func pragueDateFromStored(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if ts, ok := ubyport.ParseStoredUTC(raw); ok {
		return deadlines.LocalNow(ts).Format("2006-01-02")
	}
	if len(raw) >= 10 {
		if d, ok := validation.ParseISODate(raw[:10]); ok {
			return d.Format("2006-01-02")
		}
	}
	return ""
}

const dismissedAlertKeysSQL = `
SELECT DISTINCT dedupe_key
FROM alert
WHERE user_dismissed = 1
  AND dedupe_key IS NOT NULL
  AND dedupe_key != ''
  AND kind IN ('deadline', 'headcount_mismatch', 'guest_incomplete_checkin', 'stay_dismissed')
  AND ($1::bigint IS NULL OR owner_user_id IS NOT DISTINCT FROM $1::bigint)`

// LoadDismissedAlertKeys returns the set of dedupe_keys dismissed by the host.
// When owner is nil, keys across all workspaces are loaded.
func LoadDismissedAlertKeys(ctx context.Context, pool *pgxpool.Pool, owner *int64) (map[string]bool, error) {
	rows, err := pool.Query(ctx, dismissedAlertKeysSQL, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]bool)
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		out[key] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// ShouldSuppressEmptyStay implements the canonical calm-notification policy.
//
// Hard Rule 1 (UBYPORT_CORE): stays with submitted guests (Filled > 0) are
// NEVER suppressed under any condition.
func ShouldSuppressEmptyStay(in EmptyStayPolicyInput) (bool, string) {
	if in.Filled > 0 {
		return false, ""
	}
	if in.Dismissed {
		return true, "user_dismissed"
	}
	if !in.Meta.HasActivity {
		return true, "property_not_live"
	}
	dateFrom := strings.TrimSpace(in.DateFrom)
	if len(dateFrom) > 10 {
		dateFrom = dateFrom[:10]
	}
	if in.Source != "manual" && in.Source != "demo" &&
		in.Meta.EarliestFeedDate != "" && dateFrom != "" && dateFrom < in.Meta.EarliestFeedDate {
		return true, "ical_backfill"
	}
	if in.DateTo != "" && !in.Today.IsZero() {
		if end, ok := validation.ParseISODate(in.DateTo); ok {
			todayUTC := time.Date(in.Today.Year(), in.Today.Month(), in.Today.Day(), 0, 0, 0, 0, time.UTC)
			cutoff := todayUTC.AddDate(0, 0, -7)
			if end.Before(cutoff) {
				return true, "past_unfilled_7d"
			}
		}
	}
	return false, ""
}
