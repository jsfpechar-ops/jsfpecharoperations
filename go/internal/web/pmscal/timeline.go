package pmscal

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/team"
)

// TimelineBar is one stay that overlaps the timeline window.
type TimelineBar struct {
	ReservationID int64
	ApartmentID   int64
	Channel       string
	Summary       string
	DateFrom      string
	DateTo        string
	Compliance    string
	InboxThreadID int64
}

// TimelineSegment places a bar on the day grid. StartCol and Span are day offsets from the window start.
type TimelineSegment struct {
	TimelineBar
	StartCol     int
	Span         int
	ChannelClass string
}

// TimelineRow is one owned apartment on the multi-property timeline.
type TimelineRow struct {
	ApartmentID   int64
	Name          string
	CategoryID    int64
	CategoryTitle string
	Segments      []TimelineSegment
	Prices        []int64
}

// TimelineGroup collects the timeline rows of one space category. Other marks the
// uncategorised group, which is rendered last.
type TimelineGroup struct {
	CategoryID int64
	Title      string
	Other      bool
	Rows       []TimelineRow
}

// TimelineStore is optionally implemented by PGStore to load every owned stay in one query.
type TimelineStore interface {
	LoadTimelineBars(ctx context.Context, ownerID int64, from, to string) ([]TimelineBar, error)
}

var _ TimelineStore = (*PGStore)(nil)

// LoadTimelineBars returns the active stays of every owned apartment that have at least one
// night between from and to (both YYYY-MM-DD, inclusive). Compliance is derived from the
// guests' submit_state; channel is derived from the reservation source.
func (s *PGStore) LoadTimelineBars(ctx context.Context, ownerID int64, from, to string) ([]TimelineBar, error) {
	rows, err := s.Pool.Query(ctx, `SELECT r.id, r.apartment_id,
		COALESCE(NULLIF(TRIM(src.ota_name), ''), r.source) AS channel_source,
		r.date_from, r.date_to, COALESCE(r.summary, ''),
		COALESCE((SELECT string_agg(g.submit_state, ',') FROM guest g WHERE g.reservation_id = r.id AND g.archived_at IS NULL), ''),
		COALESCE((SELECT t.id FROM inbox_thread t WHERE t.owner_user_id = $1 AND t.reservation_id = r.id ORDER BY t.id DESC LIMIT 1), 0)
		FROM reservation r
		JOIN apartment a ON a.id = r.apartment_id
		LEFT JOIN reservation_external_source src ON src.reservation_id = r.id
		WHERE a.owner_user_id = $1 AND a.archived_at IS NULL AND r.archived_at IS NULL AND r.status = 'active'
		AND r.date_from <= $3 AND r.date_to > $2
		ORDER BY r.apartment_id, r.date_from, r.id`, ownerID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TimelineBar
	for rows.Next() {
		var b TimelineBar
		var source, states string
		if err := rows.Scan(&b.ReservationID, &b.ApartmentID, &source, &b.DateFrom, &b.DateTo, &b.Summary, &states, &b.InboxThreadID); err != nil {
			return nil, err
		}
		b.Channel = channelBadge(source)
		b.Compliance = complianceOf(states)
		out = append(out, b)
	}
	return out, rows.Err()
}

// channelClass maps a channel badge to the CSS class that colours its stay bar.
func channelClass(badge string) string {
	switch badge {
	case "ABB":
		return "is-airbnb"
	case "BDC":
		return "is-booking"
	case "EXP":
		return "is-expedia"
	case "Direct":
		return "is-direct"
	default:
		return "is-other"
	}
}

// GroupTimeline groups rows by space category, sorted by category title with the
// uncategorised group last. Rows keep their order inside each group.
func GroupTimeline(rows []TimelineRow) []TimelineGroup {
	var groups []TimelineGroup
	index := map[int64]int{}
	for _, r := range rows {
		i, ok := index[r.CategoryID]
		if !ok {
			i = len(groups)
			index[r.CategoryID] = i
			groups = append(groups, TimelineGroup{CategoryID: r.CategoryID, Title: r.CategoryTitle, Other: r.CategoryID == 0})
		}
		groups[i].Rows = append(groups[i].Rows, r)
	}
	sort.SliceStable(groups, func(i, j int) bool {
		if groups[i].Other != groups[j].Other {
			return groups[j].Other
		}
		return groups[i].Title < groups[j].Title
	})
	return groups
}

// channelBadge maps a reservation OTA name or source to the badge shown on the timeline.
func channelBadge(source string) string {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "booking", "booking.com", "bdc", "bookingcom", "booking_com":
		return "BDC"
	case "airbnb", "abb":
		return "ABB"
	case "vrbo", "vrb", "homeaway":
		return "VRB"
	case "expedia", "exp":
		return "EXP"
	default:
		return "Direct"
	}
}

// complianceOf folds the comma-joined guest submit_state values into one UbyPort dot:
// done when every guest is sent, accepted, or not_required; action when a guest is
// in an unexpected state; attention while submission is pending, ready, or in flight
// (or no guest is on the stay yet).
func complianceOf(states string) string {
	if states == "" {
		return "attention"
	}
	allDone := true
	for _, st := range strings.Split(states, ",") {
		switch st {
		case "accepted", "sent", "not_required":
		case "pending", "ready", "sending":
			allDone = false
		default:
			return "action"
		}
	}
	if allDone {
		return "done"
	}
	return "attention"
}

// BuildTimeline places bars on a days-wide grid that starts at from. Bars that start
// before the window are clipped to column 0; bars that end after it are clipped to the last column.
func BuildTimeline(apts []Apartment, bars []TimelineBar, from time.Time, days int) []TimelineRow {
	base := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC)
	windowStart := base.Format(time.DateOnly)
	rows := make([]TimelineRow, 0, len(apts))
	index := make(map[int64]int, len(apts))
	for _, a := range apts {
		index[a.ID] = len(rows)
		rows = append(rows, TimelineRow{ApartmentID: a.ID, Name: a.Name, CategoryID: a.CategoryID, CategoryTitle: a.CategoryTitle})
	}
	for _, b := range bars {
		i, ok := index[b.ApartmentID]
		if !ok {
			continue
		}
		start := 0
		if b.DateFrom > windowStart {
			start = dayOffset(base, b.DateFrom)
		}
		end := dayOffset(base, b.DateTo)
		if end > days {
			end = days
		}
		if end <= start {
			continue
		}
		rows[i].Segments = append(rows[i].Segments, TimelineSegment{TimelineBar: b, StartCol: start, Span: end - start, ChannelClass: channelClass(b.Channel)})
	}
	return rows
}

func dayOffset(base time.Time, day string) int {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return 0
	}
	return int(t.Sub(base) / (24 * time.Hour))
}

// AssignUnitHandler handles POST /calendar/assign-unit. The move, its audit row and both
// units' availability are handled by pms.AssignReservationUnit.
func AssignUnitHandler(deps CalendarDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		sc, ok := deps.scope(w, r, at)
		if !ok {
			return
		}
		if !team.Can(sc.host.RoleOrOwner(), team.PermStaysWrite) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		resID, err := strconv.ParseInt(strings.TrimSpace(r.PostForm.Get("reservation_id")), 10, 64)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		aptID, err := strconv.ParseInt(strings.TrimSpace(r.PostForm.Get("apartment_id")), 10, 64)
		target, owned := ownedApartment(sc.apts, aptID)
		if err != nil || !owned {
			http.NotFound(w, r)
			return
		}
		// Enforce property scope on the SOURCE unit as well as the TARGET unit.
		if len(sc.host.AllowedApartmentIDs) > 0 && deps.Pool != nil {
			var srcAptID int64
			err := deps.Pool.QueryRow(r.Context(), `SELECT r.apartment_id FROM reservation r
				JOIN apartment a ON a.id = r.apartment_id
				WHERE r.id = $1 AND a.owner_user_id = $2 AND r.archived_at IS NULL`,
				resID, sc.host.Workspace.ID).Scan(&srcAptID)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			if !sc.host.CanAccessApartment(srcAptID) {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
		}
		if !deps.csrfOK(w, r, at) {
			return
		}
		err = pms.AssignReservationUnitScoped(r.Context(), deps.Pool, sc.host.Workspace.ID, resID, target.ID, sc.host.Account.ID, sc.host.Account.Username, sc.host.AllowedApartmentIDs, at)
		switch {
		case err == nil:
		case errors.Is(err, pms.ErrForbidden):
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		case errors.Is(err, pms.ErrNotFound):
			http.NotFound(w, r)
			return
		case errors.Is(err, pms.ErrUnitOverlap), errors.Is(err, pms.ErrUnitBlocked), errors.Is(err, pms.ErrFiledStayLocked), errors.Is(err, pms.ErrReservationMoved):
			http.Error(w, "Conflict", http.StatusConflict)
			return
		default:
			log.Printf("calendar assign unit: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/calendar?apartment_id=%d", target.ID), http.StatusSeeOther)
	}
}
