package hostweb

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/validation"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/stays"
)

const (
	maxPropertyRails = 5
	maxCardsPerRail  = 5
)

// railCard is one compact stay card inside a phone per-property horizontal rail.
type railCard struct {
	Row    stays.Row
	Label  string
	Nights int
	Kind   string // "today" | "tomorrow" | "leaves" | "in_house" | "upcoming"
	Urgent bool
}

// propertyRail is one property's swipeable horizontal stay carousel on phone.
type propertyRail struct {
	ID           int64
	Name         string
	CalendarHref string
	MoreHref     string
	Cards        []railCard
	HasMore      bool
	TotalStays   int
	urgent       bool
	bestRank     int
	soonestISO   string
	origIdx      int
}

// desktopStayRow is one row in the desktop Today / Next 7 days table.
type desktopStayRow struct {
	Row      stays.Row
	Nights   int
	Arriving bool
	InToday  bool
	DateISO  string
}

func buildPropertyRails(apts []apartmentRow, rows []stays.Row, today time.Time) (rails []propertyRail, totalActive int) {
	todayISO := today.Format("2006-01-02")
	tomorrowISO := today.AddDate(0, 0, 1).Format("2006-01-02")

	byApt := make(map[int64][]stays.Row)
	for _, r := range rows {
		if r.Reservation.Status != "" && r.Reservation.Status != "active" {
			continue
		}
		// Keep in-house, departing today, or upcoming stays.
		to := strings.TrimSpace(r.Reservation.DateTo)
		from := strings.TrimSpace(r.Reservation.DateFrom)
		if to != "" && to < todayISO && from < todayISO {
			continue
		}
		byApt[r.Reservation.ApartmentID] = append(byApt[r.Reservation.ApartmentID], r)
	}

	var all []propertyRail
	for idx, a := range apts {
		if !a.Active {
			continue
		}
		totalActive++
		aptRows := byApt[a.ID]

		rail := propertyRail{
			ID:           a.ID,
			Name:         a.Name,
			CalendarHref: fmt.Sprintf("/?cal_view=calendar&cal_property=%d", a.ID),
			MoreHref:     fmt.Sprintf("/reservations?apartment=%d", a.ID),
			TotalStays:   len(aptRows),
			bestRank:     99,
			soonestISO:   "9999-99-99",
			origIdx:      idx,
		}

		cards := make([]railCard, 0, len(aptRows))
		for _, r := range aptRows {
			from := strings.TrimSpace(r.Reservation.DateFrom)
			to := strings.TrimSpace(r.Reservation.DateTo)
			kind := railStayKind(from, to, todayISO, tomorrowISO)
			rank := railKindPriority(kind)
			urg := railStayUrgent(r, today)
			if urg {
				rail.urgent = true
			}
			if rank < rail.bestRank {
				rail.bestRank = rank
			}
			evDate := from
			if kind == "leaves" && to != "" {
				evDate = to
			}
			if evDate != "" && evDate < rail.soonestISO {
				rail.soonestISO = evDate
			}
			cards = append(cards, railCard{
				Row:    r,
				Label:  rowGuestLabel(r),
				Nights: todayNights(r.Reservation),
				Kind:   kind,
				Urgent: urg,
			})
		}

		sort.SliceStable(cards, func(i, j int) bool {
			ri, rj := railKindPriority(cards[i].Kind), railKindPriority(cards[j].Kind)
			if ri != rj {
				return ri < rj
			}
			if ri < 4 && cards[i].Urgent != cards[j].Urgent {
				return cards[i].Urgent
			}
			if cards[i].Row.Reservation.DateFrom != cards[j].Row.Reservation.DateFrom {
				return cards[i].Row.Reservation.DateFrom < cards[j].Row.Reservation.DateFrom
			}
			return cards[i].Row.Reservation.ID < cards[j].Row.Reservation.ID
		})

		if len(cards) > maxCardsPerRail {
			rail.Cards = cards[:maxCardsPerRail]
			rail.HasMore = true
		} else {
			rail.Cards = cards
		}
		all = append(all, rail)
	}

	sort.SliceStable(all, func(i, j int) bool {
		if all[i].urgent != all[j].urgent {
			return all[i].urgent
		}
		if all[i].bestRank != all[j].bestRank {
			return all[i].bestRank < all[j].bestRank
		}
		if all[i].soonestISO != all[j].soonestISO {
			return all[i].soonestISO < all[j].soonestISO
		}
		return all[i].origIdx < all[j].origIdx
	})

	if len(all) > maxPropertyRails {
		all = all[:maxPropertyRails]
	}
	return all, totalActive
}

// railKindPriority orders stays within a property rail so arriving guests
// (who drive police registration & reporting) always appear ahead of a
// departing check-out, while keeping check-out right beside them.
func railKindPriority(kind string) int {
	switch kind {
	case "today":
		return 0
	case "in_house":
		return 1
	case "tomorrow":
		return 2
	case "leaves":
		return 3
	default:
		return 4
	}
}

func railStayKind(from, to, todayISO, tomorrowISO string) string {
	switch {
	case from == todayISO:
		return "today"
	case to == todayISO:
		return "leaves"
	case from < todayISO && to > todayISO:
		return "in_house"
	case from == tomorrowISO:
		return "tomorrow"
	default:
		return "upcoming"
	}
}

func railStayUrgent(r stays.Row, today time.Time) bool {
	st := r.Progress.Status
	if st == "reported" || st == "not_required" {
		return false
	}
	if st == "failed" || r.Progress.Cell.Level == "overdue" || st == "incomplete" {
		return true
	}
	if st == "awaiting_guest" {
		if from, ok := validation.ParseISODate(r.Reservation.DateFrom); ok {
			return !from.After(today.AddDate(0, 0, 3))
		}
	}
	return false
}

// buildDesktopWindow builds the Today / Next 7 days desktop table rows.
// When rawWindow is empty, defaults to "today" if TodayRows is non-empty,
// otherwise auto-switches to "next7" so the desktop table stays useful.
func buildDesktopWindow(rows []stays.Row, todayRows []todayRow, rawWindow string, today time.Time) (window string, out []desktopStayRow) {
	todayISO := today.Format("2006-01-02")
	endISO := today.AddDate(0, 0, 7).Format("2006-01-02")

	switch strings.ToLower(strings.TrimSpace(rawWindow)) {
	case "today":
		window = "today"
	case "next7":
		window = "next7"
	default:
		if len(todayRows) > 0 {
			window = "today"
		} else {
			window = "next7"
		}
	}

	if window == "today" {
		out = make([]desktopStayRow, 0, len(todayRows))
		for _, tr := range todayRows {
			out = append(out, desktopStayRow{
				Row:      tr.Row,
				Nights:   tr.Nights,
				Arriving: tr.Arriving,
				InToday:  true,
				DateISO:  todayISO,
			})
		}
		return window, out
	}

	for _, r := range rows {
		if r.Reservation.Status != "" && r.Reservation.Status != "active" {
			continue
		}
		from := strings.TrimSpace(r.Reservation.DateFrom)
		to := strings.TrimSpace(r.Reservation.DateTo)
		arrInWin := from >= todayISO && from <= endISO
		depInWin := to >= todayISO && to <= endISO
		if !arrInWin && !depInWin {
			continue
		}
		evDate := from
		if !arrInWin {
			evDate = to
		}
		out = append(out, desktopStayRow{
			Row:      r,
			Nights:   todayNights(r.Reservation),
			Arriving: arrInWin,
			InToday:  evDate == todayISO,
			DateISO:  evDate,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].DateISO != out[j].DateISO {
			return out[i].DateISO < out[j].DateISO
		}
		if out[i].Arriving != out[j].Arriving {
			return out[i].Arriving
		}
		return out[i].Row.Reservation.ID < out[j].Row.Reservation.ID
	})
	return window, out
}

func calPropID(apts []apartmentRow, name string) int64 {
	for _, a := range apts {
		if a.Name == name && a.Active {
			return a.ID
		}
	}
	return 0
}

// barMeta returns a compact right-side badge ("2/2", "0/2", or "3n") for
// multi-night Gantt bars (span >= 2 columns) so stay pills stay left-anchored
// to arrival while feeling visually balanced across their full width.
func barMeta(rows []stays.Row, barURL string, colStart, colEnd int) string {
	if colEnd-colStart < 2 {
		return ""
	}
	id := barStayID(barURL)
	if id == 0 {
		return ""
	}
	for _, r := range rows {
		if r.Reservation.ID != id {
			continue
		}
		if r.Progress.Expected != nil && *r.Progress.Expected > 0 {
			return fmt.Sprintf("%d/%d", r.Progress.Filled, *r.Progress.Expected)
		}
		if r.Progress.Filled > 0 {
			return fmt.Sprintf("%d", r.Progress.Filled)
		}
		if n := todayNights(r.Reservation); n > 0 {
			return fmt.Sprintf("%dn", n)
		}
		return ""
	}
	return ""
}

// barDisplayLabel strips a trailing " · N" guest count when barMeta already
// renders the guest/form counter on the right edge of the Gantt bar.
func barDisplayLabel(label, meta string) string {
	if meta == "" {
		return label
	}
	if idx := strings.LastIndex(label, " · "); idx > 0 {
		tail := strings.TrimSpace(label[idx+len(" · "):])
		if len(tail) > 0 && tail[0] >= '0' && tail[0] <= '9' {
			return label[:idx]
		}
	}
	return label
}

func barStayID(barURL string) int64 {
	const prefix = "/reservations/"
	i := strings.Index(barURL, prefix)
	if i < 0 {
		return 0
	}
	rest := barURL[i+len(prefix):]
	end := 0
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0
	}
	var id int64
	for j := 0; j < end; j++ {
		id = id*10 + int64(rest[j]-'0')
	}
	return id
}
