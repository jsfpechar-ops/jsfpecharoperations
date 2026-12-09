package pms

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type icalOverlapQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func findLegacyICalOverlapsTx(ctx context.Context, q icalOverlapQuerier, apartmentID int64, fromISO, toISO string) ([]int64, error) {
	rows, err := q.Query(ctx, `SELECT id FROM reservation
		WHERE apartment_id = $1 AND source = 'ical' AND status = 'active' AND archived_at IS NULL
		  AND date_from < $3 AND date_to > $2
		ORDER BY id`, apartmentID, fromISO, toISO)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ErrLiveSyncNotConfirmed blocks disabling legacy iCal feeds until Channex live sync is confirmed.
var ErrLiveSyncNotConfirmed = errors.New("pms: channex live sync not confirmed; legacy iCal feeds stay active")

// StaysOverlap reports whether two stays share at least one night. Check-out is exclusive,
// so a stay that ends on the day another begins is not an overlap.
func StaysOverlap(aFrom, aTo, bFrom, bTo time.Time) bool {
	return aFrom.Before(bTo) && bFrom.Before(aTo)
}

// FindLegacyICalOverlaps returns the IDs of active iCal-synced reservations on the apartment
// whose nights overlap [from, to). It only reads; the caller decides what to do with them.
func (s *PGStore) FindLegacyICalOverlaps(ctx context.Context, apartmentID int64, from, to time.Time) ([]int64, error) {
	return findLegacyICalOverlapsTx(ctx, s.Pool, apartmentID, from.Format("2006-01-02"), to.Format("2006-01-02"))
}

// DisableLegacyICalFeeds deactivates the apartment's iCal feeds once Channex live sync is
// confirmed. Without that confirmation it changes nothing and returns ErrLiveSyncNotConfirmed.
func (s *PGStore) DisableLegacyICalFeeds(ctx context.Context, apartmentID int64, liveSyncConfirmed bool) (int64, error) {
	if !liveSyncConfirmed {
		return 0, ErrLiveSyncNotConfirmed
	}
	tag, err := s.Pool.Exec(ctx, `UPDATE ical_feed SET active = 0 WHERE apartment_id = $1 AND active = 1`, apartmentID)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
