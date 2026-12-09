package actions

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/team"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/telemetry"
)

const (
	defaultDaysAhead = 7
	minDaysAhead     = 1
	maxDaysAhead     = 30
	minGuestCount    = 1
	maxGuestCount    = 20
	maxNoteRunes     = 300
)

// Every SQL statement used by actions is declared as a constant so tests can
// verify strict owner_user_id scoping across all reads and writes.
const (
	sqlListArrivals = `
		SELECT
			r.id,
			a.id,
			a.internal_name,
			r.date_from,
			r.date_to,
			COALESCE(r.expected_guests_override, r.declared_guests, 0) AS expected_guests,
			COUNT(g.id) FILTER (WHERE g.archived_at IS NULL AND g.filled_at IS NOT NULL) AS completed_guests,
			COUNT(g.id) FILTER (WHERE g.archived_at IS NULL AND g.submit_state IN ('failed', 'error')) AS failed_guests,
			COUNT(g.id) FILTER (WHERE g.archived_at IS NULL AND g.submit_state IN ('sent', 'accepted')) AS accepted_guests,
			COUNT(g.id) FILTER (WHERE g.archived_at IS NULL AND g.submit_state IN ('ready', 'queued', 'sending')) AS ready_guests,
			COUNT(g.id) FILTER (WHERE g.archived_at IS NULL) AS total_guests
		FROM reservation r
		JOIN apartment a ON a.id = r.apartment_id
		LEFT JOIN guest g ON g.reservation_id = r.id
		WHERE a.owner_user_id = $1
		  AND a.active = 1
		  AND a.archived_at IS NULL
		  AND r.status = 'active'
		  AND r.archived_at IS NULL
		  AND r.source <> 'demo'
		  AND r.date_to >= $2
		  AND r.date_from <= $3
		GROUP BY r.id, a.id, a.internal_name, r.date_from, r.date_to, r.expected_guests_override, r.declared_guests
		ORDER BY r.date_from ASC, r.id ASC`

	sqlActivePropertyCount = `
		SELECT COUNT(*)
		FROM apartment
		WHERE owner_user_id = $1
		  AND active = 1
		  AND archived_at IS NULL`

	sqlFilingStatus = `
		SELECT
			COUNT(*) FILTER (WHERE g.submit_state = 'pending') AS pending,
			COUNT(*) FILTER (WHERE g.submit_state IN ('ready', 'queued', 'sending')) AS ready,
			COUNT(*) FILTER (WHERE g.submit_state IN ('sent', 'accepted')) AS accepted,
			COUNT(*) FILTER (WHERE g.submit_state IN ('failed', 'error')) AS failed,
			COUNT(*) FILTER (
				WHERE COALESCE(g.nationality, '') <> 'CZE'
				  AND g.submit_state NOT IN ('sent', 'accepted')
				  AND r.date_from < $2
			) AS overdue
		FROM guest g
		JOIN reservation r ON r.id = g.reservation_id
		JOIN apartment a ON a.id = r.apartment_id
		WHERE a.owner_user_id = $1
		  AND a.active = 1
		  AND a.archived_at IS NULL
		  AND r.status = 'active'
		  AND r.archived_at IS NULL
		  AND r.source <> 'demo'
		  AND g.archived_at IS NULL`

	sqlStayFeeApartments = `
		SELECT id, internal_name, COALESCE(stay_fee_rate_czk, 0)
		FROM apartment
		WHERE owner_user_id = $1
		  AND active = 1
		  AND archived_at IS NULL
		ORDER BY internal_name ASC, id ASC`

	sqlStayFeeReservations = `
		SELECT
			r.apartment_id,
			r.date_from,
			r.date_to,
			COALESCE(
				NULLIF(r.expected_guests_override, 0),
				NULLIF(r.declared_guests, 0),
				NULLIF(COUNT(g.id) FILTER (WHERE g.archived_at IS NULL), 0),
				1
			) AS guest_count
		FROM reservation r
		JOIN apartment a ON a.id = r.apartment_id
		LEFT JOIN guest g ON g.reservation_id = r.id
		WHERE a.owner_user_id = $1
		  AND a.active = 1
		  AND a.archived_at IS NULL
		  AND r.status = 'active'
		  AND r.archived_at IS NULL
		  AND r.source <> 'demo'
		  AND r.date_to > $2
		  AND r.date_from < $3
		GROUP BY r.id, r.apartment_id, r.date_from, r.date_to, r.expected_guests_override, r.declared_guests`

	sqlOwnerApartmentLink = `
		SELECT id, internal_name, COALESCE(permalink_token, ''), COALESCE(permalink_pin, '')
		FROM apartment
		WHERE id = $1
		  AND owner_user_id = $2
		  AND active = 1
		  AND archived_at IS NULL`

	sqlOwnerApartmentBasic = `
		SELECT id, internal_name
		FROM apartment
		WHERE id = $1
		  AND owner_user_id = $2
		  AND active = 1
		  AND archived_at IS NULL`

	sqlStayOverlapCheck = `
		SELECT COUNT(*)
		FROM reservation r
		JOIN apartment a ON a.id = r.apartment_id
		WHERE a.owner_user_id = $1
		  AND r.apartment_id = $2
		  AND r.status = 'active'
		  AND r.archived_at IS NULL
		  AND r.source <> 'demo'
		  AND r.date_from < $4
		  AND r.date_to > $3`

	sqlStayIdempotencyLookup = `
		SELECT r.id
		FROM reservation r
		JOIN apartment a ON a.id = r.apartment_id
		WHERE a.owner_user_id = $1
		  AND r.apartment_id = $2
		  AND r.uid = $3
		LIMIT 1`

	sqlInsertManualStay = `
		INSERT INTO reservation (
			apartment_id, source, uid, date_from, date_to,
			expected_guests_override, declared_guests, guest_email, host_note, summary,
			status, created_at, updated_at
		)
		SELECT a.id, 'manual', $3, $4, $5, $6, $6, $7, $8, $10, 'active', $9, $9
		FROM apartment a
		WHERE a.id = $1
		  AND a.owner_user_id = $2
		  AND a.active = 1
		  AND a.archived_at IS NULL
		RETURNING id`

	sqlInsertAudit = `
		INSERT INTO audit (at, actor, action, detail, owner_user_id, actor_user_id, impersonator_user_id)
		VALUES ($1, $2, $3, $4, $5, $6, NULL)`
)

// ValidateActor checks that actor has a positive OwnerUserID and a known Type.
func ValidateActor(actor Actor) error {
	if actor.OwnerUserID <= 0 {
		return &ActionError{
			Code:      ErrForbidden,
			MessageCS: "Chybí platný vlastník účtu.",
			MessageEN: "Missing valid account owner.",
			Field:     "owner_user_id",
		}
	}
	switch actor.Type {
	case ActorHost, ActorHavel, ActorMCP, ActorSystem, ActorTeamMember:
		return nil
	default:
		return &ActionError{
			Code:      ErrForbidden,
			MessageCS: "Neplatný typ aktéra.",
			MessageEN: "Invalid actor type.",
			Field:     "actor.type",
		}
	}
}

// ClampDaysAhead normalizes daysAhead into [1, 30], defaulting <= 0 to 7.
func ClampDaysAhead(daysAhead int) int {
	if daysAhead <= 0 {
		return defaultDaysAhead
	}
	if daysAhead < minDaysAhead {
		return minDaysAhead
	}
	if daysAhead > maxDaysAhead {
		return maxDaysAhead
	}
	return daysAhead
}

func parseISODate(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if len(s) != 10 {
		return time.Time{}, false
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}

func nightsBetween(from, to time.Time) int {
	n := int(to.Sub(from).Hours() / 24)
	if n < 0 {
		return 0
	}
	return n
}

func monthOverlapNights(dateFrom, dateTo string, monthStart, nextMonthStart time.Time) int {
	from, ok1 := parseISODate(dateFrom)
	to, ok2 := parseISODate(dateTo)
	if !ok1 || !ok2 || !from.Before(to) {
		return 0
	}
	start := from
	if start.Before(monthStart) {
		start = monthStart
	}
	end := to
	if end.After(nextMonthStart) {
		end = nextMonthStart
	}
	if !start.Before(end) {
		return 0
	}
	return nightsBetween(start, end)
}

func deriveFilingState(total, accepted, ready, failed int) string {
	switch {
	case failed > 0:
		return "failed"
	case total == 0:
		return "not_started"
	case accepted == total:
		return "accepted"
	case ready > 0:
		return "ready"
	default:
		return "pending"
	}
}

func utcStamp(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05+00:00")
}

func actorAuditName(actor Actor) string {
	base := actor.Type
	if base == "" {
		base = ActorSystem
	}
	if actor.ActorUsername != "" {
		return base + ":" + actor.ActorUsername
	}
	if actor.GrantID != "" {
		return base + ":" + actor.GrantID
	}
	return base
}

func formatAuditDetail(reservationID, apartmentID int64, dateFrom, dateTo string, actor Actor) string {
	detail := fmt.Sprintf("reservation=%d apartment=%d dates=%s..%s actor_type=%s",
		reservationID, apartmentID, dateFrom, dateTo, actor.Type)
	if actor.GrantID != "" {
		detail += " grant=" + actor.GrantID
	}
	return detail
}

func idempotencyUID(ownerID, apartmentID int64, key string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%d:%s", ownerID, apartmentID, strings.TrimSpace(key))))
	return "manual:idem:" + hex.EncodeToString(sum[:12])
}

func randomManualUID() (string, error) {
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return "manual:" + hex.EncodeToString(buf[:]), nil
}

// ValidateCreateStayInput validates CreateStayInput without touching the database.
func ValidateCreateStayInput(in CreateStayInput) (CreateStayInput, int, error) {
	out := CreateStayInput{
		ApartmentID:    in.ApartmentID,
		DateFrom:       strings.TrimSpace(in.DateFrom),
		DateTo:         strings.TrimSpace(in.DateTo),
		GuestEmail:     strings.TrimSpace(in.GuestEmail),
		GuestCount:     in.GuestCount,
		Note:           strings.TrimSpace(in.Note),
		IdempotencyKey: strings.TrimSpace(in.IdempotencyKey),
		Summary:        strings.TrimSpace(in.Summary),
		OverlapPolicy:  in.OverlapPolicy,
	}
	if out.OverlapPolicy != OverlapReject {
		out.OverlapPolicy = OverlapWarn
	}
	if out.ApartmentID <= 0 {
		return out, 0, &ActionError{
			Code:      ErrInvalidInput,
			MessageCS: "Vyberte platné ubytování.",
			MessageEN: "Choose a valid property.",
			Field:     "apartment_id",
		}
	}
	from, ok := parseISODate(out.DateFrom)
	if !ok {
		return out, 0, &ActionError{
			Code:      ErrInvalidInput,
			MessageCS: "Datum příjezdu musí být ve formátu RRRR-MM-DD.",
			MessageEN: "Arrival date must use YYYY-MM-DD format.",
			Field:     "date_from",
		}
	}
	to, ok := parseISODate(out.DateTo)
	if !ok {
		return out, 0, &ActionError{
			Code:      ErrInvalidInput,
			MessageCS: "Datum odjezdu musí být ve formátu RRRR-MM-DD.",
			MessageEN: "Departure date must use YYYY-MM-DD format.",
			Field:     "date_to",
		}
	}
	if !from.Before(to) {
		return out, 0, &ActionError{
			Code:      ErrInvalidInput,
			MessageCS: "Datum odjezdu musí být po datu příjezdu.",
			MessageEN: "Departure date must be after arrival date.",
			Field:     "date_to",
		}
	}
	if out.GuestCount == 0 {
		out.GuestCount = 1
	}
	if out.GuestCount < minGuestCount || out.GuestCount > maxGuestCount {
		return out, 0, &ActionError{
			Code:      ErrInvalidInput,
			MessageCS: "Počet hostů musí být mezi 1 a 20.",
			MessageEN: "Guest count must be between 1 and 20.",
			Field:     "guest_count",
		}
	}
	if out.GuestEmail != "" {
		addr, err := mail.ParseAddress(out.GuestEmail)
		if err != nil || addr.Address != out.GuestEmail || !strings.Contains(addr.Address, "@") {
			return out, 0, &ActionError{
				Code:      ErrInvalidInput,
				MessageCS: "Zadejte platnou e-mailovou adresu hosta.",
				MessageEN: "Enter a valid guest email address.",
				Field:     "guest_email",
			}
		}
	}
	if len([]rune(out.Note)) > maxNoteRunes {
		out.Note = string([]rune(out.Note)[:maxNoteRunes])
	}
	return out, nightsBetween(from, to), nil
}

// BuildCreateStayPreview builds a dry-run CreateStay result without DB writes.
func BuildCreateStayPreview(apartmentName string, in CreateStayInput, nights int, overlap bool) Result[CreateStayData] {
	data := CreateStayData{
		ApartmentID:   in.ApartmentID,
		ApartmentName: apartmentName,
		DateFrom:      in.DateFrom,
		DateTo:        in.DateTo,
		Nights:        nights,
		GuestCount:    in.GuestCount,
		GuestEmail:    in.GuestEmail,
		Note:          in.Note,
		Overlap:       overlap,
	}
	summary := fmt.Sprintf("Preview: %s, %s to %s (%d nights, %d guests)",
		apartmentName, in.DateFrom, in.DateTo, nights, in.GuestCount)
	return Result[CreateStayData]{
		DryRun:       true,
		Summary:      summary,
		Data:         data,
		AuditWritten: false,
	}
}

// FormatDraftGuestMessage builds a crisp ready-to-send check-in message in cs or en.
func FormatDraftGuestMessage(apartmentName, guestURL, pin, lang string) (string, string) {
	if strings.EqualFold(strings.TrimSpace(lang), "cs") {
		var b strings.Builder
		b.WriteString("Dobrý den,\n\n")
		b.WriteString("před příjezdem do ")
		b.WriteString(apartmentName)
		b.WriteString(" prosím vyplňte online registraci hostů:\n")
		b.WriteString(guestURL)
		if strings.TrimSpace(pin) != "" {
			b.WriteString("\nPIN: ")
			b.WriteString(strings.TrimSpace(pin))
		}
		b.WriteString("\n\nZabere to asi minutu. Děkujeme.")
		return "cs", b.String()
	}
	var b strings.Builder
	b.WriteString("Hello,\n\n")
	b.WriteString("Before arriving at ")
	b.WriteString(apartmentName)
	b.WriteString(", please complete your online guest check-in:\n")
	b.WriteString(guestURL)
	if strings.TrimSpace(pin) != "" {
		b.WriteString("\nPIN: ")
		b.WriteString(strings.TrimSpace(pin))
	}
	b.WriteString("\n\nIt takes about a minute. Thank you.")
	return "en", b.String()
}

// ListArrivals returns upcoming active non-demo reservations over the next daysAhead days.
func ListArrivals(ctx context.Context, pool *pgxpool.Pool, actor Actor, daysAhead int) (Result[ListArrivalsData], error) {
	var zero Result[ListArrivalsData]
	if err := ValidateActor(actor); err != nil {
		return zero, err
	}
	if err := requireActionPerm(actor, team.PermCalendarRead); err != nil {
		return zero, err
	}
	if pool == nil {
		return zero, &ActionError{Code: ErrInternal, MessageCS: "Databáze není dostupná.", MessageEN: "Database is unavailable."}
	}
	days := ClampDaysAhead(daysAhead)
	now := time.Now().UTC()
	fromDate := now.Format("2006-01-02")
	toDate := now.AddDate(0, 0, days).Format("2006-01-02")

	rows, err := pool.Query(ctx, sqlListArrivals, actor.OwnerUserID, fromDate, toDate)
	if err != nil {
		return zero, err
	}
	defer rows.Close()

	arrivals := make([]ArrivalItem, 0)
	for rows.Next() {
		var item ArrivalItem
		var failed, accepted, ready, total int
		if err := rows.Scan(
			&item.ReservationID,
			&item.ApartmentID,
			&item.ApartmentName,
			&item.DateFrom,
			&item.DateTo,
			&item.ExpectedGuests,
			&item.CompletedGuests,
			&failed,
			&accepted,
			&ready,
			&total,
		); err != nil {
			return zero, err
		}
		if !actor.canAccessApartment(item.ApartmentID) {
			continue
		}
		if f, ok1 := parseISODate(item.DateFrom); ok1 {
			if t, ok2 := parseISODate(item.DateTo); ok2 {
				item.Nights = nightsBetween(f, t)
			}
		}
		if item.ExpectedGuests > item.CompletedGuests {
			item.MissingGuests = item.ExpectedGuests - item.CompletedGuests
		}
		item.FilingState = deriveFilingState(total, accepted, ready, failed)
		arrivals = append(arrivals, item)
	}
	if err := rows.Err(); err != nil {
		return zero, err
	}

	data := ListArrivalsData{
		DaysAhead: days,
		FromDate:  fromDate,
		ToDate:    toDate,
		Arrivals:  arrivals,
	}
	summary := fmt.Sprintf("%d upcoming arrival(s) in the next %d day(s).", len(arrivals), days)
	return Result[ListArrivalsData]{
		DryRun:       false,
		Summary:      summary,
		Data:         data,
		AuditWritten: false,
	}, nil
}

// GetFilingStatus summarizes police filing counts across the owner's active properties.
func GetFilingStatus(ctx context.Context, pool *pgxpool.Pool, actor Actor) (Result[FilingStatusData], error) {
	var zero Result[FilingStatusData]
	if err := ValidateActor(actor); err != nil {
		return zero, err
	}
	if pool == nil {
		return zero, &ActionError{Code: ErrInternal, MessageCS: "Databáze není dostupná.", MessageEN: "Database is unavailable."}
	}

	var data FilingStatusData
	if err := pool.QueryRow(ctx, sqlActivePropertyCount, actor.OwnerUserID).Scan(&data.ActiveProperties); err != nil {
		return zero, err
	}
	overdueCutoff := time.Now().UTC().AddDate(0, 0, -3).Format("2006-01-02")
	if err := pool.QueryRow(ctx, sqlFilingStatus, actor.OwnerUserID, overdueCutoff).Scan(
		&data.Pending,
		&data.Ready,
		&data.Accepted,
		&data.Failed,
		&data.Overdue,
	); err != nil {
		return zero, err
	}

	summary := fmt.Sprintf("Filings across %d active property(ies): %d pending, %d ready, %d accepted, %d failed, %d overdue.",
		data.ActiveProperties, data.Pending, data.Ready, data.Accepted, data.Failed, data.Overdue)
	return Result[FilingStatusData]{
		DryRun:       false,
		Summary:      summary,
		Data:         data,
		AuditWritten: false,
	}, nil
}

// GetStayFeeSummary calculates monthly nights, guests, and stay fee totals across owner's apartments.
func GetStayFeeSummary(ctx context.Context, pool *pgxpool.Pool, actor Actor, year, month int) (Result[StayFeeSummaryData], error) {
	var zero Result[StayFeeSummaryData]
	if err := ValidateActor(actor); err != nil {
		return zero, err
	}
	now := time.Now().UTC()
	if year == 0 {
		year = now.Year()
	}
	if month == 0 {
		month = int(now.Month())
	}
	if year < 2000 || year > 2100 {
		return zero, &ActionError{
			Code:      ErrInvalidInput,
			MessageCS: "Rok musí být mezi 2000 a 2100.",
			MessageEN: "Year must be between 2000 and 2100.",
			Field:     "year",
		}
	}
	if month < 1 || month > 12 {
		return zero, &ActionError{
			Code:      ErrInvalidInput,
			MessageCS: "Měsíc musí být mezi 1 a 12.",
			MessageEN: "Month must be between 1 and 12.",
			Field:     "month",
		}
	}
	if pool == nil {
		return zero, &ActionError{Code: ErrInternal, MessageCS: "Databáze není dostupná.", MessageEN: "Database is unavailable."}
	}

	monthStart := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.UTC)
	nextMonthStart := monthStart.AddDate(0, 1, 0)
	fromBound := monthStart.Format("2006-01-02")
	toBound := nextMonthStart.Format("2006-01-02")

	aptRows, err := pool.Query(ctx, sqlStayFeeApartments, actor.OwnerUserID)
	if err != nil {
		return zero, err
	}
	defer aptRows.Close()

	apartments := make([]StayFeeApartmentSummary, 0)
	byID := make(map[int64]int)
	for aptRows.Next() {
		var item StayFeeApartmentSummary
		if err := aptRows.Scan(&item.ApartmentID, &item.ApartmentName, &item.RateCZK); err != nil {
			return zero, err
		}
		byID[item.ApartmentID] = len(apartments)
		apartments = append(apartments, item)
	}
	if err := aptRows.Err(); err != nil {
		return zero, err
	}

	resRows, err := pool.Query(ctx, sqlStayFeeReservations, actor.OwnerUserID, fromBound, toBound)
	if err != nil {
		return zero, err
	}
	defer resRows.Close()

	for resRows.Next() {
		var aptID int64
		var dFrom, dTo string
		var guests int
		if err := resRows.Scan(&aptID, &dFrom, &dTo, &guests); err != nil {
			return zero, err
		}
		idx, ok := byID[aptID]
		if !ok {
			continue
		}
		nights := monthOverlapNights(dFrom, dTo, monthStart, nextMonthStart)
		if nights <= 0 {
			continue
		}
		if guests < 1 {
			guests = 1
		}
		apartments[idx].Nights += nights
		apartments[idx].Guests += guests
		if apartments[idx].RateCZK > 0 {
			apartments[idx].FeeCZK += apartments[idx].RateCZK * int64(nights) * int64(guests)
		}
	}
	if err := resRows.Err(); err != nil {
		return zero, err
	}

	data := StayFeeSummaryData{
		Year:       year,
		Month:      month,
		PeriodKey:  fmt.Sprintf("%04d-%02d", year, month),
		Apartments: apartments,
	}
	for _, a := range apartments {
		data.TotalNights += a.Nights
		data.TotalGuests += a.Guests
		data.TotalFeeCZK += a.FeeCZK
	}
	summary := fmt.Sprintf("Stay fee summary for %s: %d nights, %d guests, %d CZK total.",
		data.PeriodKey, data.TotalNights, data.TotalGuests, data.TotalFeeCZK)
	return Result[StayFeeSummaryData]{
		DryRun:       false,
		Summary:      summary,
		Data:         data,
		AuditWritten: false,
	}, nil
}

// GetGuestLink verifies ownership and returns the permanent guest check-in URL and PIN.
func GetGuestLink(ctx context.Context, pool *pgxpool.Pool, getenv func(string) string, actor Actor, apartmentID int64) (Result[GuestLinkData], error) {
	var zero Result[GuestLinkData]
	if err := ValidateActor(actor); err != nil {
		return zero, err
	}
	if apartmentID <= 0 {
		return zero, &ActionError{
			Code:      ErrInvalidInput,
			MessageCS: "Vyberte platné ubytování.",
			MessageEN: "Choose a valid property.",
			Field:     "apartment_id",
		}
	}
	if pool == nil {
		return zero, &ActionError{Code: ErrInternal, MessageCS: "Databáze není dostupná.", MessageEN: "Database is unavailable."}
	}

	var id int64
	var name, token, pin string
	err := pool.QueryRow(ctx, sqlOwnerApartmentLink, apartmentID, actor.OwnerUserID).Scan(&id, &name, &token, &pin)
	if errors.Is(err, pgx.ErrNoRows) {
		return zero, &ActionError{
			Code:      ErrNotFound,
			MessageCS: "Ubytování nebylo nalezeno.",
			MessageEN: "Property not found.",
			Field:     "apartment_id",
		}
	}
	if err != nil {
		return zero, err
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return zero, &ActionError{
			Code:      ErrNotFound,
			MessageCS: "Toto ubytování zatím nemá nastavený odkaz pro hosty.",
			MessageEN: "This property does not have a guest link yet.",
			Field:     "permalink_token",
		}
	}
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	guestURL := hostweb.PublicBase(getenv) + "/l/" + token
	data := GuestLinkData{
		ApartmentID:   id,
		ApartmentName: name,
		GuestURL:      guestURL,
		PIN:           strings.TrimSpace(pin),
	}
	summary := fmt.Sprintf("Guest check-in link for %s: %s", name, guestURL)
	return Result[GuestLinkData]{
		DryRun:       false,
		Summary:      summary,
		Data:         data,
		AuditWritten: false,
	}, nil
}

// DraftGuestMessage returns a crisp ready-to-send check-in message in cs or en.
func DraftGuestMessage(ctx context.Context, pool *pgxpool.Pool, getenv func(string) string, actor Actor, apartmentID int64, lang string) (Result[DraftGuestMessageData], error) {
	var zero Result[DraftGuestMessageData]
	linkRes, err := GetGuestLink(ctx, pool, getenv, actor, apartmentID)
	if err != nil {
		return zero, err
	}
	normLang, msg := FormatDraftGuestMessage(linkRes.Data.ApartmentName, linkRes.Data.GuestURL, linkRes.Data.PIN, lang)
	data := DraftGuestMessageData{
		ApartmentID:   linkRes.Data.ApartmentID,
		ApartmentName: linkRes.Data.ApartmentName,
		Lang:          normLang,
		GuestURL:      linkRes.Data.GuestURL,
		PIN:           linkRes.Data.PIN,
		Message:       msg,
	}
	summary := fmt.Sprintf("Drafted %s check-in message for %s.", normLang, linkRes.Data.ApartmentName)
	return Result[DraftGuestMessageData]{
		DryRun:       false,
		Summary:      summary,
		Data:         data,
		AuditWritten: false,
	}, nil
}

// CreateStay validates ownership and dates, returning a dry-run preview when dryRun is true,
// or creating a manual reservation and audit log entry when dryRun is false.
func requireActionPerm(actor Actor, perm string) error {
	if !team.Can(actor.effectiveRole(), perm) {
		return &ActionError{
			Code:      ErrForbidden,
			MessageCS: "K této akci nemáte oprávnění.",
			MessageEN: "You do not have permission for this action.",
		}
	}
	return nil
}

func requireActionApartmentScope(actor Actor, aptID int64) error {
	if !actor.canAccessApartment(aptID) {
		return &ActionError{
			Code:      ErrForbidden,
			MessageCS: "Nemáte oprávnění k tomuto ubytování.",
			MessageEN: "You do not have access to this property.",
			Field:     "apartment_id",
		}
	}
	return nil
}

func CreateStay(ctx context.Context, pool *pgxpool.Pool, actor Actor, in CreateStayInput, dryRun bool) (Result[CreateStayData], error) {
	var zero Result[CreateStayData]
	if err := ValidateActor(actor); err != nil {
		return zero, err
	}
	if err := requireActionPerm(actor, team.PermStaysWrite); err != nil {
		return zero, err
	}
	clean, nights, err := ValidateCreateStayInput(in)
	if err != nil {
		return zero, err
	}
	if pool == nil {
		return zero, &ActionError{Code: ErrInternal, MessageCS: "Databáze není dostupná.", MessageEN: "Database is unavailable."}
	}

	var aptID int64
	var aptName string
	err = pool.QueryRow(ctx, sqlOwnerApartmentBasic, clean.ApartmentID, actor.OwnerUserID).Scan(&aptID, &aptName)
	if errors.Is(err, pgx.ErrNoRows) {
		return zero, &ActionError{
			Code:      ErrNotFound,
			MessageCS: "Ubytování nebylo nalezeno.",
			MessageEN: "Property not found.",
			Field:     "apartment_id",
		}
	}
	if err != nil {
		return zero, err
	}
	if err := requireActionApartmentScope(actor, aptID); err != nil {
		return zero, err
	}

	if dryRun {
		var overlapCount int
		if err := pool.QueryRow(ctx, sqlStayOverlapCheck, actor.OwnerUserID, aptID, clean.DateFrom, clean.DateTo).Scan(&overlapCount); err != nil {
			return zero, err
		}
		return BuildCreateStayPreview(aptName, clean, nights, overlapCount > 0), nil
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return zero, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := pms.LockApartmentInventoryTx(ctx, tx, aptID); err != nil {
		return zero, err
	}

	var uid string
	if clean.IdempotencyKey != "" {
		uid = idempotencyUID(actor.OwnerUserID, aptID, clean.IdempotencyKey)
		var existingID int64
		err := tx.QueryRow(ctx, sqlStayIdempotencyLookup, actor.OwnerUserID, aptID, uid).Scan(&existingID)
		if err == nil {
			return Result[CreateStayData]{
				DryRun:  false,
				Summary: fmt.Sprintf("Stay #%d already exists for this idempotency key.", existingID),
				Data: CreateStayData{
					ReservationID: existingID,
					ApartmentID:   aptID,
					ApartmentName: aptName,
					DateFrom:      clean.DateFrom,
					DateTo:        clean.DateTo,
					Nights:        nights,
					GuestCount:    clean.GuestCount,
					GuestEmail:    clean.GuestEmail,
					Note:          clean.Note,
					IdempotentHit: true,
				},
				AuditWritten: false,
			}, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return zero, err
		}
	} else {
		uid, err = randomManualUID()
		if err != nil {
			return zero, err
		}
	}

	var overlapCount int
	if err := tx.QueryRow(ctx, sqlStayOverlapCheck, actor.OwnerUserID, aptID, clean.DateFrom, clean.DateTo).Scan(&overlapCount); err != nil {
		return zero, err
	}
	overlap := overlapCount > 0
	if overlap && clean.OverlapPolicy == OverlapReject {
		return zero, &ActionError{
			Code:      ErrConflict,
			MessageCS: "Termín se překrývá s existující rezervací.",
			MessageEN: "These dates overlap an existing stay.",
			Field:     "date_from",
		}
	}

	nowStamp := utcStamp(time.Now().UTC())
	var emailArg, noteArg any
	if clean.GuestEmail != "" {
		emailArg = clean.GuestEmail
	}
	if clean.Note != "" {
		noteArg = clean.Note
	}

	var resID int64
	if err := tx.QueryRow(ctx, sqlInsertManualStay,
		aptID, actor.OwnerUserID, uid, clean.DateFrom, clean.DateTo,
		clean.GuestCount, emailArg, noteArg, nowStamp, clean.Summary,
	).Scan(&resID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return zero, &ActionError{
				Code:      ErrNotFound,
				MessageCS: "Ubytování nebylo nalezeno.",
				MessageEN: "Property not found.",
				Field:     "apartment_id",
			}
		}
		return zero, err
	}

	var actorUserID any
	if actor.Type == ActorHost || actor.Type == ActorHavel || actor.Type == ActorTeamMember || actor.ActorUserID > 0 {
		actorUserID = actor.effectiveActorUserID()
	}
	detail := formatAuditDetail(resID, aptID, clean.DateFrom, clean.DateTo, actor)
	if _, err := tx.Exec(ctx, sqlInsertAudit,
		nowStamp, actorAuditName(actor), "stay_created", detail, actor.OwnerUserID, actorUserID,
	); err != nil {
		return zero, err
	}

	if err := pms.LockApartmentInventoryTx(ctx, tx, aptID); err != nil {
		return zero, err
	}
	availStatus, availErr, err := enqueueStayAvailabilityTx(ctx, tx, actor.OwnerUserID, aptID, clean.DateFrom, clean.DateTo, time.Now().UTC())
	if err != nil {
		return zero, err
	}

	if err := tx.Commit(ctx); err != nil {
		return zero, err
	}
	aptRef := aptID
	resRef := resID
	_, _ = telemetry.RecordStayEvent(ctx, pool, telemetry.StayEvent{
		OwnerUserID:   actor.OwnerUserID,
		ApartmentID:   &aptRef,
		ReservationID: &resRef,
		Stage:         telemetry.StageCreated,
		ActorType:     actor.Type,
		GrantID:       actor.GrantID,
		Meta:          map[string]any{"source": "action"},
		OccurredAt:    time.Now().UTC(),
	})

	data := CreateStayData{
		ReservationID:          resID,
		ApartmentID:            aptID,
		ApartmentName:          aptName,
		DateFrom:               clean.DateFrom,
		DateTo:                 clean.DateTo,
		Nights:                 nights,
		GuestCount:             clean.GuestCount,
		GuestEmail:             clean.GuestEmail,
		Note:                   clean.Note,
		Overlap:                overlap,
		AvailabilitySyncStatus: availStatus,
		AvailabilitySyncError:  availErr,
	}
	return Result[CreateStayData]{
		DryRun:       false,
		Summary:      fmt.Sprintf("Created stay #%d at %s (%s to %s, %d nights).", resID, aptName, clean.DateFrom, clean.DateTo, nights),
		Data:         data,
		AuditWritten: true,
	}, nil
}

// enqueueAvailabilityTx is a seam so tests can simulate an outbox write failure.
var enqueueAvailabilityTx = pms.EnqueueEffectiveAvailabilityTx

// enqueueStayAvailabilityTx queues the PMS availability push for a new stay inside tx.
// A failed enqueue is rolled back to a savepoint and reported through the returned
// status and error text, so the stay is kept and the failure stays visible.
func enqueueStayAvailabilityTx(ctx context.Context, tx pgx.Tx, ownerID, aptID int64, from, to string, now time.Time) (string, string, error) {
	mapped, err := apartmentPMSMapped(ctx, tx, ownerID, aptID)
	if err != nil {
		return "", "", err
	}
	if !mapped {
		return AvailabilitySyncUnmapped, "", nil
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = sp.Rollback(ctx) }()
	if err := enqueueAvailabilityTx(ctx, sp, ownerID, aptID, "channex", stayNightDays(from, to), now); err != nil {
		return AvailabilitySyncFailed, err.Error(), nil
	}
	if err := sp.Commit(ctx); err != nil {
		return "", "", err
	}
	return AvailabilitySyncEnqueued, "", nil
}

func apartmentPMSMapped(ctx context.Context, tx pgx.Tx, ownerID, aptID int64) (bool, error) {
	var hasTable bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('public.pms_property_map') IS NOT NULL`).Scan(&hasTable); err != nil {
		return false, err
	}
	if !hasTable {
		return false, nil
	}
	var mapped bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM pms_property_map
		WHERE owner_user_id = $1 AND apartment_id = $2 AND provider = 'channex'
		  AND external_property_id <> '' AND external_room_type_id <> ''
	) OR EXISTS (
		SELECT 1 FROM apartment a
		JOIN pms_space_category c ON c.id = a.space_category_id AND c.owner_user_id = a.owner_user_id
		WHERE a.id = $2 AND a.owner_user_id = $1
		  AND c.external_property_id <> '' AND c.external_room_type_id <> ''
	) OR EXISTS (
		SELECT 1 FROM apartment a
		JOIN apartment sib ON sib.space_category_id = a.space_category_id
		  AND sib.owner_user_id = a.owner_user_id AND sib.archived_at IS NULL
		JOIN pms_property_map pm ON pm.apartment_id = sib.id
		  AND pm.owner_user_id = a.owner_user_id AND pm.provider = 'channex'
		WHERE a.id = $2 AND a.owner_user_id = $1 AND a.space_category_id IS NOT NULL
		  AND pm.external_property_id <> '' AND pm.external_room_type_id <> ''
	)`, ownerID, aptID).Scan(&mapped)
	return mapped, err
}

// stayNightDays returns the occupied nights [from, to) as YYYY-MM-DD keys.
func stayNightDays(from, to string) map[string]struct{} {
	days := map[string]struct{}{}
	start, okFrom := parseISODate(from)
	end, okTo := parseISODate(to)
	if !okFrom || !okTo {
		return days
	}
	for d := start; d.Before(end); d = d.AddDate(0, 0, 1) {
		days[d.Format(time.DateOnly)] = struct{}{}
	}
	return days
}
