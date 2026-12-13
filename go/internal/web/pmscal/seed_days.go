package pmscal

import (
	"context"
)

// SeedCalendarDays inserts nightly rows that do not exist yet, for the staging mock
// seed. Existing rows, including merchant edits, are never overwritten, so repeated
// seeding is safe.
func (s *PGStore) SeedCalendarDays(ctx context.Context, ownerID, apartmentID, ratePlanID int64, rows []DayRow, at string) error {
	for _, r := range rows {
		if _, err := s.Pool.Exec(ctx, `INSERT INTO property_calendar_day (apartment_id, rate_plan_id, owner_user_id,
			day, availability, price_minor, min_stay, cta, ctd, stop_sell, updated_at)
			SELECT $1::bigint, $2::bigint, $3::bigint, $4::text, $5::integer, $6::bigint, $7::integer,
				$8::boolean, $9::boolean, $10::boolean, $11::text
			WHERE EXISTS (SELECT 1 FROM apartment WHERE id = $1::bigint AND owner_user_id = $3::bigint)
			ON CONFLICT (apartment_id, rate_plan_id, day) DO NOTHING`,
			apartmentID, ratePlanID, ownerID, r.Date, r.State.Availability, r.State.PriceMinor, r.State.MinStay,
			r.State.CTA, r.State.CTD, r.State.StopSell, at); err != nil {
			return err
		}
	}
	return nil
}
