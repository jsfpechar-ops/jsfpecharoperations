package inbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/cleaning"
)

// StayDetails holds live, non-PII stay & Czech compliance state loaded from
// Postgres for one inbox thread. Raw PINs, passport numbers, guest names, and
// birthdates are never queried or stored here.
type StayDetails struct {
	HasStay                bool
	ReservationID          int64
	ApartmentID            int64
	ApartmentName          string
	DateFrom               string
	DateTo                 string
	DateRangeDisplay       string
	Nights                 int
	ExpectedGuests         int
	FilledGuests           int
	VerifiedGuests         int
	ReportableGuests       int
	ReportedGuests         int
	FailedGuests           int
	RegistrationCompleted  bool
	FilesUbyPort           bool
	StayFeeRequired        bool
	StayFeeCollect         bool
	StayFeeRecorded        bool
	HasTTLock              bool
	HasPermanentEntryCode  bool
	DoorCodeState          string
	CleanerTurnoverState   string
	CleanerIssueNote       string
	CleanerIssueReportedAt string
	PermanentCheckInURL    string
	SameDayCheckoutBefore  bool
	SameDayCheckinAfter    bool
	StayHref               string
	IsCheckInDayOrPast     bool
}

// GuestProgress returns "X/Y" when expected guest count is known, or "X" otherwise.
func (s StayDetails) GuestProgress() string {
	if s.ExpectedGuests > 0 {
		return fmt.Sprintf("%d/%d", s.FilledGuests, s.ExpectedGuests)
	}
	return strconv.Itoa(s.FilledGuests)
}

// CheckInFormStatus returns a pure letter/underscore token for Leon's
// <stay_context> block (never contains digits).
func (s StayDetails) CheckInFormStatus() string {
	if !s.HasStay {
		return "unknown"
	}
	if s.RegistrationCompleted || (s.ExpectedGuests > 0 && s.FilledGuests >= s.ExpectedGuests) || (s.ExpectedGuests == 0 && s.FilledGuests > 0) {
		return "complete"
	}
	if s.FilledGuests > 0 {
		return "partial"
	}
	return "pending"
}

// PromptContext maps live stay details into Leon's strict non-PII prompt block.
func (s StayDetails) PromptContext(channel string) ai.InboxStayContext {
	if !s.HasStay {
		return ai.InboxStayContext{Channel: channel}
	}
	guests := s.ExpectedGuests
	if guests <= 0 {
		guests = s.FilledGuests
	}
	return ai.InboxStayContext{
		Channel:               channel,
		CheckInDate:           s.DateFrom,
		CheckOutDate:          s.DateTo,
		Nights:                s.Nights,
		GuestCount:            guests,
		CheckInFormStatus:     s.CheckInFormStatus(),
		PermanentCheckInURL:   s.PermanentCheckInURL,
		DoorCodeState:         s.DoorCodeState,
		CleanerTurnoverState:  s.CleanerTurnoverState,
		SameDayCheckoutBefore: s.SameDayCheckoutBefore,
		SameDayCheckinAfter:   s.SameDayCheckinAfter,
	}
}

// loadCleanerIssueNote reads the note of the cleaning that TurnoverOnDate picks for
// the stay's date, so the state and the note always come from the same event.
func loadCleanerIssueNote(ctx context.Context, pool *pgxpool.Pool, getenv func(string) string, apartmentID int64, date string, now time.Time) (note, reportedAt string, err error) {
	var enc, at *string
	err = pool.QueryRow(ctx, `SELECT s.issue_note_enc, s.issue_reported_at
		FROM cleaning_event e JOIN cleaner_turnover_state s ON s.cleaning_event_id = e.id
		WHERE e.apartment_id = $1 AND e.scheduled_date = $2 AND e.state = 'scheduled'
		ORDER BY e.id DESC LIMIT 1`, apartmentID, date).Scan(&enc, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	if enc == nil {
		return "", "", nil
	}
	if at != nil {
		reportedAt = *at
	}
	return decryptCleanerIssueNote(getenv, *enc, now), reportedAt, nil
}

// decryptCleanerIssueNote opens the cleaner's note for the host. A missing key, an
// empty or unreadable token gives "", so the stay panel loads without the callout.
func decryptCleanerIssueNote(getenv func(string) string, enc string, now time.Time) string {
	if enc == "" {
		return ""
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	keys, err := secure.LoadDataKeys(getenv)
	if err != nil {
		return ""
	}
	plain, err := keys.DecryptField(enc, now)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(plain)
}

// LoadStayDetails loads live stay & compliance status for a thread from Postgres.
// Cross-tenant safety: joins apartment and filters strictly on a.owner_user_id = ownerID.
func LoadStayDetails(ctx context.Context, pool *pgxpool.Pool, publicBase string, getenv func(string) string, ownerID int64, t Thread, now time.Time) (StayDetails, error) {
	if pool == nil || t.ReservationID == nil || *t.ReservationID <= 0 {
		return StayDetails{}, nil
	}
	var (
		sd                   StayDetails
		declared             *int64
		expectedOverride     *int64
		regCompletedAt       *string
		permalinkToken       string
		slug                 string
		stayFeeRateCZK       int64
		stayFeeCollectInt    int64
		rawDoorCodeState     string
		hasPermanentCodeBool bool
	)
	err := pool.QueryRow(ctx, `SELECT
		r.id, r.apartment_id, COALESCE(a.internal_name, ''),
		r.date_from, r.date_to,
		r.declared_guests, r.expected_guests_override, r.registration_completed_at,
		COALESCE(a.permalink_token, ''),
		COALESCE((SELECT s.slug FROM apartment_slug s WHERE s.apartment_id = a.id ORDER BY s.slug ASC LIMIT 1), ''),
		(COALESCE(TRIM(a.uby_idub), '') <> '' AND COALESCE(TRIM(a.uby_ws_user), '') <> '' AND COALESCE(TRIM(a.uby_ws_password_enc), '') <> ''),
		COALESCE(a.stay_fee_rate_czk, 0),
		COALESCE(a.stay_fee_collect, 0),
		(COALESCE(a.lock_provider, '') = 'ttlock' AND COALESCE(a.lock_id, '') <> ''),
		(COALESCE(a.entry_code_enc, '') <> ''),
		COALESCE((SELECT dc.state FROM door_code dc WHERE dc.reservation_id = r.id ORDER BY dc.id DESC LIMIT 1), ''),
		EXISTS (
			SELECT 1 FROM reservation other
			WHERE other.apartment_id = r.apartment_id AND other.id <> r.id
			  AND other.status = 'active' AND other.archived_at IS NULL
			  AND other.date_to = r.date_from
		),
		EXISTS (
			SELECT 1 FROM reservation other
			WHERE other.apartment_id = r.apartment_id AND other.id <> r.id
			  AND other.status = 'active' AND other.archived_at IS NULL
			  AND other.date_from = r.date_to
		)
	FROM reservation r
	JOIN apartment a ON a.id = r.apartment_id
	WHERE r.id = $1 AND a.owner_user_id = $2`, *t.ReservationID, ownerID).Scan(
		&sd.ReservationID, &sd.ApartmentID, &sd.ApartmentName,
		&sd.DateFrom, &sd.DateTo,
		&declared, &expectedOverride, &regCompletedAt,
		&permalinkToken, &slug,
		&sd.FilesUbyPort, &stayFeeRateCZK, &stayFeeCollectInt,
		&sd.HasTTLock, &hasPermanentCodeBool, &rawDoorCodeState,
		&sd.SameDayCheckoutBefore, &sd.SameDayCheckinAfter,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return StayDetails{}, nil
	}
	if err != nil {
		return StayDetails{}, fmt.Errorf("inbox load stay details: %w", err)
	}

	sd.HasStay = true
	sd.StayHref = "/reservations/" + strconv.FormatInt(sd.ReservationID, 10)
	sd.HasPermanentEntryCode = hasPermanentCodeBool
	sd.StayFeeRequired = stayFeeRateCZK > 0
	sd.StayFeeCollect = stayFeeCollectInt != 0
	if regCompletedAt != nil && strings.TrimSpace(*regCompletedAt) != "" {
		sd.RegistrationCompleted = true
	}
	if expectedOverride != nil && *expectedOverride > 0 {
		sd.ExpectedGuests = int(*expectedOverride)
	} else if declared != nil && *declared > 0 {
		sd.ExpectedGuests = int(*declared)
	}

	sd.Nights = nightsBetween(sd.DateFrom, sd.DateTo)
	sd.DateRangeDisplay = formatDateRangeDMY(sd.DateFrom, sd.DateTo)
	if dIn, ok := parseISODay(sd.DateFrom); ok {
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		sd.IsCheckInDayOrPast = !today.Before(dIn)
	}

	linkKey := strings.TrimSpace(slug)
	if linkKey == "" {
		linkKey = strings.TrimSpace(permalinkToken)
	}
	base := strings.TrimRight(strings.TrimSpace(publicBase), "/")
	if linkKey != "" {
		if base != "" {
			sd.PermanentCheckInURL = fmt.Sprintf("%s/l/%s/%d", base, linkKey, sd.ReservationID)
		} else {
			sd.PermanentCheckInURL = fmt.Sprintf("/l/%s/%d", linkKey, sd.ReservationID)
		}
	}

	// Aggregate non-PII guest compliance counts (never reads guest names/docs).
	err = pool.QueryRow(ctx, `SELECT
		COUNT(*) FILTER (WHERE COALESCE(filled_at, '') <> '' OR submit_state IN ('ready', 'sending', 'sent', 'accepted', 'not_required', 'failed')),
		COUNT(*) FILTER (WHERE COALESCE(identity_verified_at, '') <> '' OR submit_state IN ('sent', 'accepted')),
		COUNT(*) FILTER (WHERE COALESCE(UPPER(TRIM(nationality)), '') <> '' AND UPPER(TRIM(nationality)) NOT IN ('CZE', 'CZ') AND submit_state <> 'not_required'),
		COUNT(*) FILTER (WHERE submit_state IN ('sent', 'accepted')),
		COUNT(*) FILTER (WHERE submit_state = 'failed')
	FROM guest
	WHERE reservation_id = $1 AND archived_at IS NULL`, sd.ReservationID).Scan(
		&sd.FilledGuests, &sd.VerifiedGuests, &sd.ReportableGuests, &sd.ReportedGuests, &sd.FailedGuests,
	)
	if err != nil {
		return StayDetails{}, fmt.Errorf("inbox load stay guests: %w", err)
	}

	sd.DoorCodeState = normalizeDoorCodeState(rawDoorCodeState, sd.HasTTLock, sd.HasPermanentEntryCode)

	if turnoverState, found, terr := cleaning.TurnoverOnDate(ctx, pool, sd.ApartmentID, sd.DateFrom); terr == nil && found {
		sd.CleanerTurnoverState = turnoverState
	} else {
		sd.CleanerTurnoverState = "none"
	}

	if sd.CleanerTurnoverState == "issue_reported" {
		note, reportedAt, nerr := loadCleanerIssueNote(ctx, pool, getenv, sd.ApartmentID, sd.DateFrom, now)
		if nerr != nil {
			return StayDetails{}, fmt.Errorf("inbox load cleaner issue note: %w", nerr)
		}
		sd.CleanerIssueNote, sd.CleanerIssueReportedAt = note, reportedAt
	}

	// Stay fee recorded status: exempt if rate == 0, else check sealed filing or paid request or recorded ledger guests.
	if !sd.StayFeeRequired {
		sd.StayFeeRecorded = true
	} else {
		var hasFilingOrPaid bool
		monthKey, quarterKey := periodKeysForDate(sd.DateFrom)
		_ = pool.QueryRow(ctx, `SELECT (
			EXISTS (
				SELECT 1 FROM stay_fee_filing f
				WHERE f.apartment_id = $1 AND f.superseded_at IS NULL
				  AND f.period_key IN ($2, $3)
			)
			OR EXISTS (
				SELECT 1 FROM payment_request pr
				WHERE pr.reservation_id = $4 AND pr.status = 'paid'
			)
		)`, sd.ApartmentID, monthKey, quarterKey, sd.ReservationID).Scan(&hasFilingOrPaid)
		if hasFilingOrPaid || (!sd.StayFeeCollect && sd.FilledGuests > 0) {
			sd.StayFeeRecorded = true
		}
	}

	return sd, nil
}

func normalizeDoorCodeState(raw string, hasTTLock, hasPermanent bool) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "active", "issued", "notified", "sent", "ready":
		return "ready"
	case "queued", "pending", "creating", "scheduled":
		return "pending"
	case "failed", "error":
		return "failed"
	case "revoked", "expired":
		return "expired"
	}
	if hasPermanent {
		return "permanent"
	}
	if hasTTLock {
		return "pending"
	}
	return "none"
}

func parseISODay(s string) (time.Time, bool) {
	t, err := time.Parse("2006-01-02", strings.TrimSpace(s))
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func nightsBetween(from, to string) int {
	a, okA := parseISODay(from)
	b, okB := parseISODay(to)
	if !okA || !okB {
		return 0
	}
	n := int(b.Sub(a).Hours() / 24)
	if n < 0 {
		return 0
	}
	return n
}

// formatDateRangeDMY enforces Design System §5b: one date format (dd.mm.yyyy).
func formatDateRangeDMY(from, to string) string {
	a, okA := parseISODay(from)
	b, okB := parseISODay(to)
	if !okA || !okB {
		return ""
	}
	return a.Format("02.01.2006") + " - " + b.Format("02.01.2006")
}

func periodKeysForDate(isoDate string) (monthKey, quarterKey string) {
	d, ok := parseISODay(isoDate)
	if !ok {
		return "", ""
	}
	monthKey = d.Format("2006-01")
	q := (int(d.Month())-1)/3 + 1
	quarterKey = fmt.Sprintf("%04d-Q%d", d.Year(), q)
	return monthKey, quarterKey
}
