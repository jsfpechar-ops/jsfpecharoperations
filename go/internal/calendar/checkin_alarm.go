package calendar

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/deadlines"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ubyport"
)

const (
	checkInIncompleteAlertKind = "guest_incomplete_checkin"
	checkInReminderMailKind    = "reminder_host"
)

type checkInAlarmRow struct {
	ID            int64
	ApartmentID   int64
	DateFrom      string
	DateTo        string
	Source        string
	Declared      *int64
	Override      *int64
	Reduced       *int64
	CheckinHour   *int64
	InternalName  string
	UbyName       string
	OwnerUserID   *int64
	LegalEntityID *int64
	ClaimState    string
	EmailMasked   string
}

const checkInAlarmRowsSQL = `
SELECT r.id, r.apartment_id, r.date_from, r.date_to, COALESCE(r.source, ''),
       r.declared_guests, r.expected_guests_override, r.lead_reduced_guests,
       a.checkin_hour, COALESCE(a.internal_name, ''), COALESCE(a.uby_name, ''),
       a.owner_user_id, a.legal_entity_id,
       COALESCE(c.state, ''), COALESCE(c.email_masked, '')
FROM reservation r
JOIN apartment a ON a.id = r.apartment_id
LEFT JOIN reservation_claim c ON c.reservation_id = r.id
WHERE r.status = 'active' AND r.archived_at IS NULL AND a.active = 1
  AND a.archived_at IS NULL AND COALESCE(r.source, '') != 'demo'
  AND r.date_from >= $1 AND r.date_from <= $2
ORDER BY r.id`

// RunCheckInIncompleteAlarm checks active non-demo stays arriving today once
// the property's check-in hour (fallback 15:00 Europe/Prague) has started.
// When guest registration is still incomplete it raises the warning alert
// guest_incomplete_checkin:<id> and queues a distinct host email with
// idempotency key reminder_host:checkin:<id>:<YYYY-MM-DD>. When forms complete
// or check-in day has passed it resolves the alert automatically.
func RunCheckInIncompleteAlarm(ctx context.Context, pool *pgxpool.Pool, getenv func(string) string, at time.Time) (int, error) {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	local := deadlines.LocalNow(at)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	windowStart := today.AddDate(0, 0, -7).Format("2006-01-02")
	todayStr := today.Format("2006-01-02")

	rows, err := pool.Query(ctx, checkInAlarmRowsSQL, windowStart, todayStr)
	if err != nil {
		return 0, err
	}
	var list []checkInAlarmRow
	for rows.Next() {
		var r checkInAlarmRow
		if err := rows.Scan(&r.ID, &r.ApartmentID, &r.DateFrom, &r.DateTo, &r.Source,
			&r.Declared, &r.Override, &r.Reduced,
			&r.CheckinHour, &r.InternalName, &r.UbyName,
			&r.OwnerUserID, &r.LegalEntityID,
			&r.ClaimState, &r.EmailMasked); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(list) == 0 {
		return 0, nil
	}

	stays := make([]AlertStay, 0, len(list))
	for _, r := range list {
		stays = append(stays, AlertStay{
			ID: r.ID, DateFrom: r.DateFrom, DateTo: r.DateTo,
			Declared: r.Declared, Override: r.Override, Reduced: r.Reduced,
		})
	}
	progress, err := AlertProgresses(ctx, pool, getenv, stays, at)
	if err != nil {
		return 0, err
	}
	aptMeta, err := LoadAptActivityMeta(ctx, pool, nil)
	if err != nil {
		return 0, err
	}
	dismissed, err := LoadDismissedAlertKeys(ctx, pool, nil)
	if err != nil {
		return 0, err
	}

	type eligibleCheckIn struct {
		row         checkInAlarmRow
		propName    string
		progress    AlertProgress
		checkInHour int
		hostEmail   string
	}
	var eligible []eligibleCheckIn

	raised := 0
	for _, r := range list {
		p := progress[r.ID]
		complete := p.Status == "reported" || p.Status == "not_required" ||
			(p.Expected != nil && p.Filled >= *p.Expected && p.Incomplete == 0)
		dedupeKey := fmt.Sprintf("%s:%d", checkInIncompleteAlertKind, r.ID)
		suppressed, _ := ShouldSuppressEmptyStay(EmptyStayPolicyInput{
			Filled:    p.Filled,
			Source:    r.Source,
			DateFrom:  r.DateFrom,
			DateTo:    r.DateTo,
			Today:     today,
			Meta:      aptMeta[r.ApartmentID],
			Dismissed: dismissed[dedupeKey] || dismissed[StayDismissedKey(r.ID)],
		})

		if r.DateFrom != todayStr || complete || suppressed {
			if err := ubyport.ResolveAlert(ctx, pool, dedupeKey); err != nil {
				return raised, err
			}
			continue
		}

		var chPtr *int
		if r.CheckinHour != nil {
			v := int(*r.CheckinHour)
			chPtr = &v
		}
		checkInHour := ubyport.EffectiveCheckinHour(chPtr)
		if local.Hour() < checkInHour {
			continue
		}

		propName := strings.TrimSpace(r.InternalName)
		if propName == "" {
			propName = strings.TrimSpace(r.UbyName)
		}
		aptID := r.ApartmentID
		resID := r.ID
		if err := ubyport.RaiseAlert(ctx, pool, "warning", checkInIncompleteAlertKind,
			propName+" · check-in started", "Forms incomplete", dedupeKey,
			&aptID, &resID, nil, nil); err != nil {
			return raised, err
		}
		raised++

		if mailBackendEnabled(getenv) {
			hostEmail, err := lookupLegalEntityEmail(ctx, pool, r.LegalEntityID)
			if err != nil {
				return raised, err
			}
			if hostEmail != "" {
				eligible = append(eligible, eligibleCheckIn{
					row:         r,
					propName:    propName,
					progress:    p,
					checkInHour: checkInHour,
					hostEmail:   hostEmail,
				})
			}
		}
	}

	if len(eligible) == 0 {
		return raised, nil
	}

	// Group eligible stays by owner (or recipient email if owner is nil) so a
	// host with 2+ stays arriving today receives one coalesced digest email.
	var groupOrder []string
	groups := make(map[string][]eligibleCheckIn)
	for _, item := range eligible {
		gk := "email:" + strings.ToLower(item.hostEmail)
		if item.row.OwnerUserID != nil {
			gk = fmt.Sprintf("owner:%d", *item.row.OwnerUserID)
		}
		if _, seen := groups[gk]; !seen {
			groupOrder = append(groupOrder, gk)
		}
		groups[gk] = append(groups[gk], item)
	}

	for _, gk := range groupOrder {
		items := groups[gk]
		if len(items) == 1 {
			it := items[0]
			if err := enqueueCheckInHostMail(ctx, pool, getenv, it.row, it.hostEmail, it.propName, it.progress, it.checkInHour, today); err != nil {
				return raised, err
			}
			continue
		}
		digestItems := make([]checkInDigestEntry, 0, len(items))
		for _, it := range items {
			digestItems = append(digestItems, checkInDigestEntry{
				row:      it.row,
				propName: it.propName,
				progress: it.progress,
			})
		}
		if err := enqueueCheckInHostDigestMail(ctx, pool, getenv, items[0].row.OwnerUserID, items[0].hostEmail, digestItems, today); err != nil {
			return raised, err
		}
	}
	return raised, nil
}

type checkInDigestEntry struct {
	row      checkInAlarmRow
	propName string
	progress AlertProgress
}

func lookupLegalEntityEmail(ctx context.Context, pool *pgxpool.Pool, legalEntityID *int64) (string, error) {
	if legalEntityID == nil || *legalEntityID == 0 {
		return "", nil
	}
	var rawEmail string
	err := pool.QueryRow(ctx, `SELECT COALESCE(contact_email, '') FROM legal_entity WHERE id = $1`, *legalEntityID).Scan(&rawEmail)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	hostEmail := strings.TrimSpace(rawEmail)
	if hostEmail == "" || !strings.Contains(hostEmail, "@") {
		return "", nil
	}
	return hostEmail, nil
}

func enqueueCheckInHostMail(
	ctx context.Context,
	pool *pgxpool.Pool,
	getenv func(string) string,
	r checkInAlarmRow,
	hostEmail string,
	propName string,
	p AlertProgress,
	checkInHour int,
	today time.Time,
) error {
	publicBase := strings.TrimRight(hostweb.PublicBase(getenv), "/")
	lang := mailnotify.HostMailLanguagePtr(ctx, pool, r.OwnerUserID)
	content := mailnotify.BuildReminderHost(publicBase, mailnotify.ReminderHostInput{
		Lang:           lang,
		PropertyName:   propName,
		Date:           mailnotify.FormatDateLocale(lang, today.Format("2006-01-02")),
		Assigned:       r.EmailMasked,
		StayURL:        strings.TrimRight(hostweb.AppBase(getenv), "/") + fmt.Sprintf("/reservations/%d#now", r.ID),
		Claimed:        r.ClaimState == "claimed",
		Filled:         p.Filled,
		Expected:       p.Expected,
		CheckInStarted: true,
		CheckInHour:    checkInHour,
	})
	payloadBytes, err := json.Marshal(map[string]string{
		"text": content.Text,
		"lang": lang,
		"html": content.HTML,
	})
	if err != nil {
		return err
	}
	aptID := r.ApartmentID
	resID := r.ID
	_, err = ubyport.EnqueueMail(ctx, pool, ubyport.OutboxMail{
		Kind:          checkInReminderMailKind,
		Key:           fmt.Sprintf("reminder_host:checkin:%d:%s", r.ID, r.DateFrom),
		To:            hostEmail,
		Subject:       content.Subject,
		Payload:       string(payloadBytes),
		OwnerUserID:   r.OwnerUserID,
		ApartmentID:   &aptID,
		ReservationID: &resID,
	})
	return err
}

func enqueueCheckInHostDigestMail(
	ctx context.Context,
	pool *pgxpool.Pool,
	getenv func(string) string,
	ownerUserID *int64,
	hostEmail string,
	items []checkInDigestEntry,
	today time.Time,
) error {
	publicBase := strings.TrimRight(hostweb.PublicBase(getenv), "/")
	appBase := strings.TrimRight(hostweb.AppBase(getenv), "/")
	lang := mailnotify.HostMailLanguagePtr(ctx, pool, ownerUserID)
	todayISO := today.Format("2006-01-02")
	dateLabel := mailnotify.FormatDateLocale(lang, todayISO)

	digestStays := make([]mailnotify.ReminderHostDigestItem, 0, len(items))
	for _, it := range items {
		digestStays = append(digestStays, mailnotify.ReminderHostDigestItem{
			PropertyName: it.propName,
			Date:         dateLabel,
			Filled:       it.progress.Filled,
			Expected:     it.progress.Expected,
			Claimed:      it.row.ClaimState == "claimed",
		})
	}
	content := mailnotify.BuildReminderHostDigest(publicBase, mailnotify.ReminderHostDigestInput{
		Lang:      lang,
		Date:      dateLabel,
		ActionURL: appBase + "/#needs-action",
		Stays:     digestStays,
	})
	payloadBytes, err := json.Marshal(map[string]string{
		"text": content.Text,
		"lang": lang,
		"html": content.HTML,
	})
	if err != nil {
		return err
	}
	ownerKey := "0"
	if ownerUserID != nil {
		ownerKey = fmt.Sprintf("%d", *ownerUserID)
	}
	_, err = ubyport.EnqueueMail(ctx, pool, ubyport.OutboxMail{
		Kind:        checkInReminderMailKind,
		Key:         fmt.Sprintf("reminder_host:checkin_digest:%s:%s", ownerKey, todayISO),
		To:          hostEmail,
		Subject:     content.Subject,
		Payload:     string(payloadBytes),
		OwnerUserID: ownerUserID,
	})
	return err
}

func mailBackendEnabled(getenv func(string) string) bool {
	b := strings.ToLower(strings.TrimSpace(getenv("UBYHOST_MAIL_BACKEND")))
	return b != "" && b != "disabled" && b != "off" && b != "none"
}
