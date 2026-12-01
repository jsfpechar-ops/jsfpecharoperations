package actions

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/deadlines"
)

// FilingTarget abstracts a statutory filing destination (plan C7 + A4).
// Today: "ubyport" and "stay_fee". Ready for a third target ("eturista")
// without reworking existing filing logic.
type FilingTarget interface {
	TargetID() string
	DeadlineForArrival(arrivalISO string) (time.Time, error)
	EvaluateCleanStay(snap StayFilingSnapshot, now time.Time) CleanCheckResult
}

// StayFilingSnapshot is the deterministic, zero-PII compliance view of one stay.
type StayFilingSnapshot struct {
	ReservationID        int64  `json:"reservation_id"`
	ApartmentID          int64  `json:"apartment_id"`
	PropertyName         string `json:"property_name"`
	DateFrom             string `json:"date_from"`
	DateTo               string `json:"date_to"`
	ExpectedGuests       int    `json:"expected_guests"`
	RegisteredGuests     int    `json:"registered_guests"`
	ReportableForeigners int    `json:"reportable_foreigners"`
	CompleteReportable   int    `json:"complete_reportable"`
	AlreadySent          int    `json:"already_sent"`
	FailedGuests         int    `json:"failed_guests"`
	CredentialsReady     bool   `json:"credentials_ready"`
	StayFeeRateCZK       int64  `json:"stay_fee_rate_czk"`
	OpenCriticalAlerts   int    `json:"open_critical_alerts"`
	AutomationMode       string `json:"automation_mode"`
}

// CleanBlocker explains one deterministic reason a stay cannot auto-file yet.
type CleanBlocker struct {
	Code      string `json:"code"`
	Fixer     string `json:"fixer"`
	MessageCS string `json:"message_cs"`
	MessageEN string `json:"message_en"`
}

// CleanCheckResult is the deterministic output of FilingTarget.EvaluateCleanStay (plan F3).
type CleanCheckResult struct {
	Target               string         `json:"target"`
	ReservationID        int64          `json:"reservation_id"`
	PropertyName         string         `json:"property_name"`
	DateFrom             string         `json:"date_from"`
	ReadyToAutoFile      bool           `json:"ready_to_auto_file"`
	Status               string         `json:"status"` // "ready" | "already_filed" | "not_required" | "blocked"
	StatutoryDeadline    string         `json:"statutory_deadline,omitempty"`
	HardAutoCap          string         `json:"hard_auto_cap,omitempty"`
	Urgency              string         `json:"urgency,omitempty"`
	ReportableForeigners int            `json:"reportable_foreigners"`
	CompleteReportable   int            `json:"complete_reportable"`
	AlreadySent          int            `json:"already_sent"`
	Blockers             []CleanBlocker `json:"blockers"`
}

// UbyPortTarget implements FilingTarget for Czech Foreign Police reporting
// (zákon č. 326/1999 Sb., 3 working days from arrival, hard auto-send cap -6h).
type UbyPortTarget struct{}

func (UbyPortTarget) TargetID() string { return "ubyport" }

func (UbyPortTarget) DeadlineForArrival(arrivalISO string) (time.Time, error) {
	t, ok := parseISODate(arrivalISO)
	if !ok {
		return time.Time{}, fmt.Errorf("invalid arrival date %q", arrivalISO)
	}
	return deadlines.ReportingDeadline(t), nil
}

func (u UbyPortTarget) EvaluateCleanStay(snap StayFilingSnapshot, now time.Time) CleanCheckResult {
	res := CleanCheckResult{
		Target:               u.TargetID(),
		ReservationID:        snap.ReservationID,
		PropertyName:         snap.PropertyName,
		DateFrom:             snap.DateFrom,
		ReportableForeigners: snap.ReportableForeigners,
		CompleteReportable:   snap.CompleteReportable,
		AlreadySent:          snap.AlreadySent,
		Blockers:             []CleanBlocker{},
	}

	if checkIn, ok := parseISODate(snap.DateFrom); ok {
		dl := deadlines.ReportingDeadline(checkIn)
		hardCap := dl.Add(-6 * time.Hour)
		res.StatutoryDeadline = dl.Format("2006-01-02 15:04") + " Europe/Prague"
		res.HardAutoCap = hardCap.Format("2006-01-02 15:04") + " Europe/Prague"
		res.Urgency = deadlines.Urgency(checkIn, deadlines.LocalNow(now))
	}

	if snap.RegisteredGuests > 0 && snap.ReportableForeigners == 0 {
		res.Status = "not_required"
		return res
	}
	if snap.ReportableForeigners > 0 && snap.AlreadySent >= snap.ReportableForeigners && snap.FailedGuests == 0 {
		res.Status = "already_filed"
		return res
	}

	if !snap.CredentialsReady {
		res.Blockers = append(res.Blockers, CleanBlocker{
			Code:      "police_setup_incomplete",
			Fixer:     "host",
			MessageCS: "Ubytování nemá kompletní přihlašovací údaje UbyPort (IDUB, zkratka, UBY-WS login a heslo).",
			MessageEN: "Property is missing complete UbyPort credentials (IDUB, mark, UBY-WS user and password).",
		})
	}
	if snap.RegisteredGuests == 0 {
		res.Blockers = append(res.Blockers, CleanBlocker{
			Code:      "guest_data_missing",
			Fixer:     "guest",
			MessageCS: "Zatím se neregistroval žádný host.",
			MessageEN: "No guest has completed registration yet.",
		})
	} else if snap.CompleteReportable < snap.ReportableForeigners {
		res.Blockers = append(res.Blockers, CleanBlocker{
			Code:      "guest_data_missing",
			Fixer:     "guest",
			MessageCS: fmt.Sprintf("Někteří zahraniční hosté nemají úplné údaje (%d/%d kompletních).", snap.CompleteReportable, snap.ReportableForeigners),
			MessageEN: fmt.Sprintf("Some foreign guests have incomplete registration fields (%d/%d complete).", snap.CompleteReportable, snap.ReportableForeigners),
		})
	}
	if snap.FailedGuests > 0 {
		res.Blockers = append(res.Blockers, CleanBlocker{
			Code:      "filing_rejected",
			Fixer:     "host",
			MessageCS: fmt.Sprintf("%d hlášení skončilo chybou a vyžaduje opravu před opakovaným odesláním.", snap.FailedGuests),
			MessageEN: fmt.Sprintf("%d guest filing(s) ended in error and need correction before re-filing.", snap.FailedGuests),
		})
	}
	if snap.OpenCriticalAlerts > 0 {
		res.Blockers = append(res.Blockers, CleanBlocker{
			Code:      "open_critical_alert",
			Fixer:     "host",
			MessageCS: "U pobytu nebo ubytování je otevřené kritické upozornění.",
			MessageEN: "There is an open critical alert on this stay or property.",
		})
	}

	if len(res.Blockers) == 0 && snap.ReportableForeigners > 0 {
		res.ReadyToAutoFile = true
		res.Status = "ready"
	} else {
		res.Status = "blocked"
	}
	return res
}

// StayFeeTarget implements FilingTarget for Czech municipal stay-fee remittance
// (zákon č. 565/1990 Sb.), keeping the interface proven for multiple targets.
type StayFeeTarget struct{}

func (StayFeeTarget) TargetID() string { return "stay_fee" }

func (StayFeeTarget) DeadlineForArrival(arrivalISO string) (time.Time, error) {
	t, ok := parseISODate(arrivalISO)
	if !ok {
		return time.Time{}, fmt.Errorf("invalid arrival date %q", arrivalISO)
	}
	nextMonth := time.Date(t.Year(), t.Month()+1, 15, 23, 59, 59, 0, time.UTC)
	return nextMonth, nil
}

func (s StayFeeTarget) EvaluateCleanStay(snap StayFilingSnapshot, _ time.Time) CleanCheckResult {
	res := CleanCheckResult{
		Target:        s.TargetID(),
		ReservationID: snap.ReservationID,
		PropertyName:  snap.PropertyName,
		DateFrom:      snap.DateFrom,
		Blockers:      []CleanBlocker{},
	}
	if dl, err := s.DeadlineForArrival(snap.DateFrom); err == nil {
		res.StatutoryDeadline = dl.Format("2006-01-02")
	}
	if snap.StayFeeRateCZK <= 0 {
		res.Blockers = append(res.Blockers, CleanBlocker{
			Code:      "fee_rate_missing",
			Fixer:     "host",
			MessageCS: "Ubytování nemá nastavenou sazbu poplatku z pobytu.",
			MessageEN: "Property has no municipal stay-fee rate configured.",
		})
		res.Status = "blocked"
		return res
	}
	res.ReadyToAutoFile = true
	res.Status = "ready"
	return res
}

// CheckFilingReadiness loads an owned stay's operational state from Postgres
// (zero raw passport PII) and evaluates UbyPortTarget.EvaluateCleanStay.
func CheckFilingReadiness(ctx context.Context, pool *pgxpool.Pool, actor Actor, reservationID int64, now time.Time) (Result[CleanCheckResult], error) {
	if err := ValidateExtendedActor(actor); err != nil {
		return Result[CleanCheckResult]{}, err
	}
	if pool == nil {
		return Result[CleanCheckResult]{}, &ActionError{Code: ErrInternal, MessageCS: "Databáze není dostupná.", MessageEN: "Database is not available."}
	}
	if reservationID <= 0 {
		return Result[CleanCheckResult]{}, &ActionError{Code: ErrInvalidInput, MessageCS: "Chybí číslo pobytu.", MessageEN: "reservation_id is required.", Field: "reservation_id"}
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	var snap StayFilingSnapshot
	var idub, mark, wsUser, wsPass string
	err := pool.QueryRow(ctx, `
		SELECT r.id, r.apartment_id, a.internal_name, substr(r.date_from,1,10), substr(r.date_to,1,10),
		       COALESCE(r.expected_guests_override, r.declared_guests, 0),
		       COALESCE(a.uby_idub,''), COALESCE(a.uby_mark,''), COALESCE(a.uby_ws_user,''), COALESCE(a.uby_ws_password_enc,''),
		       COALESCE(a.stay_fee_rate_czk, 0), COALESCE(a.automation_mode, 'scheduled')
		FROM reservation r
		JOIN apartment a ON a.id = r.apartment_id
		WHERE r.id = $1 AND a.owner_user_id = $2`,
		reservationID, actor.OwnerUserID,
	).Scan(
		&snap.ReservationID, &snap.ApartmentID, &snap.PropertyName, &snap.DateFrom, &snap.DateTo,
		&snap.ExpectedGuests, &idub, &mark, &wsUser, &wsPass,
		&snap.StayFeeRateCZK, &snap.AutomationMode,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Result[CleanCheckResult]{}, &ActionError{Code: ErrNotFound, MessageCS: "Pobyt nebyl nalezen.", MessageEN: "Stay not found."}
	}
	if err != nil {
		return Result[CleanCheckResult]{}, err
	}
	snap.CredentialsReady = strings.TrimSpace(idub) != "" &&
		strings.TrimSpace(mark) != "" &&
		strings.TrimSpace(wsUser) != "" &&
		strings.TrimSpace(wsPass) != ""

	rows, err := pool.Query(ctx, `
		SELECT COALESCE(nationality,''), COALESCE(submit_state,''),
		       COALESCE(NULLIF(filled_at,''), '') <> ''
		FROM guest
		WHERE reservation_id = $1 AND archived_at IS NULL`, reservationID)
	if err != nil {
		return Result[CleanCheckResult]{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var nat, st string
		var filled bool
		if err := rows.Scan(&nat, &st, &filled); err != nil {
			return Result[CleanCheckResult]{}, err
		}
		snap.RegisteredGuests++
		natCode := strings.ToUpper(strings.TrimSpace(nat))
		if natCode != "" && natCode != "CZE" {
			snap.ReportableForeigners++
			if filled || st == "sent" || st == "pending" {
				snap.CompleteReportable++
			}
			if st == "sent" {
				snap.AlreadySent++
			} else if st == "error" || st == "blocked" {
				snap.FailedGuests++
			}
		}
	}
	if err := rows.Err(); err != nil {
		return Result[CleanCheckResult]{}, err
	}

	_ = pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM alert
		WHERE owner_user_id = $1 AND resolved_at IS NULL AND COALESCE(user_dismissed, 0) = 0
		  AND level = 'critical'
		  AND (reservation_id = $2 OR apartment_id = $3)`,
		actor.OwnerUserID, snap.ReservationID, snap.ApartmentID,
	).Scan(&snap.OpenCriticalAlerts)

	check := UbyPortTarget{}.EvaluateCleanStay(snap, now)
	return Result[CleanCheckResult]{
		DryRun:  true,
		Summary: fmt.Sprintf("UbyPort readiness for stay #%d (%s): %s", snap.ReservationID, snap.PropertyName, check.Status),
		Data:    check,
	}, nil
}
