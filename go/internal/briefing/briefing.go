package briefing

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/deadlines"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/exceptions"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/telemetry"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/trustladder"
)

type ArrivalItem struct {
	ReservationID        int64  `json:"reservation_id"`
	ApartmentID          int64  `json:"apartment_id"`
	PropertyName         string `json:"property_name"`
	DateFrom             string `json:"date_from"`
	DateTo               string `json:"date_to"`
	ExpectedGuests       int    `json:"expected_guests"`
	RegisteredGuests     int    `json:"registered_guests"`
	RegistrationComplete bool   `json:"registration_complete"`
	ForeignGuests        int    `json:"foreign_guests"`
	ForeignSent          int    `json:"foreign_sent"`
	URL                  string `json:"url"`
}

type DailyBriefing struct {
	GeneratedAtUTC        string                 `json:"generated_at_utc"`
	TodayPrague           string                 `json:"today_prague"`
	HeadlineEN            string                 `json:"headline_en"`
	HeadlineCS            string                 `json:"headline_cs"`
	ArrivalsNext48h       []ArrivalItem          `json:"arrivals_next_48h"`
	CriticalCount         int                    `json:"critical_count"`
	OpenExceptionCount    int                    `json:"open_exception_count"`
	Exceptions            []exceptions.Exception `json:"exceptions"`
	ZeroTouchRatePct      float64                `json:"zero_touch_rate_pct"`
	TotalStays30d         int                    `json:"total_stays_30d"`
	GraduatableProperties int                    `json:"graduatable_properties"`
}

func FormatHeadlines(arrivals, critical, openExceptions, graduatable int) (en, cs string) {
	switch {
	case critical > 0:
		en = fmt.Sprintf("%d critical issue(s) need attention (%d open total), %d arrival(s) in the next 48h.", critical, openExceptions, arrivals)
		cs = fmt.Sprintf("%d kritický problém vyžaduje pozornost (celkem %d otevřených), %d příjezdů v příštích 48 h.", critical, openExceptions, arrivals)
	case openExceptions > 0:
		en = fmt.Sprintf("No critical issues. %d item(s) to review and %d arrival(s) in the next 48h.", openExceptions, arrivals)
		cs = fmt.Sprintf("Žádné kritické problémy. %d položek ke kontrole a %d příjezdů v příštích 48 h.", openExceptions, arrivals)
	case graduatable > 0:
		en = fmt.Sprintf("All clear — %d arrival(s) in the next 48h and %d property(ies) ready for Autopilot.", arrivals, graduatable)
		cs = fmt.Sprintf("Vše v pořádku — %d příjezdů v příštích 48 h a %d ubytování připraveno na Autopilot.", arrivals, graduatable)
	default:
		en = fmt.Sprintf("All clear — %d arrival(s) in the next 48h and 0 open exceptions.", arrivals)
		cs = fmt.Sprintf("Vše v pořádku — %d příjezdů v příštích 48 h a 0 otevřených upozornění.", arrivals)
	}
	return en, cs
}

func BuildDailyBriefing(ctx context.Context, pool *pgxpool.Pool, ownerID int64, now time.Time) (DailyBriefing, error) {
	if pool == nil {
		return DailyBriefing{}, errors.New("briefing: nil pool")
	}
	if ownerID <= 0 {
		return DailyBriefing{}, errors.New("briefing: invalid owner id")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	local := deadlines.LocalNow(now)
	today := local.Format("2006-01-02")
	cutoff := local.AddDate(0, 0, 2).Format("2006-01-02")

	rows, err := pool.Query(ctx, `
SELECT r.id, r.apartment_id, a.internal_name,
       substr(r.date_from, 1, 10), substr(r.date_to, 1, 10),
       COALESCE(r.expected_guests_override, r.declared_guests, 0),
       COALESCE(r.registration_completed_at, '') <> '',
       (SELECT COUNT(*) FROM guest g WHERE g.reservation_id = r.id AND g.archived_at IS NULL),
       (SELECT COUNT(*) FROM guest g WHERE g.reservation_id = r.id AND g.archived_at IS NULL AND UPPER(COALESCE(g.nationality,'')) NOT IN ('', 'CZE')),
       (SELECT COUNT(*) FROM guest g WHERE g.reservation_id = r.id AND g.archived_at IS NULL AND UPPER(COALESCE(g.nationality,'')) NOT IN ('', 'CZE') AND g.submit_state = 'sent')
FROM reservation r
JOIN apartment a ON a.id = r.apartment_id
WHERE a.owner_user_id = $1
  AND r.status = 'active' AND r.archived_at IS NULL
  AND COALESCE(r.source, '') <> 'demo'
  AND substr(r.date_from, 1, 10) >= $2
  AND substr(r.date_from, 1, 10) <= $3
ORDER BY substr(r.date_from, 1, 10) ASC, r.id ASC
LIMIT 30`, ownerID, today, cutoff)
	if err != nil {
		return DailyBriefing{}, fmt.Errorf("briefing: arrivals query: %w", err)
	}
	defer rows.Close()

	arrivals := []ArrivalItem{}
	for rows.Next() {
		var it ArrivalItem
		var expected, registered, foreign, foreignSent int64
		if err := rows.Scan(&it.ReservationID, &it.ApartmentID, &it.PropertyName,
			&it.DateFrom, &it.DateTo, &expected, &it.RegistrationComplete,
			&registered, &foreign, &foreignSent); err != nil {
			return DailyBriefing{}, fmt.Errorf("briefing: scan arrival: %w", err)
		}
		it.ExpectedGuests = int(expected)
		it.RegisteredGuests = int(registered)
		it.ForeignGuests = int(foreign)
		it.ForeignSent = int(foreignSent)
		it.URL = fmt.Sprintf("/reservations/%d", it.ReservationID)
		arrivals = append(arrivals, it)
	}
	if err := rows.Err(); err != nil {
		return DailyBriefing{}, fmt.Errorf("briefing: arrivals rows: %w", err)
	}

	excs, err := exceptions.ListUnified(ctx, pool, ownerID, 20)
	if err != nil {
		return DailyBriefing{}, fmt.Errorf("briefing: exceptions: %w", err)
	}
	critical := 0
	for _, ex := range excs {
		if ex.Severity == exceptions.SeverityCritical {
			critical++
		}
	}

	zt, err := telemetry.LiveZeroTouchSummary(ctx, pool, ownerID, 30, now)
	if err != nil {
		return DailyBriefing{}, fmt.Errorf("briefing: zero-touch: %w", err)
	}

	ladder, err := trustladder.PortfolioStatus(ctx, pool, ownerID, 30, now)
	if err != nil {
		return DailyBriefing{}, fmt.Errorf("briefing: trust ladder: %w", err)
	}
	graduatable := 0
	for _, p := range ladder.Properties {
		if p.CanGraduate {
			graduatable++
		}
	}

	en, cs := FormatHeadlines(len(arrivals), critical, len(excs), graduatable)

	return DailyBriefing{
		GeneratedAtUTC:        now.UTC().Format(time.RFC3339),
		TodayPrague:           today,
		HeadlineEN:            en,
		HeadlineCS:            cs,
		ArrivalsNext48h:       arrivals,
		CriticalCount:         critical,
		OpenExceptionCount:    len(excs),
		Exceptions:            excs,
		ZeroTouchRatePct:      zt.ZeroTouchRatePct,
		TotalStays30d:         zt.TotalStays,
		GraduatableProperties: graduatable,
	}, nil
}
