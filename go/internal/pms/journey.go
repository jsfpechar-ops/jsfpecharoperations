package pms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	_ "time/tzdata" // Europe/Prague must load on a slim image

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	JourneyKindWelcome     = "welcome"
	JourneyKindReminder24h = "reminder_24h"
	JourneyKindAccessReady = "access_ready"

	JourneyKindCheckoutMorning = "checkout_morning"
	JourneyKindPostStayPulse   = "post_stay_pulse"
	journeySweepLimit          = 50

	journeyMorningOpenHour  = 7
	journeyCheckoutHour     = 11
	journeyAccessBlockedMsg = "pms_access_ready_blocked"
	journeyWelcomeFailedMsg = "pms_welcome_failed_recovery"
)

var pragueLoc = mustLoadPrague()

func mustLoadPrague() *time.Location {
	loc, err := time.LoadLocation("Europe/Prague")
	if err != nil {
		panic(err)
	}
	return loc
}

// BookingMessageSender delivers one booking-scoped OTA message with zero retries
// and returns the provider's message ID.
type BookingMessageSender interface {
	SendBookingMessageWithID(ctx context.Context, bookingID, body string) (string, error)
}

// JourneyRunner automates localized OTA welcome & T-24h check-in reminder
// messages containing the guest's permanent UbyHost check-in URL. Delivery is
// gated per property (pms_property_map.auto_welcome_enabled / auto_reminder_enabled)
// and enforces at-most-once sending via pms_journey_message UNIQUE(reservation_id, kind).
//
// ExpandedStages gates the access_ready, checkout_morning and post_stay_pulse
// stages. It is off by default and no workspace consent column exists for it yet,
// so those stages send nothing until the flag is turned on deliberately.
type JourneyRunner struct {
	Pool           *pgxpool.Pool
	Sender         BookingMessageSender
	ProviderName   string
	PublicBase     string
	Now            func() time.Time
	ExpandedStages bool
}

func (j *JourneyRunner) now() time.Time {
	if j.Now != nil {
		return j.Now()
	}
	return time.Now()
}

type journeyCandidate struct {
	OwnerUserID       int64
	ReservationID     int64
	ApartmentID       int64
	ApartmentName     string
	ExternalBookingID string
	GuestCountryISO   string
	LinkKey           string
}

// journeyOwnOrPooledSiblingSQL binds a pms_property_map row to a stay. The stay's
// own map always matches. A sibling map matches only when the space category is
// pooled (canonical Channex property and room type), so a title-only calendar
// group cannot inherit another listing's chat or auto-welcome settings.
func journeyOwnOrPooledSiblingSQL(ownerExpr string) string {
	return `(pm.apartment_id = r.apartment_id OR (
		a.space_category_id IS NOT NULL
		AND EXISTS (
			SELECT 1 FROM pms_space_category c
			WHERE c.id = a.space_category_id AND c.owner_user_id = ` + ownerExpr + `
			  AND COALESCE(c.external_property_id, '') <> ''
			  AND COALESCE(c.external_room_type_id, '') <> ''
		)
		AND pm.apartment_id IN (
			SELECT sib.id FROM apartment sib
			WHERE sib.owner_user_id = ` + ownerExpr + `
			  AND sib.space_category_id = a.space_category_id AND sib.archived_at IS NULL
		)
	))`
}

// ProcessPendingJourneys sends due welcome and T-24h reminder messages across
// all opted-in active properties. Each (reservation_id, kind) sends at most once.
// Stay dates and send windows are evaluated on the Europe/Prague civil calendar.
func (j *JourneyRunner) ProcessPendingJourneys(ctx context.Context) (sent, failed int, err error) {
	if j == nil || j.Pool == nil || j.Sender == nil {
		return 0, 0, nil
	}
	base := strings.TrimRight(strings.TrimSpace(j.PublicBase), "/")
	if base == "" {
		return 0, 0, nil
	}
	nowAt := j.now()
	now := nowAt.UTC()
	local := nowAt.In(pragueLoc)
	today := local.Format(time.DateOnly)
	tomorrow := local.AddDate(0, 0, 1).Format(time.DateOnly)

	if err := j.recoverBlocked(ctx, now); err != nil {
		slog.Warn("pms journey blocked sweep failed", "error", err)
	}

	welcomes, err := j.queryWelcomeCandidates(ctx, today, now)
	if err != nil {
		return 0, 0, fmt.Errorf("pms journey welcome query: %w", err)
	}
	for _, c := range welcomes {
		ok, serr := j.sendOne(ctx, c, JourneyKindWelcome, base, now)
		if serr != nil {
			failed++
			slog.Warn("pms journey welcome send failed", "reservation_id", c.ReservationID, "error", serr)
			continue
		}
		if ok {
			sent++
		}
	}

	reminders, err := j.queryReminderCandidates(ctx, today, tomorrow)
	if err != nil {
		return sent, failed, fmt.Errorf("pms journey reminder query: %w", err)
	}
	for _, c := range reminders {
		ok, serr := j.sendOne(ctx, c, JourneyKindReminder24h, base, now)
		if serr != nil {
			failed++
			slog.Warn("pms journey reminder send failed", "reservation_id", c.ReservationID, "error", serr)
			continue
		}
		if ok {
			sent++
		}
	}

	if !j.ExpandedStages {
		return sent, failed, nil
	}

	yesterday := local.AddDate(0, 0, -1).Format(time.DateOnly)
	stageSweeps := []struct {
		kind  string
		query func() ([]journeyCandidate, error)
	}{
		{JourneyKindAccessReady, func() ([]journeyCandidate, error) {
			return j.queryAccessReadyCandidates(ctx, today, tomorrow, journeyBeforeCheckout(local))
		}},
		{JourneyKindCheckoutMorning, func() ([]journeyCandidate, error) {
			if !journeyMorningOpen(local) {
				return nil, nil
			}
			return j.queryCheckoutCandidates(ctx, today)
		}},
		{JourneyKindPostStayPulse, func() ([]journeyCandidate, error) { return j.queryPostStayCandidates(ctx, yesterday) }},
	}
	for _, sweep := range stageSweeps {
		cands, qerr := sweep.query()
		if qerr != nil {
			return sent, failed, fmt.Errorf("pms journey %s query: %w", sweep.kind, qerr)
		}
		for _, c := range cands {
			ok, serr := j.sendOne(ctx, c, sweep.kind, base, now)
			if serr != nil {
				failed++
				slog.Warn("pms journey send failed", "kind", sweep.kind, "reservation_id", c.ReservationID, "error", serr)
				continue
			}
			if ok {
				sent++
			}
		}
	}

	return sent, failed, nil
}

func journeyMorningOpen(local time.Time) bool {
	return local.Hour() >= journeyMorningOpenHour && local.Hour() < journeyCheckoutHour
}

func journeyBeforeCheckout(local time.Time) bool {
	return local.Hour() < journeyCheckoutHour
}

func isExpandedJourneyKind(kind string) bool {
	switch kind {
	case JourneyKindAccessReady, JourneyKindCheckoutMorning, JourneyKindPostStayPulse:
		return true
	}
	return false
}

// isConfirmedDelivered reports that the OTA accepted the message.
func isConfirmedDelivered(state string) bool {
	return state == "sent"
}

// isConfirmedFailure reports a definitive provider refusal. Ambiguous states
// (sending, unknown_outcome) are not failures and keep blocking duplicates.
func isConfirmedFailure(state string) bool {
	return state == "failed"
}

func (j *JourneyRunner) queryWelcomeCandidates(ctx context.Context, today string, now time.Time) ([]journeyCandidate, error) {
	cutoff := stamp(now.AddDate(0, 0, -7))
	rows, err := j.Pool.Query(ctx, `SELECT DISTINCT ON (r.id)
		src.owner_user_id, r.id, r.apartment_id, COALESCE(a.internal_name, ''),
		src.external_booking_id, COALESCE(src.guest_country_iso, ''),
		COALESCE(NULLIF((SELECT s.slug FROM apartment_slug s WHERE s.apartment_id = a.id ORDER BY s.slug ASC LIMIT 1), ''), COALESCE(a.permalink_token, '')) AS link_key
	FROM reservation r
	JOIN reservation_external_source src ON src.reservation_id = r.id
	JOIN apartment a ON a.id = r.apartment_id AND a.owner_user_id = src.owner_user_id
	JOIN pms_property_map pm ON pm.owner_user_id = src.owner_user_id AND pm.provider = src.provider
	  AND `+journeyOwnOrPooledSiblingSQL("src.owner_user_id")+`
	WHERE src.provider = $1
	  AND r.status = 'active'
	  AND r.unit_assignment_state = 'assigned'
	  AND r.archived_at IS NULL
	  AND r.date_to >= $2
	  AND r.created_at::timestamptz >= $3::timestamptz
	  AND pm.status = 'active'
	  AND pm.chat_enabled = true
	  AND pm.auto_welcome_enabled = true
	  AND a.archived_at IS NULL
	  AND COALESCE(NULLIF((SELECT s.slug FROM apartment_slug s WHERE s.apartment_id = a.id ORDER BY s.slug ASC LIMIT 1), ''), COALESCE(a.permalink_token, '')) <> ''
	  AND NOT EXISTS (
	      SELECT 1 FROM pms_journey_message jm
	      WHERE jm.reservation_id = r.id AND jm.kind = $4
	  )
	ORDER BY r.id ASC, (pm.apartment_id = r.apartment_id) DESC
	LIMIT $5`, j.ProviderName, today, cutoff, JourneyKindWelcome, journeySweepLimit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[journeyCandidate])
}

// queryReminderCandidates suppresses the same-day fallback only while the welcome
// is not a definitive failure: a delivered or ambiguous welcome still blocks a duplicate.
func (j *JourneyRunner) queryReminderCandidates(ctx context.Context, today, tomorrow string) ([]journeyCandidate, error) {
	rows, err := j.Pool.Query(ctx, `SELECT DISTINCT ON (r.id)
		src.owner_user_id, r.id, r.apartment_id, COALESCE(a.internal_name, ''),
		src.external_booking_id, COALESCE(src.guest_country_iso, ''),
		COALESCE(NULLIF((SELECT s.slug FROM apartment_slug s WHERE s.apartment_id = a.id ORDER BY s.slug ASC LIMIT 1), ''), COALESCE(a.permalink_token, '')) AS link_key
	FROM reservation r
	JOIN reservation_external_source src ON src.reservation_id = r.id
	JOIN apartment a ON a.id = r.apartment_id AND a.owner_user_id = src.owner_user_id
	JOIN pms_property_map pm ON pm.owner_user_id = src.owner_user_id AND pm.provider = src.provider
	  AND `+journeyOwnOrPooledSiblingSQL("src.owner_user_id")+`
	WHERE src.provider = $1
	  AND r.status = 'active'
	  AND r.unit_assignment_state = 'assigned'
	  AND r.archived_at IS NULL
	  AND r.date_from >= $2
	  AND r.date_from <= $3
	  AND COALESCE(r.registration_completed_at, '') = ''
	  AND NOT (r.date_from = $2 AND EXISTS (
	      SELECT 1 FROM pms_journey_message wm
	      WHERE wm.reservation_id = r.id AND wm.kind = $5 AND wm.state <> 'failed'
	  ))
	  AND (
	      SELECT COUNT(*) FROM guest g
	      WHERE g.reservation_id = r.id AND g.archived_at IS NULL
	        AND (COALESCE(g.filled_at, '') <> '' OR g.submit_state IN ('ready', 'sending', 'sent', 'accepted', 'not_required'))
	  ) < GREATEST(COALESCE(r.expected_guests_override, r.declared_guests, 1), 1)
	  AND pm.status = 'active'
	  AND pm.chat_enabled = true
	  AND pm.auto_reminder_enabled = true
	  AND a.archived_at IS NULL
	  AND COALESCE(NULLIF((SELECT s.slug FROM apartment_slug s WHERE s.apartment_id = a.id ORDER BY s.slug ASC LIMIT 1), ''), COALESCE(a.permalink_token, '')) <> ''
	  AND NOT EXISTS (
	      SELECT 1 FROM pms_journey_message jm
	      WHERE jm.reservation_id = r.id AND jm.kind = $4
	  )
	ORDER BY r.id ASC, (pm.apartment_id = r.apartment_id) DESC
	LIMIT $6`, j.ProviderName, today, tomorrow, JourneyKindReminder24h, JourneyKindWelcome, journeySweepLimit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[journeyCandidate])
}

func journeyStayCandidatesQuery(extraWhere string, limitArg int) string {
	return fmt.Sprintf(`SELECT DISTINCT ON (r.id)
		src.owner_user_id, r.id, r.apartment_id, COALESCE(a.internal_name, ''),
		src.external_booking_id, COALESCE(src.guest_country_iso, ''),
		COALESCE(NULLIF((SELECT s.slug FROM apartment_slug s WHERE s.apartment_id = a.id ORDER BY s.slug ASC LIMIT 1), ''), COALESCE(a.permalink_token, '')) AS link_key
	FROM reservation r
	JOIN reservation_external_source src ON src.reservation_id = r.id
	JOIN apartment a ON a.id = r.apartment_id AND a.owner_user_id = src.owner_user_id
	JOIN pms_property_map pm ON pm.owner_user_id = src.owner_user_id AND pm.provider = src.provider
	  AND `+journeyOwnOrPooledSiblingSQL("src.owner_user_id")+`
	WHERE src.provider = $1
	  AND r.status = 'active'
	  AND r.unit_assignment_state = 'assigned'
	  AND r.archived_at IS NULL
	  AND pm.status = 'active'
	  AND pm.chat_enabled = true
	  AND pm.auto_welcome_enabled = true
	  AND a.archived_at IS NULL
	  AND COALESCE(NULLIF((SELECT s.slug FROM apartment_slug s WHERE s.apartment_id = a.id ORDER BY s.slug ASC LIMIT 1), ''), COALESCE(a.permalink_token, '')) <> ''
	  AND NOT EXISTS (
	      SELECT 1 FROM pms_journey_message jm
	      WHERE jm.reservation_id = r.id AND jm.kind = $2
	  )
	  %s
	ORDER BY r.id ASC, (pm.apartment_id = r.apartment_id) DESC
	LIMIT $%d`, extraWhere, limitArg)
}

func (j *JourneyRunner) queryStayCandidates(ctx context.Context, kind, extraWhere string, extraArgs ...any) ([]journeyCandidate, error) {
	args := append([]any{j.ProviderName, kind}, extraArgs...)
	args = append(args, journeySweepLimit)
	rows, err := j.Pool.Query(ctx, journeyStayCandidatesQuery(extraWhere, len(args)), args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[journeyCandidate])
}

// queryAccessReadyCandidates selects in-window stays whose registration is complete
// and whose latest door code is issued. There is no default-to-issued fallback: a stay
// without a code row is not sent. On checkout day the stay stays eligible only before checkout time.
func (j *JourneyRunner) queryAccessReadyCandidates(ctx context.Context, today, tomorrow string, beforeCheckout bool) ([]journeyCandidate, error) {
	dateToOp := ">"
	if beforeCheckout {
		dateToOp = ">="
	}
	return j.queryStayCandidates(ctx, JourneyKindAccessReady, fmt.Sprintf(`AND r.date_from <= $3
	  AND r.date_to %s $4
	  AND COALESCE(r.registration_completed_at, '') <> ''
	  AND (SELECT dc.state FROM door_code dc WHERE dc.reservation_id = r.id ORDER BY dc.id DESC LIMIT 1) = 'issued'
	  AND a.ota_expanded_stages_enabled`, dateToOp), tomorrow, today)
}

// queryCheckoutCandidates does not require a door code: key-based homes can still be checked out.
func (j *JourneyRunner) queryCheckoutCandidates(ctx context.Context, today string) ([]journeyCandidate, error) {
	return j.queryStayCandidates(ctx, JourneyKindCheckoutMorning, `AND r.date_to = $3
	  AND a.ota_expanded_stages_enabled`, today)
}

func (j *JourneyRunner) queryPostStayCandidates(ctx context.Context, yesterday string) ([]journeyCandidate, error) {
	return j.queryStayCandidates(ctx, JourneyKindPostStayPulse, `AND r.date_to = $3
	  AND a.ota_expanded_stages_enabled`, yesterday)
}

// revalidateReady re-reads the stay at send time: assignment, chat mapping, lock code
// and the Prague-local window. It runs after the claim, so a failure leaves the claim for recovery.
func (j *JourneyRunner) revalidateReady(ctx context.Context, c journeyCandidate, kind string, at time.Time) (bool, error) {
	var dateFrom, dateTo, registeredAt string
	doorCheck := ""
	if kind == JourneyKindAccessReady {
		doorCheck = ` AND (SELECT dc.state FROM door_code dc WHERE dc.reservation_id = r.id ORDER BY dc.id DESC LIMIT 1) = 'issued'`
	}
	err := j.Pool.QueryRow(ctx, `SELECT r.date_from::text, r.date_to::text, COALESCE(r.registration_completed_at, '')
		FROM reservation r
		JOIN apartment a ON a.id = r.apartment_id AND a.owner_user_id = $2 AND a.archived_at IS NULL
		WHERE r.id = $1 AND r.status = 'active' AND r.archived_at IS NULL AND r.unit_assignment_state = 'assigned'
		  AND EXISTS (
		      SELECT 1 FROM pms_property_map pm
		      WHERE pm.owner_user_id = $2 AND pm.provider = $3 AND pm.status = 'active'
		        AND pm.chat_enabled = true AND pm.auto_welcome_enabled = true
		        AND `+journeyOwnOrPooledSiblingSQL("$2")+`
		  )
		  AND a.ota_expanded_stages_enabled`+doorCheck,
		c.ReservationID, c.OwnerUserID, j.ProviderName).Scan(&dateFrom, &dateTo, &registeredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return journeyStayWindowOpen(kind, dateFrom, dateTo, registeredAt != "", at.In(pragueLoc)), nil
}

// journeyStayWindowOpen evaluates the send window on the Prague-local civil date.
func journeyStayWindowOpen(kind, dateFrom, dateTo string, registered bool, local time.Time) bool {
	today := local.Format(time.DateOnly)
	tomorrow := local.AddDate(0, 0, 1).Format(time.DateOnly)
	yesterday := local.AddDate(0, 0, -1).Format(time.DateOnly)
	switch kind {
	case JourneyKindAccessReady:
		if !registered || dateFrom > tomorrow || dateTo < today {
			return false
		}
		return dateTo > today || journeyBeforeCheckout(local)
	case JourneyKindCheckoutMorning:
		return dateTo == today && journeyMorningOpen(local)
	case JourneyKindPostStayPulse:
		return dateTo == yesterday
	}
	return false
}

// recoverBlocked deletes claim rows that send-time revalidation refused. A blocked row
// never reached Channex, so deleting it after an hour keeps the at-most-once guarantee and
// lets a later sweep select the stay again if its window, lock or consent has been restored.
func (j *JourneyRunner) recoverBlocked(ctx context.Context, now time.Time) error {
	_, err := j.Pool.Exec(ctx, `DELETE FROM pms_journey_message WHERE state = 'blocked' AND created_at < $1`,
		stamp(now.Add(-time.Hour)))
	return err
}

func (j *JourneyRunner) sendOne(ctx context.Context, c journeyCandidate, kind, base string, now time.Time) (bool, error) {
	// Reconfirm reservation eligibility AND refresh the current assigned apartment
	// and link key right before claiming/sending so a unit move after candidate
	// selection never sends a stale or placeholder link.
	var curAptID int64
	var curAptName, curLinkKey, curOTA string
	err := j.Pool.QueryRow(ctx, `SELECT r.apartment_id, COALESCE(a.internal_name, ''),
		COALESCE(NULLIF((SELECT s.slug FROM apartment_slug s WHERE s.apartment_id = a.id ORDER BY s.slug ASC LIMIT 1), ''), COALESCE(a.permalink_token, '')),
		COALESCE((SELECT src.ota_name FROM reservation_external_source src WHERE src.reservation_id = r.id AND src.owner_user_id = $2 LIMIT 1), '')
		FROM reservation r
		JOIN apartment a ON a.id = r.apartment_id AND a.owner_user_id = $2
		WHERE r.id = $1 AND r.status = 'active' AND r.archived_at IS NULL
		  AND r.unit_assignment_state = 'assigned' AND a.archived_at IS NULL`,
		c.ReservationID, c.OwnerUserID).Scan(&curAptID, &curAptName, &curLinkKey, &curOTA)
	if errors.Is(err, pgx.ErrNoRows) || curLinkKey == "" {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	c.ApartmentID = curAptID
	c.ApartmentName = curAptName
	c.LinkKey = curLinkKey

	lang := JourneyLangForCountry(c.GuestCountryISO)
	checkInURL := fmt.Sprintf("%s/l/%s/%d", base, c.LinkKey, c.ReservationID)
	body := JourneyMessageBodyForOTA(kind, lang, c.ApartmentName, checkInURL, curOTA)
	nowStr := stamp(now)

	// Atomic at-most-once claim before contacting Channex.
	var rowID int64
	err = j.Pool.QueryRow(ctx, `INSERT INTO pms_journey_message (
		owner_user_id, reservation_id, apartment_id, provider, external_booking_id,
		kind, lang, state, external_message_id, last_error, created_at, sent_at
	) VALUES ($1, $2, $3, $4, $5, $6, $7, 'sending', '', '', $8, NULL)
	ON CONFLICT (reservation_id, kind) DO NOTHING
	RETURNING id`,
		c.OwnerUserID, c.ReservationID, c.ApartmentID, j.ProviderName, c.ExternalBookingID,
		kind, lang, nowStr,
	).Scan(&rowID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	if isExpandedJourneyKind(kind) {
		ok, rerr := j.revalidateReady(ctx, c, kind, now)
		if rerr != nil || !ok {
			detail := "stay no longer matches its window, lock or chat mapping at send time (" + kind + ")"
			if rerr != nil {
				detail = "send-time revalidation failed (" + kind + ")"
			}
			if _, uerr := j.Pool.Exec(ctx, `UPDATE pms_journey_message SET state = 'blocked', last_error = $2
				WHERE id = $1 AND state = 'sending'`, rowID, detail); uerr != nil {
				return false, uerr
			}
			_ = insertException(ctx, j.Pool, c.OwnerUserID, c.ApartmentID, c.ReservationID, journeyAccessBlockedMsg, "warning", detail)
			return false, rerr
		}
	}

	outcomeCtx, cancelOutcome := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancelOutcome()

	extID, sendErr := j.Sender.SendBookingMessageWithID(ctx, c.ExternalBookingID, body)
	if sendErr != nil {
		nextState := "unknown_outcome"
		if errors.Is(sendErr, ErrForbidden) || errors.Is(sendErr, ErrNotFound) {
			nextState = "failed"
		}
		_, _ = j.Pool.Exec(outcomeCtx, `UPDATE pms_journey_message
			SET state = $2, last_error = $3
			WHERE id = $1 AND state = 'sending'`,
			rowID, nextState, sendErr.Error())
		if kind == JourneyKindWelcome && isConfirmedFailure(nextState) {
			_ = insertException(outcomeCtx, j.Pool, c.OwnerUserID, c.ApartmentID, c.ReservationID, journeyWelcomeFailedMsg, "warning",
				"OTA welcome was refused; the same-day reminder fallback stays eligible")
		}
		return false, sendErr
	}

	_, err = j.Pool.Exec(outcomeCtx, `UPDATE pms_journey_message
		SET state = 'sent', external_message_id = $2, sent_at = $3, last_error = ''
		WHERE id = $1 AND state = 'sending'`,
		rowID, extID, nowStr)
	if err != nil {
		return false, err
	}

	stage := journeyStageFor(kind)
	meta, _ := json.Marshal(map[string]any{"provider": j.ProviderName, "kind": kind, "lang": lang})
	_, _ = j.Pool.Exec(outcomeCtx, `INSERT INTO stay_event (
		owner_user_id, apartment_id, reservation_id, stage, actor_type, grant_id, meta_json, occurred_at
	) VALUES ($1, $2, $3, $4, 'system', '', $5, $6)`,
		c.OwnerUserID, c.ApartmentID, c.ReservationID, stage, string(meta), nowStr)

	return true, nil
}

// JourneyLangForCountry returns "cs" for Czech/Slovak guests and "en" otherwise.
func JourneyLangForCountry(countryISO string) string {
	switch strings.ToUpper(strings.TrimSpace(countryISO)) {
	case "CZ", "CZE", "SK", "SVK":
		return "cs"
	default:
		return "en"
	}
}

// JourneyMessageBody renders a concise, localized OTA message with the guest's
// permanent UbyHost check-in link (zero em dashes).
func journeyStageFor(kind string) string {
	switch kind {
	case JourneyKindReminder24h:
		return "ota_reminder_sent"
	case JourneyKindAccessReady:
		return "ota_access_ready_sent"
	case JourneyKindCheckoutMorning:
		return "ota_checkout_morning_sent"
	case JourneyKindPostStayPulse:
		return "ota_post_stay_pulse_sent"
	default:
		return "ota_welcome_sent"
	}
}

// JourneyMessageBodyForOTA appends a plain-text recovery sentence for Airbnb and
// Booking.com threads, where the OTA may strip the check-in URL from the message.
func JourneyMessageBodyForOTA(kind, lang, apartmentName, checkInURL, otaName string) string {
	body := JourneyMessageBody(kind, lang, apartmentName, checkInURL)
	if !journeyNeedsLinkFallback(kind, otaName) {
		return body
	}
	if lang == "cs" {
		return body + " Pokud odkaz nevidíte nebo se neotevře, odpovězte prosím na tuto zprávu a pošleme vám ho znovu."
	}
	return body + " If you cannot see or open the link, reply to this message and we will send it to you again."
}

func journeyNeedsLinkFallback(kind, otaName string) bool {
	switch kind {
	case JourneyKindWelcome, JourneyKindReminder24h, JourneyKindAccessReady:
	default:
		return false
	}
	ota := strings.ToLower(otaName)
	return strings.Contains(ota, "airbnb") || strings.Contains(ota, "booking")
}

func JourneyMessageBody(kind, lang, apartmentName, checkInURL string) string {
	prop := strings.TrimSpace(apartmentName)
	switch kind {
	case JourneyKindAccessReady:
		if lang == "cs" {
			return fmt.Sprintf("Dobrý den, váš přístup na ubytování je připraven. Podrobnosti k příjezdu najdete na tomto odkazu: %s", checkInURL)
		}
		return fmt.Sprintf("Hello, your arrival access is ready. You can find your arrival details on this link: %s", checkInURL)
	case JourneyKindCheckoutMorning:
		if lang == "cs" {
			return "Dobrý den, dnes je den odjezdu. Děkujeme, že jste u nás byli. Pokud před odjezdem potřebujete pomoc, odpovězte prosím na tuto zprávu."
		}
		return "Hello, today is your check-out day. Thank you for staying with us. If you need anything before you leave, reply to this message."
	case JourneyKindPostStayPulse:
		if lang == "cs" {
			return "Dobrý den, děkujeme, že jste u nás byli. Doufáme, že se vám pobyt líbil. Pokud by něco mohlo být lepší, odpovězte prosím na tuto zprávu a rádi pomůžeme."
		}
		return "Hello, thank you for staying with us. We hope you enjoyed your stay. If anything could have been better, reply to this message and we will help."
	}
	if lang == "cs" {
		if kind == JourneyKindReminder24h {
			if prop != "" {
				return fmt.Sprintf("Dobrý den, těšíme se na váš zítřejší příjezd do %s. Prosíme o dokončení online check-inu ještě před příjezdem přes tento odkaz: %s", prop, checkInURL)
			}
			return fmt.Sprintf("Dobrý den, těšíme se na váš zítřejší příjezd. Prosíme o dokončení online check-inu ještě před příjezdem přes tento odkaz: %s", checkInURL)
		}
		if prop != "" {
			return fmt.Sprintf("Dobrý den, děkujeme za vaši rezervaci v %s. Aby byl váš příjezd rychlý a bez starostí, vyplňte prosím předem online check-in na tomto odkazu: %s", prop, checkInURL)
		}
		return fmt.Sprintf("Dobrý den, děkujeme za vaši rezervaci. Aby byl váš příjezd rychlý a bez starostí, vyplňte prosím předem online check-in na tomto odkazu: %s", checkInURL)
	}
	if kind == JourneyKindReminder24h {
		if prop != "" {
			return fmt.Sprintf("Hello, we look forward to welcoming you tomorrow at %s. Please complete your online check-in before arrival using this link: %s", prop, checkInURL)
		}
		return fmt.Sprintf("Hello, we look forward to welcoming you tomorrow. Please complete your online check-in before arrival using this link: %s", checkInURL)
	}
	if prop != "" {
		return fmt.Sprintf("Hello, thank you for booking %s. For a smooth arrival, please complete your online check-in ahead of time using this link: %s", prop, checkInURL)
	}
	return fmt.Sprintf("Hello, thank you for your reservation. For a smooth arrival, please complete your online check-in ahead of time using this link: %s", checkInURL)
}
