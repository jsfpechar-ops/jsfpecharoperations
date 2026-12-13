package cleaning

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
)

// cardRow is one cleaning on the cleaner action card.
type cardRow struct {
	EventID                int64
	Property, Date, Window string
	Code, Instructions     string
	State, StateLabel      string
	Action                 string
	CanStart, CanReady     bool
	Revision               int64
}

// cardPage is everything cleaner_card.html reads.
type cardPage struct {
	Lang, Notice, Token string
	T                   map[string]string
	Rows                []cardRow
}

// turnoverEditWindow is the Prague-local window the cleaner card shows: today
// through the next seven days. The card's GET and the tap POST both filter on it.
func turnoverEditWindow(at time.Time) (start, end string) {
	d := today(at)
	return iso(d), iso(d.AddDate(0, 0, 8))
}

// cleanerCard builds the zero-login action card for the share's cleanings from
// today through the next seven days.
func cleanerCard(ctx context.Context, pool *pgxpool.Pool, p *payload, lang, token string, at time.Time, notice string) (cardPage, error) {
	start, end := turnoverEditWindow(at)
	var list []*cleaningItem
	ids := []int64{}
	for _, c := range p.Cleanings {
		if c.Date >= start && c.Date < end {
			list = append(list, c)
			ids = append(ids, c.EventID)
		}
	}
	states, err := TurnoverStates(ctx, pool, ids)
	if err != nil {
		return cardPage{}, err
	}
	pg := cardPage{Lang: lang, Token: token, T: map[string]string{}}
	for key := range turnoverCopy["en"] {
		pg.T[key] = turnoverText(lang, key)
	}
	switch notice {
	case "saved":
		pg.Notice = pg.T["saved"]
	case "note":
		pg.Notice = pg.T["note_required"]
	case "stale":
		pg.Notice = pg.T["stale"]
	}
	for _, c := range list {
		state, ok := states[c.EventID]
		if !ok {
			state = TurnoverScheduled
		}
		pg.Rows = append(pg.Rows, cardRow{
			EventID: c.EventID, Property: c.Property, Date: cdate(lang, c.Date), Window: window(lang, itemOf(c)),
			Code: c.Code, Instructions: c.Instructions,
			State: state, StateLabel: turnoverText(lang, "state_"+state),
			Action:   "/cleaning/shared/" + url.PathEscape(token) + "/events/" + strconv.FormatInt(c.EventID, 10) + "/turnover?lang=" + url.QueryEscape(lang),
			CanStart: state == TurnoverScheduled, CanReady: state != TurnoverReady,
			Revision: c.Revision,
		})
	}
	return pg, nil
}

// parseTurnoverRevision reads the revision the cleaner's page showed. A missing or
// malformed value is refused rather than read as zero.
func parseTurnoverRevision(raw string) (int64, bool) {
	n, err := strconv.ParseInt(raw, 10, 64)
	return n, err == nil && n >= 0
}

// scheduleRow is one cleaning on the read-only schedule view.
type scheduleRow struct {
	Property, Date, Window string
	Code, Instructions     string
}

// schedulePage is everything cleaner_schedule.html reads.
type schedulePage struct {
	Lang, Token string
	T           map[string]string
	Rows        []scheduleRow
}

func schedulePageOf(p *payload, lang, token string) schedulePage {
	pg := schedulePage{Lang: lang, Token: token, T: map[string]string{}}
	for key := range turnoverCopy["en"] {
		pg.T[key] = turnoverText(lang, key)
	}
	for _, c := range p.Cleanings {
		pg.Rows = append(pg.Rows, scheduleRow{
			Property: c.Property, Date: cdate(lang, c.Date), Window: window(lang, itemOf(c)),
			Code: c.Code, Instructions: c.Instructions,
		})
	}
	return pg
}

func renderSchedule(pg schedulePage) (string, error) {
	var b bytes.Buffer
	if err := tmpl.ExecuteTemplate(&b, "cleaner_schedule.html", pg); err != nil {
		return "", err
	}
	return b.String(), nil
}

func renderCard(pg cardPage) (string, error) {
	var b bytes.Buffer
	if err := tmpl.ExecuteTemplate(&b, "cleaner_card.html", pg); err != nil {
		return "", err
	}
	return b.String(), nil
}

// SharedTurnoverHandler serves POST /cleaning/shared/{token}/events/{id}/turnover:
// one cleaner tap. The share token is the only credential, as on the page itself.
func SharedTurnoverHandler(pool *pgxpool.Pool, getenv func(string) string, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := now()
		token := r.PathValue("token")
		_, ids, ok, err := sharedLink(r.Context(), pool, token, at)
		if err != nil {
			serverError(w)
			return
		}
		if !ok {
			writeDetail(w, http.StatusNotFound, "Not Found")
			return
		}
		eventID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeDetail(w, http.StatusUnprocessableEntity, "Unprocessable Entity")
			return
		}
		if !parseLimitedForm(w, r) {
			return
		}
		setPrivate(w)
		revision, ok := parseTurnoverRevision(r.PostFormValue("revision"))
		if !ok {
			turnoverRedirect(w, r, token, hostweb.Lang(r), eventID, "stale")
			return
		}
		_, found, err := SetTurnoverIfRevision(r.Context(), pool, getenv, ids, eventID,
			r.PostFormValue("action"), r.PostFormValue("note"), revision, at)
		switch {
		case errors.Is(err, errTurnoverAction):
			writeDetail(w, http.StatusUnprocessableEntity, "Unprocessable Entity")
		case errors.Is(err, errTurnoverNote):
			turnoverRedirect(w, r, token, hostweb.Lang(r), eventID, "note")
		case errors.Is(err, errTurnoverStale):
			turnoverRedirect(w, r, token, hostweb.Lang(r), eventID, "stale")
		case err != nil:
			serverError(w)
		case !found:
			writeDetail(w, http.StatusNotFound, "Not Found")
		default:
			turnoverRedirect(w, r, token, hostweb.Lang(r), eventID, "saved")
		}
	}
}

func turnoverRedirect(w http.ResponseWriter, r *http.Request, token, lang string, eventID int64, notice string) {
	loc := "/cleaning/shared/" + url.PathEscape(token) + "?lang=" + url.QueryEscape(lang) +
		"&notice=" + notice + "#turnover-" + strconv.FormatInt(eventID, 10)
	http.Redirect(w, r, loc, http.StatusSeeOther)
}
