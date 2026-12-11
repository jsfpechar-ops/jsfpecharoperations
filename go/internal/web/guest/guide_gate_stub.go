package guest

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billingjob"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/validation"
)

// StayGate is guest_guide_view._stay_gate: same door as the stay page before the guide renders.
func StayGate(r *http.Request, w http.ResponseWriter, pool *pgxpool.Pool, getenv func(string) string, now func() time.Time, token string, resID int64) (lang string, apt *GuideApartment, res *GuideReservation, done bool) {
	lang = Language(r)
	aptRow, link, early := OpenLink(r, pool, token, lang)
	if early != nil {
		early.ServeHTTP(w, r)
		return lang, nil, nil, true
	}
	sh := shellDeps{pool: pool, getenv: getenv, now: now}
	if requirePin(w, r, sh, link, lang, aptRow) {
		return lang, nil, nil, true
	}
	stay, code := stayReservationForGuest(r, pool, getenv, now, aptRow, link, resID)
	if code != 0 {
		guestAccess{pool: pool, getenv: getenv, now: now}.unavailable(w, r, lang, "stay_gone", code, link, 0, hardenedHeaders)
		return lang, nil, nil, true
	}
	row, err := EnsureClaimRow(r.Context(), pool, resID, isoNow(now()))
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return lang, nil, nil, true
	}
	if !guestStayReachable(r.Context(), pool, getenv, now, r, aptRow.ID, aptRow.OwnerUserID, stay, row) {
		guestAccess{pool: pool, getenv: getenv, now: now}.unavailable(w, r, lang, "stay_gone", http.StatusNotFound, link, 0, hardenedHeaders)
		return lang, nil, nil, true
	}
	if billingjob.MailEnabled() && !(guestAccess{pool: pool, getenv: getenv, now: now}).hostOwns(r.Context(), r, aptRow.OwnerUserID) {
		if row.state != claimStateClaimed || !DeviceHoldsClaim(r, getenv, resID, row.tokenVersion) {
			http.Redirect(w, r, stayHubURL(link, resID, lang), http.StatusSeeOther)
			return lang, nil, nil, true
		}
	}
	gApt := &GuideApartment{ID: aptRow.ID, OwnerUserID: aptRow.OwnerUserID, Name: aptRow.InternalName}
	gRes, err := guideReservationDates(r.Context(), pool, resID, aptRow.ID)
	if err != nil || gRes == nil {
		guestAccess{pool: pool, getenv: getenv, now: now}.unavailable(w, r, lang, "stay_gone", http.StatusNotFound, link, 0, hardenedHeaders)
		return lang, nil, nil, true
	}
	return lang, gApt, gRes, false
}

// stayReservationForGuest is guest.py _reservation_for_guest (permalink stay paths).
func stayReservationForGuest(r *http.Request, pool *pgxpool.Pool, getenv func(string) string, now func() time.Time, apt *Apartment, link string, resID int64) (*scStay, int) {
	hostOwned := (guestAccess{pool: pool, getenv: getenv, now: now}).hostOwns(r.Context(), r, apt.OwnerUserID)
	_, stay, code := LoadGuestStay(r.Context(), pool, link, resID, hostOwned, false)
	if code != 0 {
		return nil, code
	}
	if stay.source == "demo" && !hostOwned {
		return nil, http.StatusNotFound
	}
	return stay, 0
}

// guestStayReachable enforces guest.py _reservation_for_guest demo and reachback
// access bounds for permalink stay routes.
func guestStayReachable(ctx context.Context, pool *pgxpool.Pool, getenv func(string) string, now func() time.Time, r *http.Request, aptID, ownerUserID int64, stay *scStay, row scClaim) bool {
	if stay == nil || !GuestAccessOpen(stay.status, row.guestAccessLock) {
		return false
	}
	hostOwned := (guestAccess{pool: pool, getenv: getenv, now: now}).hostOwns(ctx, r, ownerUserID)
	if stay.source == "demo" {
		return hostOwned
	}
	if hostOwned {
		return true
	}
	pa, found := loadPickApartment(ctx, pool, aptID)
	if !found {
		return false
	}
	today := pragueTodayPick(now())
	visible, err := visibleReservations(ctx, pool, pa, today)
	if err != nil {
		return false
	}
	for _, v := range visible {
		if v.ID == stay.id {
			return true
		}
	}
	rd := pa.ReachbackDays
	reach := validation.NormaliseReachbackDays(&rd)
	cutoff := today.AddDate(0, 0, -int(reach)).Format("2006-01-02")
	if stay.dateTo < cutoff {
		return false
	}
	if !registrationComplete(ctx, pool, getenv, now, pickReservation{ID: stay.id, DateFrom: stay.dateFrom, DateTo: stay.dateTo}, today) {
		return true
	}
	if DeviceHoldsClaim(r, getenv, stay.id, row.tokenVersion) {
		return true
	}
	ownedIDs := ownedGuestIDs(r, getenv)
	if len(ownedIDs) > 0 {
		var ownedStay bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM guest WHERE reservation_id = $1 AND id = ANY($2))`, stay.id, ownedIDs).Scan(&ownedStay); err == nil && ownedStay {
			return true
		}
	}
	return false
}

func stayHubURL(token string, resID int64, lang string) string {
	return GuestLink(token, resID, LangQuery(lang, ""))
}

func guideReservationDates(ctx context.Context, pool *pgxpool.Pool, resID, aptID int64) (*GuideReservation, error) {
	var res GuideReservation
	err := pool.QueryRow(ctx, `SELECT id, COALESCE(date_from::text,''), COALESCE(date_to::text,'')
		FROM reservation WHERE id = $1 AND apartment_id = $2 AND archived_at IS NULL
		  AND COALESCE(unit_assignment_state, 'assigned') = 'assigned'`,
		resID, aptID).Scan(&res.ID, &res.DateFrom, &res.DateTo)
	if err != nil {
		return nil, err
	}
	return &res, nil
}
