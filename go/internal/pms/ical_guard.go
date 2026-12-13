package pms

import (
	"context"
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

// FindLegacyICalOverlaps returns the IDs of active iCal-synced reservations on the apartment
// whose nights overlap [from, to). It only reads; the caller decides what to do with them.
func (s *PGStore) FindLegacyICalOverlaps(ctx context.Context, apartmentID int64, from, to time.Time) ([]int64, error) {
	return findLegacyICalOverlapsTx(ctx, s.Pool, apartmentID, from.Format("2006-01-02"), to.Format("2006-01-02"))
}
