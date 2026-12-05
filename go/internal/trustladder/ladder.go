package trustladder

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/actions"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/telemetry"
)

type Level string

const (
	LevelManual     Level = "manual"
	LevelSupervised Level = "supervised"
	LevelAutopilot  Level = "autopilot"
)

type Decision string

const (
	DecisionAllow           Decision = "allow"
	DecisionRequireApproval Decision = "require_approval"
	DecisionBlock           Decision = "block"
)

func LevelFromAutomationMode(mode string) Level {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "immediate", "autopilot":
		return LevelAutopilot
	case "scheduled", "supervised":
		return LevelSupervised
	default:
		return LevelManual
	}
}

func EvaluateAutonomy(level Level, tier int, isUbyPortAutoFile bool, clean *actions.CleanCheckResult) (Decision, string) {
	if tier >= 3 {
		return DecisionBlock, "tier3_hard_blocked"
	}
	if isUbyPortAutoFile {
		if level == LevelAutopilot && clean != nil && clean.ReadyToAutoFile && len(clean.Blockers) == 0 {
			return DecisionAllow, "clean_stay_autopilot"
		}
		return DecisionRequireApproval, "clean_check_or_level_required"
	}
	if tier == 0 {
		return DecisionAllow, "read_only"
	}
	if tier == 1 {
		if level == LevelAutopilot {
			return DecisionAllow, "autopilot_tier1"
		}
		return DecisionRequireApproval, "host_approval_required"
	}
	return DecisionRequireApproval, "tier2_requires_confirmation"
}

func SuggestUpgrade(level Level, totalStays, rejectedFilings int, zeroTouchPct float64) (bool, string) {
	if level == LevelAutopilot {
		return false, "already_autopilot"
	}
	if totalStays >= 5 && rejectedFilings == 0 && zeroTouchPct >= 90.0 {
		return true, "ready_for_autopilot"
	}
	return false, "more_clean_stays_needed"
}

type PropertyLadderStatus struct {
	ApartmentID    int64  `json:"apartment_id"`
	PropertyName   string `json:"property_name"`
	AutomationMode string `json:"automation_mode"`
	Level          Level  `json:"level"`
	CanGraduate    bool   `json:"can_graduate"`
	GraduateReason string `json:"graduate_reason"`
	URL            string `json:"url"`
}

type PortfolioLadderReport struct {
	WindowDays       int                    `json:"window_days"`
	ZeroTouchRatePct float64                `json:"zero_touch_rate_pct"`
	TotalStays       int                    `json:"total_stays"`
	RejectedFilings  int                    `json:"rejected_filings"`
	Properties       []PropertyLadderStatus `json:"properties"`
}

func PortfolioStatus(ctx context.Context, pool *pgxpool.Pool, ownerID int64, windowDays int, now time.Time) (PortfolioLadderReport, error) {
	if pool == nil {
		return PortfolioLadderReport{}, errors.New("database pool is required")
	}
	if ownerID <= 0 {
		return PortfolioLadderReport{}, errors.New("owner id is required")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	sum, err := telemetry.LiveZeroTouchSummary(ctx, pool, ownerID, windowDays, now)
	if err != nil {
		return PortfolioLadderReport{}, err
	}

	rows, err := pool.Query(ctx, `SELECT id, internal_name, COALESCE(automation_mode, 'scheduled')
FROM apartment
WHERE owner_user_id = $1 AND archived_at IS NULL
ORDER BY id ASC LIMIT 100`, ownerID)
	if err != nil {
		return PortfolioLadderReport{}, err
	}
	defer rows.Close()

	report := PortfolioLadderReport{
		WindowDays:       sum.WindowDays,
		ZeroTouchRatePct: sum.ZeroTouchRatePct,
		TotalStays:       sum.TotalStays,
		RejectedFilings:  sum.RejectedFilings,
		Properties:       []PropertyLadderStatus{},
	}
	for rows.Next() {
		var id int64
		var name, mode string
		if err := rows.Scan(&id, &name, &mode); err != nil {
			return PortfolioLadderReport{}, err
		}
		lvl := LevelFromAutomationMode(mode)
		if stored, err := LoadPropertyLevel(ctx, pool, id); err == nil {
			lvl = stored
		}
		canGrad, reason := SuggestUpgrade(lvl, sum.TotalStays, sum.RejectedFilings, sum.ZeroTouchRatePct)
		report.Properties = append(report.Properties, PropertyLadderStatus{
			ApartmentID:    id,
			PropertyName:   name,
			AutomationMode: mode,
			Level:          lvl,
			CanGraduate:    canGrad,
			GraduateReason: reason,
			URL:            fmt.Sprintf("/apartments/%d/reporting", id),
		})
	}
	if err := rows.Err(); err != nil {
		return PortfolioLadderReport{}, err
	}
	return report, nil
}
