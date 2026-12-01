package hostweb

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/calendar"
	hw "github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/stays"
)

//go:embed comfy_i18n.json
var comfyDashJSON []byte

func init() {
	extra := hw.Load(comfyDashJSON)
	for lang, kv := range extra {
		if dashStrings[lang] == nil {
			dashStrings[lang] = map[string]string{}
		}
		for k, v := range kv {
			dashStrings[lang][k] = v
		}
	}
}

const guestLinkNudgeKind = "guest_link_nudge"

func guestLinkNudgeSettingKey(owner int64) string {
	return fmt.Sprintf("dash_guest_link_nudge_dismissed:%d", owner)
}

func feedCreatedPragueDate(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, raw); err == nil {
			if layout == "2006-01-02" {
				return raw
			}
			return stays.PragueToday(t).Format("2006-01-02")
		}
	}
	if len(raw) >= 10 {
		return raw[:10]
	}
	return ""
}

func isNudgeSnoozed(raw string, today time.Time) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	dStr := feedCreatedPragueDate(raw)
	d, ok := pyDay(dStr)
	if !ok {
		return false
	}
	return !d.Before(today.AddDate(0, 0, -14))
}

func loadGuestLinkNudgeSnoozed(ctx context.Context, pool *pgxpool.Pool, owner int64, today time.Time) bool {
	var val *string
	err := pool.QueryRow(ctx, `SELECT value FROM settings WHERE key = $1`, guestLinkNudgeSettingKey(owner)).Scan(&val)
	if err != nil || val == nil {
		return false
	}
	return isNudgeSnoozed(*val, today)
}

func applyCalmNeedsYou(ctx context.Context, pool *pgxpool.Pool, owner int64, today time.Time, out *DashboardData) error {
	meta, err := calendar.LoadAptActivityMeta(ctx, pool, &owner)
	if err != nil {
		return err
	}
	dismissed, err := calendar.LoadDismissedAlertKeys(ctx, pool, &owner)
	if err != nil {
		return err
	}
	snoozed := loadGuestLinkNudgeSnoozed(ctx, pool, owner, today)
	out.NyLines, out.NyCount = calmNeedsYouLines(out.Rows, today, out.Lang, out.SetupBanner, out.filesByStay, meta, dismissed, snoozed)
	return nil
}

// calmNeedsYouLines applies the unified calm-notification rules on top of stayLine:
//   - Rule 1: stays with submitted guests (filled > 0) and failed/overdue UbyPort filing NEVER get suppressed.
//   - Host archive: empty stays dismissed via stay_dismissed:<id> are suppressed.
//   - iCal backfill cutoff: non-manual, non-demo unfilled stays whose date_from < earliest feed date are suppressed.
//   - Past unfilled horizon: unfilled stays whose date_to < today - 7d are suppressed.
//   - Root-cause collapse: for pre-live apartments (!HasActivity) with >=1 unfilled-form stay,
//     collapse those lines into ONE dismissible setup card.
func calmNeedsYouLines(
	rows []stays.Row,
	today time.Time,
	lang string,
	bannerShowing bool,
	files map[int64]bool,
	aptMeta map[int64]calendar.AptActivityMeta,
	dismissed map[string]bool,
	nudgeSnoozed bool,
) ([]nyLine, int) {
	t := func(key string, params map[string]any) string {
		return dashStrings.T(lang, key, params)
	}
	cutoff7 := today.AddDate(0, 0, -7)
	type candidate struct {
		line        nyLine
		aptID       int64
		unfilledNag bool
	}
	var cands []candidate
	covered := map[int64]bool{}
	unfilledByApt := map[int64]int{}

	for _, row := range rows {
		r := row.Reservation
		if covered[r.ID] {
			continue
		}
		hasGuests := row.Progress.Filled > 0 || len(row.Progress.Guests) > 0
		meta := aptMeta[r.ApartmentID]

		if !hasGuests {
			// Host-archived stay tombstone (Rule 1: only applies when !hasGuests).
			if dismissed[calendar.StayDismissedKey(r.ID)] {
				continue
			}
			// iCal backfill cutoff: ignore pre-connection historical bookings.
			if r.Source != "manual" && !isDemoStay(r) && meta.EarliestFeedDate != "" && r.DateFrom < meta.EarliestFeedDate {
				continue
			}
			// Past unfilled cutoff: ignore stays checked out > 7 days ago with 0 guests.
			if dep, okD := pyDay(r.DateTo); okD && dep.Before(cutoff7) {
				continue
			}
		}

		line, ok := stayLine(row, today, lang, t, files[r.ID])
		if !ok {
			continue
		}
		if !hasGuests && r.ID > 0 && line.Kind == "stay" {
			line.Archivable = true
		}
		covered[r.ID] = true
		unfilledNag := !hasGuests && (row.Progress.Status == "awaiting_guest" || row.Progress.Status == "incomplete") && !meta.HasActivity
		if unfilledNag {
			unfilledByApt[r.ApartmentID]++
		}
		cands = append(cands, candidate{line: line, aptID: r.ApartmentID, unfilledNag: unfilledNag})
	}

	collapsedApts := map[int64]bool{}
	nudgeStays := 0
	var collapsedAptIDs []int64
	for aptID, cnt := range unfilledByApt {
		if cnt >= 1 {
			collapsedApts[aptID] = true
			nudgeStays += cnt
			collapsedAptIDs = append(collapsedAptIDs, aptID)
		}
	}
	sort.Slice(collapsedAptIDs, func(i, j int) bool { return collapsedAptIDs[i] < collapsedAptIDs[j] })

	var lines []nyLine
	for _, c := range cands {
		if c.unfilledNag && collapsedApts[c.aptID] {
			continue
		}
		if bannerShowing && c.line.Kind == "setup" {
			continue
		}
		lines = append(lines, c.line)
	}

	if len(collapsedAptIDs) > 0 && !nudgeSnoozed {
		bodyKey := "needs_you.guest_link_nudge.body"
		if nudgeStays == 1 {
			bodyKey = "needs_you.guest_link_nudge.body.one"
		}
		lines = append(lines, nyLine{
			Kind:    guestLinkNudgeKind,
			Tone:    "amber",
			Text:    t("needs_you.guest_link_nudge.title", map[string]any{"stays": nudgeStays}),
			Subject: t(bodyKey, map[string]any{"count": nudgeStays}),
			Action:  t("needs_you.guest_link_nudge.action", nil),
			Href:    propertyGuestsURL(collapsedAptIDs[0]),
		})
	}

	toneRank := map[string]int{"red": 0, "amber": 1, "grey": 2}
	for i := 1; i < len(lines); i++ {
		for j := i; j > 0 && toneRank[lines[j].Tone] < toneRank[lines[j-1].Tone]; j-- {
			lines[j], lines[j-1] = lines[j-1], lines[j]
		}
	}
	return lines, len(lines)
}

// DismissGuestLinkNudgeHandler handles POST /dashboard/dismiss-guest-link-nudge.
func DismissGuestLinkNudgeHandler(pool *pgxpool.Pool, getenv func(string) string, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := now()
		if !hw.CSRF(w, r, getenv, at) {
			return
		}
		host, err := hw.Login(w, r, pool, getenv, at)
		if err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		if host == nil {
			return
		}
		key := guestLinkNudgeSettingKey(host.Workspace.ID)
		val := at.UTC().Format(time.RFC3339)
		if _, err := pool.Exec(r.Context(),
			`INSERT INTO settings (key, value) VALUES ($1, $2) ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
			key, val); err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/", http.StatusSeeOther)
	}
}

// DismissStayNotificationHandler handles POST /dashboard/dismiss-stay/{id}.
// It archives operational notifications for an empty stay by resolving open
// operational alerts and inserting a stay_dismissed tombstone.
//
// Hard Rule 1 (UBYPORT_CORE): stays with unfiled guests cannot be archived.
func DismissStayNotificationHandler(pool *pgxpool.Pool, getenv func(string) string, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := now()
		if !hw.CSRF(w, r, getenv, at) {
			return
		}
		host, err := hw.Login(w, r, pool, getenv, at)
		if err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		if host == nil {
			return
		}
		stayID, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
		if err != nil || stayID <= 0 {
			http.NotFound(w, r)
			return
		}
		ctx := r.Context()
		var aptID int64
		err = pool.QueryRow(ctx,
			`SELECT r.apartment_id
			 FROM reservation r
			 JOIN apartment a ON a.id = r.apartment_id
			 WHERE r.id = $1 AND a.owner_user_id IS NOT DISTINCT FROM $2`,
			stayID, host.Workspace.ID,
		).Scan(&aptID)
		if errors.Is(err, pgx.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}

		// Hard Rule 1 guard: never archive a stay with unfiled guests.
		var unfiled int
		if err := pool.QueryRow(ctx,
			`SELECT COUNT(*)
			 FROM guest
			 WHERE reservation_id = $1
			   AND archived_at IS NULL
			   AND submit_state NOT IN ('sent', 'not_required')`,
			stayID,
		).Scan(&unfiled); err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		fetch := r.Header.Get("X-Requested-With") == "fetch"
		if unfiled > 0 {
			if fetch {
				w.WriteHeader(http.StatusConflict)
				return
			}
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}

		stamp := at.UTC().Format("2006-01-02T15:04:05")
		if _, err := pool.Exec(ctx,
			`UPDATE alert
			 SET resolved_at = $1, user_dismissed = 1
			 WHERE reservation_id = $2
			   AND resolved_at IS NULL
			   AND kind IN ('deadline', 'headcount_mismatch', 'guest_incomplete_checkin')`,
			stamp, stayID,
		); err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		dedupeKey := calendar.StayDismissedKey(stayID)
		if _, err := pool.Exec(ctx,
			`INSERT INTO alert (level, kind, apartment_id, reservation_id, owner_user_id, dedupe_key, message, detail, created_at, resolved_at, user_dismissed)
			 SELECT 'info', 'stay_dismissed', $1, $2, $3, $4, 'Archived by host', '', $5, $5, 1
			 WHERE NOT EXISTS (
			     SELECT 1 FROM alert WHERE dedupe_key = $4 AND user_dismissed = 1
			 )`,
			aptID, stayID, host.Workspace.ID, dedupeKey, stamp,
		); err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		if fetch {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.Redirect(w, r, "/", http.StatusSeeOther)
	}
}
