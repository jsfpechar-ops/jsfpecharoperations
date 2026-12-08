package pms

import (
	"context"
)

var _ DoctorStore = (*PGStore)(nil)

func (s *PGStore) ListMappedProperties(ctx context.Context) ([]PropertyMapRecord, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+propertyMapColumns+`
		FROM pms_property_map WHERE status = 'active' ORDER BY apartment_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PropertyMapRecord
	for rows.Next() {
		r, err := scanPropertyMap(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SampleCalendarDays reads the default rate plan only, so each day appears once.
func (s *PGStore) SampleCalendarDays(ctx context.Context, apartmentID int64, from, to string) ([]CalendarDayRecord, error) {
	rows, err := s.Pool.Query(ctx, `SELECT d.apartment_id, d.rate_plan_id, d.day, d.availability, d.price_minor
		FROM property_calendar_day d JOIN property_rate_plan p ON p.id = d.rate_plan_id
		WHERE d.apartment_id = $1 AND p.is_default AND d.day >= $2 AND d.day <= $3
		ORDER BY d.day`, apartmentID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CalendarDayRecord
	for rows.Next() {
		var r CalendarDayRecord
		if err := rows.Scan(&r.ApartmentID, &r.RatePlanID, &r.Day, &r.Availability, &r.PriceMinor); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CountStaleOutbox counts failed rows and rows still pending or pushing past staleBefore.
func (s *PGStore) CountStaleOutbox(ctx context.Context, staleBefore string) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM pms_ari_outbox
		WHERE state = 'failed' OR (state IN ('pending', 'pushing') AND available_at < $1)`,
		staleBefore).Scan(&n)
	return n, err
}
