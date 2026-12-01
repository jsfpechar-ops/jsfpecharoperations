// Package telemetry implements zero-touch operational telemetry (plan Workstream B).
//
// Strictly privacy-first: zero guest PII (no names, passport numbers, birth
// dates, or emails) is ever stored in stay_event or returned in summaries.
// Works immediately against today's production tables and automatically writes
// to stay_event once migration 00031 is applied.
package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Stay lifecycle stages tracked for zero-touch measurement.
const (
	StageCreated           = "created"
	StageInvited           = "invited"
	StageFormStarted       = "form_started"
	StageFormComplete      = "form_complete"
	StageDoorCodeIssued    = "door_code_issued"
	StageFiled             = "filed"
	StageAccepted          = "accepted"
	StageRejected          = "rejected"
	StageFeeRecorded       = "fee_recorded"
	StageExceptionRaised   = "exception_raised"
	StageExceptionResolved = "exception_resolved"
)

var validStages = map[string]bool{
	StageCreated:           true,
	StageInvited:           true,
	StageFormStarted:       true,
	StageFormComplete:      true,
	StageDoorCodeIssued:    true,
	StageFiled:             true,
	StageAccepted:          true,
	StageRejected:          true,
	StageFeeRecorded:       true,
	StageExceptionRaised:   true,
	StageExceptionResolved: true,
}

// forbiddenPIIKeys guards stay_event.meta_json from accidentally carrying PII.
var forbiddenPIIKeys = []string{
	"passport", "doc_number", "document", "visa", "birth", "surname", "first_name",
	"guest_name", "email", "phone", "iban", "rodne", "password", "secret", "token",
}

// ValidateStage reports whether stage is a known stay_event stage.
func ValidateStage(stage string) bool {
	return validStages[strings.TrimSpace(stage)]
}

// SanitizeMeta encodes meta as JSON after rejecting any PII-looking key.
func SanitizeMeta(meta map[string]any) (string, error) {
	if len(meta) == 0 {
		return "{}", nil
	}
	for k := range meta {
		low := strings.ToLower(strings.TrimSpace(k))
		for _, bad := range forbiddenPIIKeys {
			if strings.Contains(low, bad) {
				return "", fmt.Errorf("telemetry: forbidden PII key %q in stay_event metadata", k)
			}
		}
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// StayEvent is one zero-PII lifecycle event for a stay.
type StayEvent struct {
	OwnerUserID   int64
	ApartmentID   *int64
	ReservationID *int64
	Stage         string
	ActorType     string
	GrantID       string
	Meta          map[string]any
	OccurredAt    time.Time
}

// RecordStayEvent inserts one row into stay_event when the table exists.
// Returns (false, nil) before migration 00031 so callers stay non-blocking.
func RecordStayEvent(ctx context.Context, pool *pgxpool.Pool, ev StayEvent) (bool, error) {
	if pool == nil || ev.OwnerUserID <= 0 {
		return false, nil
	}
	if !ValidateStage(ev.Stage) {
		return false, fmt.Errorf("telemetry: invalid stage %q", ev.Stage)
	}
	metaJSON, err := SanitizeMeta(ev.Meta)
	if err != nil {
		return false, err
	}
	var reg *string
	if err := pool.QueryRow(ctx, `SELECT to_regclass('public.stay_event')::text`).Scan(&reg); err != nil {
		return false, err
	}
	if reg == nil || *reg == "" {
		return false, nil
	}
	actor := strings.TrimSpace(ev.ActorType)
	if actor == "" {
		actor = "system"
	}
	at := ev.OccurredAt
	if at.IsZero() {
		at = time.Now().UTC()
	}
	_, err = pool.Exec(ctx, `
		INSERT INTO stay_event (owner_user_id, apartment_id, reservation_id, stage, actor_type, grant_id, meta_json, occurred_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		ev.OwnerUserID, ev.ApartmentID, ev.ReservationID, ev.Stage, actor,
		strings.TrimSpace(ev.GrantID), metaJSON, at.UTC().Format("2006-01-02T15:04:05+00:00"),
	)
	if err != nil {
		return false, err
	}
	return true, nil
}

// StayOutcome summarizes one stay's automation trajectory for Zero-Touch scoring.
type StayOutcome struct {
	ReservationID     int64
	FormComplete      bool
	DoorCodeIssued    bool
	Filed             bool
	Accepted          bool
	Rejected          bool
	ManualHostActions int
	HadException      bool
}

// ZeroTouchSummary contains the steering KPIs from docs/plans/autopilot-agentic.md §3.
type ZeroTouchSummary struct {
	WindowDays           int            `json:"window_days"`
	FromDate             string         `json:"from_date"`
	ToDate               string         `json:"to_date"`
	TotalStays           int            `json:"total_stays"`
	ZeroTouchStays       int            `json:"zero_touch_stays"`
	ZeroTouchRatePct     float64        `json:"zero_touch_rate_pct"`
	RejectedFilings      int            `json:"rejected_filings"`
	RejectedPer100       float64        `json:"rejected_per_100"`
	OpenExceptions       int            `json:"open_exceptions"`
	MedianResolveMinutes float64        `json:"median_resolve_minutes"`
	StageCounts          map[string]int `json:"stage_counts"`
}

// ComputeZeroTouch computes the steering KPIs deterministically from stay outcomes.
func ComputeZeroTouch(stays []StayOutcome, resolveMinutes []float64, openExceptions, windowDays int, fromDate, toDate string) ZeroTouchSummary {
	counts := map[string]int{
		StageCreated:        len(stays),
		StageFormComplete:   0,
		StageDoorCodeIssued: 0,
		StageFiled:          0,
		StageAccepted:       0,
		StageRejected:       0,
	}
	zeroTouch := 0
	for _, s := range stays {
		if s.FormComplete {
			counts[StageFormComplete]++
		}
		if s.DoorCodeIssued {
			counts[StageDoorCodeIssued]++
		}
		if s.Filed {
			counts[StageFiled]++
		}
		if s.Accepted {
			counts[StageAccepted]++
		}
		if s.Rejected {
			counts[StageRejected]++
		}
		if s.Accepted && !s.Rejected && s.ManualHostActions == 0 && !s.HadException {
			zeroTouch++
		}
	}
	var rate, rejPer100 float64
	if len(stays) > 0 {
		rate = math.Round((float64(zeroTouch)*100.0/float64(len(stays)))*10) / 10
	}
	if counts[StageFiled] > 0 {
		rejPer100 = math.Round((float64(counts[StageRejected])*100.0/float64(counts[StageFiled]))*10) / 10
	}
	return ZeroTouchSummary{
		WindowDays:           windowDays,
		FromDate:             fromDate,
		ToDate:               toDate,
		TotalStays:           len(stays),
		ZeroTouchStays:       zeroTouch,
		ZeroTouchRatePct:     rate,
		RejectedFilings:      counts[StageRejected],
		RejectedPer100:       rejPer100,
		OpenExceptions:       openExceptions,
		MedianResolveMinutes: medianFloat(resolveMinutes),
		StageCounts:          counts,
	}
}

func medianFloat(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	mid := len(cp) / 2
	var m float64
	if len(cp)%2 == 1 {
		m = cp[mid]
	} else {
		m = (cp[mid-1] + cp[mid]) / 2
	}
	return math.Round(m*10) / 10
}

// LiveZeroTouchSummary computes owner-scoped Zero-Touch metrics over the last
// windowDays directly from existing production tables (no migration required).
func LiveZeroTouchSummary(ctx context.Context, pool *pgxpool.Pool, ownerID int64, windowDays int, now time.Time) (ZeroTouchSummary, error) {
	if pool == nil {
		return ZeroTouchSummary{}, errors.New("telemetry: pool is nil")
	}
	if ownerID <= 0 {
		return ZeroTouchSummary{}, errors.New("telemetry: owner_user_id is required")
	}
	if windowDays <= 0 || windowDays > 365 {
		windowDays = 30
	}
	toDate := now.UTC().Format("2006-01-02")
	fromDate := now.UTC().AddDate(0, 0, -windowDays).Format("2006-01-02")

	rows, err := pool.Query(ctx, `
		SELECT r.id,
		       COALESCE(r.registration_completed_at, '') <> '',
		       EXISTS (SELECT 1 FROM door_code dc WHERE dc.reservation_id = r.id AND dc.state = 'issued'),
		       EXISTS (SELECT 1 FROM guest g WHERE g.reservation_id = r.id AND g.archived_at IS NULL AND g.submission_id IS NOT NULL),
		       EXISTS (SELECT 1 FROM guest g WHERE g.reservation_id = r.id AND g.archived_at IS NULL AND g.submit_state = 'sent'),
		       EXISTS (SELECT 1 FROM guest g WHERE g.reservation_id = r.id AND g.archived_at IS NULL AND g.submit_state = 'error'),
		       EXISTS (SELECT 1 FROM alert al WHERE al.reservation_id = r.id AND al.owner_user_id = $1),
		       CASE WHEN COALESCE(r.source, '') = 'manual' THEN 1 ELSE 0 END
		FROM reservation r
		JOIN apartment a ON a.id = r.apartment_id
		WHERE a.owner_user_id = $1
		  AND r.status = 'active'
		  AND r.archived_at IS NULL
		  AND COALESCE(r.source, '') <> 'demo'
		  AND substr(r.date_from, 1, 10) >= $2
		  AND substr(r.date_from, 1, 10) <= $3
		ORDER BY r.id DESC LIMIT 500`, ownerID, fromDate, toDate)
	if err != nil {
		return ZeroTouchSummary{}, err
	}
	defer rows.Close()

	var stays []StayOutcome
	for rows.Next() {
		var s StayOutcome
		if err := rows.Scan(
			&s.ReservationID, &s.FormComplete, &s.DoorCodeIssued,
			&s.Filed, &s.Accepted, &s.Rejected, &s.HadException, &s.ManualHostActions,
		); err != nil {
			return ZeroTouchSummary{}, err
		}
		stays = append(stays, s)
	}
	if err := rows.Err(); err != nil {
		return ZeroTouchSummary{}, err
	}

	var openAlerts, openQuestions int
	_ = pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM alert
		WHERE owner_user_id = $1 AND resolved_at IS NULL AND COALESCE(user_dismissed, 0) = 0`,
		ownerID,
	).Scan(&openAlerts)
	_ = pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM guest_question q
		JOIN apartment a ON a.id = q.apartment_id
		WHERE a.owner_user_id = $1 AND q.status = 'open'`,
		ownerID,
	).Scan(&openQuestions)

	return ComputeZeroTouch(stays, nil, openAlerts+openQuestions, windowDays, fromDate, toDate), nil
}
