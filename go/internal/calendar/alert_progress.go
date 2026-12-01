package calendar

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/validation"
)

// AlertStay is the reservation behind a host alert card (alerts.present_many
// in App/app/alerts.py): the columns reservation_progress reads. Brief 1381.
type AlertStay struct {
	ID               int64
	DateFrom, DateTo string
	Declared         *int64 // declared_guests
	Override         *int64 // expected_guests_override
	Reduced          *int64 // lead_reduced_guests
}

// AlertProgress is the part of reporting.reservation_progress and
// reservation_deadline_anchor an alert card prints. Unreadable is true when a
// guest field of the stay will not decrypt (Python raises DecryptionError).
type AlertProgress struct {
	Filled     int
	Expected   *int
	Incomplete int
	Status     string
	Anchor     time.Time // reservation_deadline_anchor; zero with HasAnchor false
	HasAnchor  bool
	Unreadable bool
}

func (s AlertStay) row() stayRow {
	return stayRow{id: s.ID, dateFrom: s.DateFrom, dateTo: s.DateTo,
		declared: s.Declared, override: s.Override, reduced: s.Reduced}
}

func alertProgress(s AlertStay, guests []guestRow, today time.Time) AlertProgress {
	stay := s.row()
	p := progress(stay, guests, today)
	anchor, ok := anchorDate(stay, guests)
	return AlertProgress{Filled: p.filled, Expected: p.expected, Incomplete: p.guests - p.filled,
		Status: p.status, Anchor: anchor, HasAnchor: ok}
}

// AlertProgressNoGuests is AlertProgress for a stay with no live guests. The
// layout golden test uses it; it reads nothing.
func AlertProgressNoGuests(s AlertStay) AlertProgress {
	return alertProgress(s, nil, time.Time{})
}

// AlertProgresses is reporting.preload_guests plus reservation_progress for the
// stays of the shell's alert cards: one guest read for all of them. When one
// guest will not decrypt, only that stay is marked Unreadable in the same pass
// without issuing per-stay fallback queries. at is the request instant;
// validation reads its UTC date, as Python's date.today() does on the server.
func AlertProgresses(ctx context.Context, pool *pgxpool.Pool, getenv func(string) string, stays []AlertStay, at time.Time) (map[int64]AlertProgress, error) {
	out := make(map[int64]AlertProgress, len(stays))
	if len(stays) == 0 {
		return out, nil
	}
	u := at.UTC()
	today := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
	ids := make([]int64, len(stays))
	for i, s := range stays {
		ids[i] = s.ID
	}
	fields := &fieldReader{getenv: getenv}
	byStay, unreadable, err := loadAlertGuests(ctx, pool, ids, fields)
	if err != nil {
		return nil, err
	}
	for _, s := range stays {
		if unreadable[s.ID] {
			out[s.ID] = AlertProgress{Unreadable: true}
			continue
		}
		out[s.ID] = alertProgress(s, byStay[s.ID], today)
	}
	return out, nil
}

func loadAlertGuests(ctx context.Context, pool *pgxpool.Pool, ids []int64, fields *fieldReader) (map[int64][]guestRow, map[int64]bool, error) {
	out := make(map[int64][]guestRow)
	unreadable := make(map[int64]bool)
	if len(ids) == 0 {
		return out, unreadable, nil
	}
	rows, err := pool.Query(ctx,
		`SELECT g.id, g.reservation_id, COALESCE(g.nationality,''), COALESCE(g.submit_state,''),
		COALESCE(g.manual_filed_at,''), COALESCE(g.submitted_at,''), COALESCE(g.identity_verified_at,''),
		COALESCE(g.stay_from,''), COALESCE(g.stay_to,''),
		COALESCE(g.surname,''), COALESCE(g.first_name,''), COALESCE(g.res_country,''),
		COALESCE(g.purpose,''), COALESCE(g.note,''),
		COALESCE(g.doc_number,''), COALESCE(g.doc_number_enc,''),
		COALESCE(g.visa_number,''), COALESCE(g.visa_number_enc,''),
		COALESCE(g.birth_date,''), COALESCE(g.birth_date_enc,''),
		COALESCE(g.res_street,''), COALESCE(g.res_street_enc,''),
		COALESCE(g.res_city,''), COALESCE(g.res_city_enc,''),
		COALESCE(g.signature_png,''), COALESCE(g.signature_png_enc,'')
		FROM guest g
		WHERE g.reservation_id = ANY($1) AND g.archived_at IS NULL
		ORDER BY g.reservation_id, g.is_lead DESC, g.id`, ids)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var g guestRow
		var resID int64
		var stayFrom, stayTo, surname, first, resCountry, purpose, note string
		var docP, docE, visaP, visaE, birthP, birthE, streetP, streetE, cityP, cityE, sigP, sigE string
		if err := rows.Scan(&g.id, &resID, &g.nationality, &g.submitState, &g.manualFiledAt,
			&g.submittedAt, &g.identityVerifiedAt, &stayFrom, &stayTo,
			&surname, &first, &resCountry, &purpose, &note,
			&docP, &docE, &visaP, &visaE, &birthP, &birthE, &streetP, &streetE, &cityP, &cityE,
			&sigP, &sigE); err != nil {
			return nil, nil, err
		}
		if unreadable[resID] {
			continue
		}
		pairs := [][2]string{{docP, docE}, {visaP, visaE}, {birthP, birthE}, {streetP, streetE}, {cityP, cityE}, {sigP, sigE}}
		vals := make([]string, len(pairs))
		badToken := false
		for i, p := range pairs {
			v, err := fields.value(p[0], p[1])
			if err != nil {
				if errors.Is(err, secure.ErrInvalidToken) {
					unreadable[resID] = true
					badToken = true
					break
				}
				return nil, nil, err
			}
			vals[i] = v
		}
		if badToken {
			continue
		}
		g.row = validation.GuestRow{
			Surname: surname, FirstName: first, BirthDate: vals[2], Nationality: g.nationality,
			DocNumber: vals[0], VisaNumber: vals[1], ResStreet: vals[3], ResCity: vals[4],
			ResCountry: resCountry, Purpose: purpose, Note: note,
			StayFrom: stayFrom, StayTo: stayTo, SignaturePNG: vals[5],
		}
		out[resID] = append(out[resID], g)
	}
	return out, unreadable, rows.Err()
}
