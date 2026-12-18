package guest

// Brief 1722: POST party size, lead headcount change, add another guest slot.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/calendar"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/clientip"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/headcount"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/turnstile"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/stays"
)

const maxGuests = 60
const maxLeadChanges = 6

const (
	codeSaved        = "saved"
	codeUnchanged    = "unchanged"
	codeHostSet      = "host_set"
	codeStayGone     = "stay_gone"
	codeOutOfRange   = "out_of_range"
	codeAboveCeiling = "above_ceiling"
	codeBelowFloor   = "below_floor"
	codeAfterCutoff  = "after_cutoff"
	codeLowered      = "lowered"
	codeRestored     = "restored"
	codeStale        = "stale"
	codeTooMany      = "too_many"
	codeFeatureOff   = "feature_off"
)

var acceptedDeclared = map[string]bool{codeSaved: true, codeUnchanged: true, codeHostSet: true}

type partyDeps struct {
	pool   *pgxpool.Pool
	getenv func(string) string
	now    func() time.Time
	hooks  CompletionHooks
}

// afterLeadChange mirrors headcount.change_by_lead_in after a real lowered or restored change:
// submit the stay if complete, then the completion pair. It never fails the request.
func (d partyDeps) afterLeadChange(ctx context.Context, apartmentID, resID int64) {
	if err := guestFormSubmitStayIfComplete(ctx, d.pool, d.getenv, d.now, apartmentID, resID); err != nil {
		log.Printf("party submit stay %d: %v", resID, err)
	}
	runCompletion(ctx, d.hooks, apartmentID, resID)
}

// RegisterParty wires the three guest POST routes (dormant until UBYHOST_GO_PATHS).
func RegisterParty(mux *http.ServeMux, pool *pgxpool.Pool, getenv func(string) string, now func() time.Time, wrap func(string, http.HandlerFunc) http.Handler, hooks CompletionHooks) {
	d := partyDeps{pool: pool, getenv: getenv, now: now, hooks: hooks}
	mux.Handle("POST /l/{token}/{reservation_id}/party", wrap("POST /l/{token}/{reservation_id}/party", WithPOSTCSRF(getenv, now, partySizeHandler(d))))
	mux.Handle("POST /l/{token}/{reservation_id}/count", wrap("POST /l/{token}/{reservation_id}/count", WithPOSTCSRF(getenv, now, leadCountHandler(d))))
	mux.Handle("POST /l/{token}/{reservation_id}/another", wrap("POST /l/{token}/{reservation_id}/another", WithPOSTCSRF(getenv, now, addAnotherHandler(d))))
	mux.Handle("POST /l/{token}/{reservation_id}/confirm-registration", wrap("POST /l/{token}/{reservation_id}/confirm-registration", WithPOSTCSRF(getenv, now, confirmRegistrationHandler(d))))
}

func parsePartyPath(w http.ResponseWriter, r *http.Request) (token string, resID int64, ok bool) {
	token = strings.TrimSpace(r.PathValue("token"))
	resID, err := strconv.ParseInt(r.PathValue("reservation_id"), 10, 64)
	if token == "" || err != nil {
		http.NotFound(w, r)
		return "", 0, false
	}
	return token, resID, true
}

func headcountLeadLive(getenv func(string) string) bool {
	v := strings.TrimSpace(strings.ToLower(getenv("UBYHOST_HEADCOUNT_LEAD_LIVE")))
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

func partyMailEnabled(getenv func(string) string) bool {
	v := strings.TrimSpace(strings.ToLower(getenv("UBYHOST_MAIL_ENABLED")))
	if v == "0" || v == "false" || v == "no" || v == "off" {
		return false
	}
	return mailEnabled(getenv)
}

func partyRequireClaim(w http.ResponseWriter, r *http.Request, d partyDeps, apartment *Apartment, stay *partyStay, token, lang string, resID int64) bool {
	if !partyMailEnabled(d.getenv) {
		return false
	}
	acc := guestAccess{pool: d.pool, getenv: d.getenv, now: d.now}
	if acc.hostOwns(r.Context(), r, apartment.OwnerUserID) {
		return false
	}
	row, err := EnsureClaimRow(r.Context(), d.pool, resID, isoNow(d.now()))
	if err != nil {
		log.Printf("party claim session: %v", err)
		http.Error(w, "server error", http.StatusInternalServerError)
		return true
	}
	if !GuestAccessOpen(stay.status, row.guestAccessLock) {
		acc.unavailable(w, r, lang, "stay_gone", http.StatusNotFound, token, resID, nil)
		return true
	}
	if row.state != claimStateClaimed || !DeviceHoldsClaim(r, d.getenv, resID, row.tokenVersion) {
		redirectGuest(w, r, d.getenv, guestLink(token, resID, lang)+langQuery(lang), lang)
		return true
	}
	return false
}

// redirectGuest is guest.py _with_lang(RedirectResponse(...)): the language
// rides in the URL and is remembered in the cookie.
func redirectGuest(w http.ResponseWriter, r *http.Request, getenv func(string) string, loc, lang string) {
	if lang != "" {
		WithLang(w, getenvOr(getenv), lang)
	}
	http.Redirect(w, r, loc, http.StatusSeeOther)
}

type partyStay struct {
	id, apartmentID, ownerID int64
	status                   string
	archivedAt               string
	assignment               string
	override                 *int64
	declared                 *int64
	reduced                  *int64
	dateFrom                 string
	dateTo                   string
	checkinHour              string
	leadChanges              int64
	leadReducedFrom          *int64
}

func (d partyDeps) loadPartyStay(ctx context.Context, token string, resID int64) (*partyStay, bool, error) {
	var s partyStay
	err := d.pool.QueryRow(ctx, `SELECT r.id, r.apartment_id, COALESCE(a.owner_user_id,0),
		COALESCE(r.status,''), COALESCE(r.archived_at::text,''), COALESCE(r.unit_assignment_state, 'assigned'),
		r.expected_guests_override, r.declared_guests, r.lead_reduced_guests,
		COALESCE(r.date_from::text,''), COALESCE(r.date_to::text,''), COALESCE(a.checkin_hour::text,''),
		COALESCE(r.lead_reduced_changes,0), r.lead_reduced_from
		FROM reservation r
		JOIN apartment a ON a.id = r.apartment_id
		WHERE r.id = $1 AND a.permalink_token = $2
		  AND COALESCE(r.unit_assignment_state, 'assigned') = 'assigned'`,
		resID, token).Scan(&s.id, &s.apartmentID, &s.ownerID, &s.status, &s.archivedAt, &s.assignment,
		&s.override, &s.declared, &s.reduced, &s.dateFrom, &s.dateTo, &s.checkinHour, &s.leadChanges, &s.leadReducedFrom)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	return &s, err == nil, err
}

func (s partyStay) gone() bool {
	return s.status != "active" || s.archivedAt != "" || s.assignment == "unassigned"
}

type rowQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func liveGuestRows(ctx context.Context, q rowQuerier, resID int64) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT COUNT(*)::int FROM guest WHERE reservation_id = $1 AND archived_at IS NULL`, resID).Scan(&n)
	return n, err
}

func expectedCount(s partyStay) *int64 {
	return headcount.Expected(s.override, s.declared, s.reduced)
}

func (d partyDeps) applyDeclared(ctx context.Context, resID int64, count int) (string, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	code, err := d.applyDeclaredTx(ctx, tx, resID, count)
	if err != nil || code != codeSaved {
		return code, err
	}
	if err = tx.Commit(ctx); err != nil {
		return "", err
	}
	return codeSaved, nil
}

// applyDeclaredTx is applyDeclared's locked read, rules and declared-count write
// run inside the caller's transaction. It commits nothing.
func (d partyDeps) applyDeclaredTx(ctx context.Context, tx pgx.Tx, resID int64, count int) (string, error) {
	var err error
	var s partyStay
	err = tx.QueryRow(ctx, `SELECT r.id, r.apartment_id, COALESCE(a.owner_user_id,0),
		COALESCE(r.status,''), COALESCE(r.archived_at::text,''), COALESCE(r.unit_assignment_state, 'assigned'),
		r.expected_guests_override, r.declared_guests, r.lead_reduced_guests,
		COALESCE(r.date_from::text,''), COALESCE(a.checkin_hour::text,''),
		COALESCE(r.lead_reduced_changes,0), r.lead_reduced_from
		FROM reservation r
		JOIN apartment a ON a.id = r.apartment_id
		WHERE r.id = $1 FOR UPDATE OF r`, resID).Scan(&s.id, &s.apartmentID, &s.ownerID, &s.status, &s.archivedAt, &s.assignment,
		&s.override, &s.declared, &s.reduced, &s.dateFrom, &s.checkinHour, &s.leadChanges, &s.leadReducedFrom)
	if errors.Is(err, pgx.ErrNoRows) {
		return codeStayGone, nil
	}
	if err != nil {
		return "", err
	}
	if s.gone() {
		return codeStayGone, nil
	}
	if s.override != nil && *s.override != 0 {
		return codeHostSet, nil
	}
	if count < 1 {
		return codeOutOfRange, nil
	}
	if count > maxGuests {
		return codeAboveCeiling, nil
	}
	old := s.declared
	if old != nil && int(*old) == count {
		return codeUnchanged, nil
	}
	if s.reduced != nil && int(*s.reduced) == count {
		return codeUnchanged, nil
	}
	live, err := liveGuestRows(ctx, tx, resID)
	if err != nil {
		return "", err
	}
	if count < live {
		if live < 1 {
			live = 1
		}
		if count < live {
			return codeBelowFloor, nil
		}
	}
	if headcountLeadLive(d.getenv) && old != nil && count < int(ptrInt(expectedCount(s))) &&
		cutoffPassed(s.dateFrom, s.checkinHour, d.now()) {
		return codeAfterCutoff, nil
	}
	stamp := d.now().UTC().Format(time.RFC3339)
	if s.reduced != nil {
		_, err = tx.Exec(ctx, `UPDATE reservation SET declared_guests = $1, lead_reduced_guests = NULL,
			lead_reduced_from = NULL, lead_reduced_at = NULL, updated_at = $2 WHERE id = $3`,
			count, stamp, resID)
	} else {
		_, err = tx.Exec(ctx, `UPDATE reservation SET declared_guests = $1, updated_at = $2 WHERE id = $3`,
			count, stamp, resID)
	}
	if err != nil {
		return "", err
	}
	return codeSaved, nil
}

func ptrInt(p *int64) int {
	if p == nil {
		return 0
	}
	return int(*p)
}

func cutoffPassed(dateFrom, checkinHour string, now time.Time) bool {
	cutoff := leadCutoff(dateFrom, checkinHour)
	if cutoff.IsZero() {
		return true
	}
	return !now.Before(cutoff)
}

func leadCutoff(dateFrom, checkinHour string) time.Time {
	loc, err := time.LoadLocation("Europe/Prague")
	if err != nil {
		return time.Time{}
	}
	d, err := time.Parse("2006-01-02", strings.TrimSpace(dateFrom)[:min(10, len(strings.TrimSpace(dateFrom)))])
	if err != nil {
		return time.Time{}
	}
	hour := 0
	if checkinHour != "" {
		if h, err := strconv.Atoi(checkinHour); err == nil {
			hour = h
		}
	}
	return time.Date(d.Year(), d.Month(), d.Day(), hour, 0, 0, 0, loc)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func (d partyDeps) changeByLead(ctx context.Context, resID int64, count, shown int) (string, error) {
	if !headcountLeadLive(d.getenv) {
		return codeFeatureOff, nil
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var s partyStay
	err = tx.QueryRow(ctx, `SELECT r.id, r.apartment_id, COALESCE(a.owner_user_id,0),
		COALESCE(r.status,''), COALESCE(r.archived_at::text,''), COALESCE(r.unit_assignment_state, 'assigned'),
		r.expected_guests_override, r.declared_guests, r.lead_reduced_guests,
		COALESCE(r.date_from::text,''), COALESCE(a.checkin_hour::text,''),
		COALESCE(r.lead_reduced_changes,0), r.lead_reduced_from
		FROM reservation r
		JOIN apartment a ON a.id = r.apartment_id
		WHERE r.id = $1 FOR UPDATE OF r`, resID).Scan(&s.id, &s.apartmentID, &s.ownerID, &s.status, &s.archivedAt, &s.assignment,
		&s.override, &s.declared, &s.reduced, &s.dateFrom, &s.checkinHour, &s.leadChanges, &s.leadReducedFrom)
	if errors.Is(err, pgx.ErrNoRows) {
		return codeStayGone, nil
	}
	if err != nil {
		return "", err
	}
	cur := expectedCount(s)
	if s.gone() {
		return codeStayGone, nil
	}
	if cur == nil || count < 1 {
		return codeOutOfRange, nil
	}
	current := int(*cur)
	if count == current {
		return codeUnchanged, nil
	}
	if shown != current {
		return codeStale, nil
	}
	base := s.override
	if base == nil || *base == 0 {
		base = s.declared
	}
	baseVal := current
	if base != nil {
		baseVal = int(*base)
	}
	if count > baseVal {
		return codeAboveCeiling, nil
	}
	live, err := liveGuestRows(ctx, tx, resID)
	if err != nil {
		return "", err
	}
	if count < live {
		if live < 1 {
			live = 1
		}
		if count < live {
			return codeBelowFloor, nil
		}
	}
	changes := int(s.leadChanges)
	if count < current {
		if cutoffPassed(s.dateFrom, s.checkinHour, d.now()) {
			return codeAfterCutoff, nil
		}
		if changes >= maxLeadChanges {
			return codeTooMany, nil
		}
	}
	stamp := d.now().UTC().Format(time.RFC3339)
	if count == baseVal {
		_, err = tx.Exec(ctx, `UPDATE reservation SET lead_reduced_guests = NULL, lead_reduced_from = NULL,
			lead_reduced_at = NULL, lead_reduced_changes = $1, updated_at = $2 WHERE id = $3`,
			changes+1, stamp, resID)
	} else {
		_, err = tx.Exec(ctx, `UPDATE reservation SET lead_reduced_guests = $1, lead_reduced_from = $2,
			lead_reduced_at = $3, lead_reduced_changes = $4, updated_at = $3 WHERE id = $5`,
			count, baseVal, stamp, changes+1, resID)
	}
	if err != nil {
		return "", err
	}
	if err = tx.Commit(ctx); err != nil {
		return "", err
	}
	action := "reservation_headcount_restored"
	code := codeRestored
	if count < current {
		action = "reservation_headcount_lowered"
		code = codeLowered
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO audit (at, actor, action, detail, owner_user_id) VALUES ($1, $2, $3, $4, $5)`,
		d.now().UTC(), "guest", action, fmt.Sprintf("id=%d from=%d to=%d", resID, current, count), s.ownerID); err != nil {
		log.Printf("lead headcount audit %d: %v", resID, err)
	}
	return code, nil
}

func (d partyDeps) reservationExpected(ctx context.Context, resID int64) (filled int, expected *int, err error) {
	b := calendar.AlertStay{ID: resID}
	err = d.pool.QueryRow(ctx, `SELECT date_from::text, date_to::text, declared_guests,
		expected_guests_override, lead_reduced_guests FROM reservation WHERE id = $1`, resID).
		Scan(&b.DateFrom, &b.DateTo, &b.Declared, &b.Override, &b.Reduced)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil, err
	}
	if err != nil {
		return 0, nil, err
	}
	got, err := calendar.AlertProgresses(ctx, d.pool, d.getenv, []calendar.AlertStay{b}, d.now())
	if err != nil {
		return 0, nil, err
	}
	p, ok := got[resID]
	if !ok {
		return 0, nil, err
	}
	return p.Filled, p.Expected, nil
}

func partySizeHandler(d partyDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, resID, ok := parsePartyPath(w, r)
		if !ok {
			return
		}
		lang := langFromRequest(r)
		apartment, link, early := OpenLink(r, d.pool, token, lang)
		if early != nil {
			early.ServeHTTP(w, r)
			return
		}
		token = link
		gate := stayClaimDeps{pool: d.pool, getenv: d.getenv, now: d.now}
		if gate.pinRedirect(w, r, token, lang, resID) {
			return
		}
		stay, found, err := d.loadPartyStay(r.Context(), apartment.PermalinkToken, resID)
		if err != nil {
			http.Error(w, "server error", http.StatusInternalServerError)
			return
		}
		if !found || stay.gone() {
			http.NotFound(w, r)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if guestPostLimited(r.Context(), d.pool, d.getenv, r, apartment.PermalinkToken, "guest_party", d.now()) {
			guestAccess{pool: d.pool, getenv: d.getenv, now: d.now}.unavailable(w, r, lang, "rate_limited", http.StatusTooManyRequests, token, resID, nil)
			return
		}
		count, err := strconv.Atoi(strings.TrimSpace(r.FormValue("party_size")))
		if err != nil {
			count = 0
		}
		if !partyMailEnabled(d.getenv) {
			if count < 1 || count > maxGuests {
				redirectGuest(w, r, d.getenv, guestLink(token, resID, lang)+langQueryAmp(lang, "party_error=1"), lang)
				return
			}
			code, err := d.applyDeclared(r.Context(), resID, count)
			if err != nil {
				http.Error(w, "server error", http.StatusInternalServerError)
				return
			}
			loc := guestLink(token, resID, lang)
			if !acceptedDeclared[code] {
				loc += langQueryAmp(lang, "party_error=1")
			} else {
				loc += langQuery(lang)
			}
			redirectGuest(w, r, d.getenv, loc, lang)
			return
		}
		email := strings.TrimSpace(r.FormValue("guest_email"))
		claimRow, err := EnsureClaimRow(r.Context(), d.pool, resID, isoNow(d.now()))
		if err != nil {
			log.Printf("party ensure claim: %v", err)
			http.Error(w, "server error", http.StatusInternalServerError)
			return
		}
		resend := r.FormValue("resend") != ""
		hostOwned := (guestAccess{pool: d.pool, getenv: d.getenv, now: d.now}).hostOwns(r.Context(), r, apartment.OwnerUserID)
		if email != "" || (claimRow.state != claimStateClaimed && !hostOwned) {
			at := d.now()
			if claimTurnstileRequired(r.Context(), d.pool, d.getenv, r, apartment.PermalinkToken, at) {
				tsToken := r.PostFormValue("cf-turnstile-response")
				ok, verr := turnstile.Verifier{Pool: d.pool, Getenv: d.getenv, Now: d.now}.Verify(r.Context(), r, tsToken, "guest_claim")
				if verr != nil || !ok {
					redirectGuest(w, r, d.getenv, guestLink(token, resID, lang)+langQueryAmp(lang, "claim_error=bot"), lang)
					return
				}
			}
			claimKey := clientip.Key(r, d.getenv, "claim:"+apartment.PermalinkToken)
			if blocked, berr := rateBlocked(r.Context(), d.pool, "claim_start", claimKey, 10, pinWindowSec, at); berr != nil {
				log.Printf("party claim rate: %v", berr)
				http.Error(w, "server error", http.StatusInternalServerError)
				return
			} else if blocked {
				redirectGuest(w, r, d.getenv, guestLink(token, resID, lang)+langQueryAmp(lang, "claim_error=rate"), lang)
				return
			}
			_ = rateRecord(r.Context(), d.pool, "claim_start", claimKey, at)
			seed := stays.ClaimSeedDeps{Pool: d.pool, Getenv: d.getenv, Now: d.now}
			res := stays.SeedReservation{ID: stay.id, ApartmentID: stay.apartmentID, Status: stay.status}
			var legalEntityID *int64
			if apartment.LegalEntityID > 0 {
				id := apartment.LegalEntityID
				legalEntityID = &id
			}
			aptSeed := stays.SeedApartment{
				ID: apartment.ID, OwnerUserID: apartment.OwnerUserID,
				Name: Facility(apartment), PermalinkToken: apartment.PermalinkToken,
				LegalEntityID: legalEntityID,
			}
			ok, code, _, serr := stays.StartClaim(r.Context(), seed, res, aptSeed, email, count, langFromRequest(r), resend || claimRow.state == claimStateClaimed)
			if serr != nil {
				log.Printf("party start claim: %v", serr)
				http.Error(w, "server error", http.StatusInternalServerError)
				return
			}
			extra := "claim_sent=1"
			if !ok && code != "already_sent" {
				if code == "" {
					code = "bad_email"
				}
				extra = "claim_error=" + code
			}
			redirectGuest(w, r, d.getenv, guestLink(token, resID, lang)+langQueryAmp(lang, extra), lang)
			return
		}
		if partyRequireClaim(w, r, d, apartment, stay, token, lang, resID) {
			return
		}
		if count < 1 || count > maxGuests {
			redirectGuest(w, r, d.getenv, guestLink(token, resID, lang)+langQueryAmp(lang, "party_error=1"), lang)
			return
		}
		code, err := d.applyDeclared(r.Context(), resID, count)
		if err != nil {
			http.Error(w, "server error", http.StatusInternalServerError)
			return
		}
		loc := guestLink(token, resID, lang)
		if !acceptedDeclared[code] {
			loc += langQueryAmp(lang, "party_error=1")
		} else {
			loc += langQuery(lang)
		}
		redirectGuest(w, r, d.getenv, loc, lang)
	}
}

func leadCountHandler(d partyDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !headcountLeadLive(d.getenv) {
			http.NotFound(w, r)
			return
		}
		token, resID, ok := parsePartyPath(w, r)
		if !ok {
			return
		}
		lang := langFromRequest(r)
		apartment, link, early := OpenLink(r, d.pool, token, lang)
		if early != nil {
			early.ServeHTTP(w, r)
			return
		}
		if link != "" {
			token = link
		}
		gate := stayClaimDeps{pool: d.pool, getenv: d.getenv, now: d.now}
		if gate.pinRedirect(w, r, token, lang, resID) {
			return
		}
		stay, found, err := d.loadPartyStay(r.Context(), apartment.PermalinkToken, resID)
		if err != nil {
			http.Error(w, "server error", http.StatusInternalServerError)
			return
		}
		if !found || stay.gone() {
			http.NotFound(w, r)
			return
		}
		if guestPostLimited(r.Context(), d.pool, d.getenv, r, apartment.PermalinkToken, "guest_party", d.now()) {
			guestAccess{pool: d.pool, getenv: d.getenv, now: d.now}.unavailable(w, r, lang, "rate_limited", http.StatusTooManyRequests, token, resID, nil)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if !partyMailEnabled(d.getenv) {
			http.NotFound(w, r)
			return
		}
		if (guestAccess{pool: d.pool, getenv: d.getenv, now: d.now}).hostOwns(r.Context(), r, apartment.OwnerUserID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if partyRequireClaim(w, r, d, apartment, stay, token, lang, resID) {
			return
		}
		count, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("count")))
		shown, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("shown")))
		code, err := d.changeByLead(r.Context(), resID, count, shown)
		if err != nil {
			http.Error(w, "server error", http.StatusInternalServerError)
			return
		}
		if code == codeLowered || code == codeRestored {
			d.afterLeadChange(r.Context(), stay.apartmentID, resID)
		}
		redirectGuest(w, r, d.getenv, guestLink(token, resID, lang)+langQueryAmp(lang, "count="+url.QueryEscape(code)), lang)
	}
}

func addAnotherHandler(d partyDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, resID, ok := parsePartyPath(w, r)
		if !ok {
			return
		}
		lang := langFromRequest(r)
		apartment, link, early := OpenLink(r, d.pool, token, lang)
		if early != nil {
			early.ServeHTTP(w, r)
			return
		}
		if link != "" {
			token = link
		}
		gate := stayClaimDeps{pool: d.pool, getenv: d.getenv, now: d.now}
		if gate.pinRedirect(w, r, token, lang, resID) {
			return
		}
		stay, found, err := d.loadPartyStay(r.Context(), apartment.PermalinkToken, resID)
		if err != nil {
			http.Error(w, "server error", http.StatusInternalServerError)
			return
		}
		if !found || stay.gone() {
			http.NotFound(w, r)
			return
		}
		if guestPostLimited(r.Context(), d.pool, d.getenv, r, apartment.PermalinkToken, "guest_party", d.now()) {
			guestAccess{pool: d.pool, getenv: d.getenv, now: d.now}.unavailable(w, r, lang, "rate_limited", http.StatusTooManyRequests, token, resID, nil)
			return
		}
		if partyRequireClaim(w, r, d, apartment, stay, token, lang, resID) {
			return
		}
		if stay.override != nil && *stay.override != 0 {
			redirectGuest(w, r, d.getenv, guestLink(token, resID, lang)+langQuery(lang), lang)
			return
		}
		filled, expected, err := d.reservationExpected(r.Context(), resID)
		if err != nil {
			http.Error(w, "server error", http.StatusInternalServerError)
			return
		}
		current := filled
		if expected != nil {
			current = *expected
		}
		if current < 1 {
			current = 1
		}
		next := current + 1
		if next > maxGuests {
			next = maxGuests
		}
		_, _ = d.applyDeclared(r.Context(), resID, next)
		nowS := d.now().UTC().Format(time.RFC3339)
		_, _ = d.pool.Exec(r.Context(),
			`UPDATE reservation SET registration_completed_at = NULL, updated_at = $1 WHERE id = $2`,
			nowS, resID)
		redirectGuest(w, r, d.getenv, guestLink(token, resID, lang)+"/new"+langQuery(lang), lang)
	}
}
