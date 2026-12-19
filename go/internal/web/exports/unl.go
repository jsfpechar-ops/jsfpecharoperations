package exports

import (
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ubyport"
)

// stayUNLGuestsSQL loads the guests of one stay for the UNL file: not archived
// and not restricted, the same guest filter as the house book.
const stayUNLGuestsSQL = `SELECT g.* FROM guest g
	WHERE g.reservation_id = $1 AND g.archived_at IS NULL AND g.restricted_at IS NULL
	ORDER BY g.id`

// stayUNLReservationSQL reads the reservation dates used as stay fallback.
const stayUNLReservationSQL = `SELECT COALESCE(date_from, ''), COALESCE(date_to, '')
	FROM reservation WHERE id = $1`

// StayUNLHandler serves GET /reservations/{id}/ubyport.unl: the UbyPort UNL
// file for one stay, for manual upload when the filing is done by hand.
func StayUNLHandler(pool *pgxpool.Pool, getenv func(string) string, now func() time.Time) http.HandlerFunc {
	d := deps{pool, getenv, now}
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r, "id")
		if !ok {
			return
		}
		h, at, ok := d.begin(w, r, http.MethodGet)
		if !ok {
			return
		}
		if !identityVisible(h, nil) {
			backErr(w, r, fmt.Sprintf("/reservations/%d", id), "flash.error.identity_hidden_export", nil)
			return
		}
		ctx := r.Context()
		isOwned, apartmentID, err := owned(ctx, pool, ownedReservationSQL, id, h)
		if err != nil {
			serverError(w, err)
			return
		}
		if !isOwned {
			http.NotFound(w, r)
			return
		}
		apt, err := ubyport.LoadApartment(ctx, pool, apartmentID)
		if err != nil {
			serverError(w, err)
			return
		}
		if apt == nil {
			http.NotFound(w, r)
			return
		}
		var res ubyport.Reservation
		if err := pool.QueryRow(ctx, stayUNLReservationSQL, id).Scan(&res.DateFrom, &res.DateTo); err != nil {
			serverError(w, err)
			return
		}
		rows, _, err := queryRows(ctx, pool, stayUNLGuestsSQL, id)
		if err != nil {
			serverError(w, err)
			return
		}
		guests := make([]ubyport.Guest, 0, len(rows))
		for _, rw := range rows {
			if err := hydrate(getenv, rw); err != nil {
				serverError(w, err)
				return
			}
			guests = append(guests, ubyport.Guest{
				StayFrom:    rw.str("stay_from"),
				StayTo:      rw.str("stay_to"),
				Surname:     rw.str("surname"),
				FirstName:   rw.str("first_name"),
				BirthDate:   rw.str("birth_date"),
				Nationality: rw.str("nationality"),
				DocNumber:   rw.str("doc_number"),
				VisaNumber:  rw.str("visa_number"),
				ResStreet:   rw.str("res_street"),
				ResCity:     rw.str("res_city"),
				ResCountry:  rw.str("res_country"),
				Purpose:     rw.str("purpose"),
				Note:        rw.str("note"),
			})
		}
		body, err := ubyport.BuildUNL(apt.Apartment, res, guests, at)
		if err != nil {
			serverError(w, err)
			return
		}
		if err := audit(ctx, pool, h, at, "unl_exported", fmt.Sprintf("reservation=%d rows=%d", id, len(guests))); err != nil {
			serverError(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain; charset=windows-1250")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="ubyport-stay-%d.unl"`, id))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	}
}
