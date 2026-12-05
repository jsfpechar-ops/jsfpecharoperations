package trustladder

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/actions"
)

type GateInput struct {
	OwnerID         int64
	ApartmentID     int64
	ReservationID   int64
	ActionType      string
	Tier            int
	ExplicitConfirm bool
	Now             time.Time
}

type GateResult struct {
	Allowed  bool
	Decision Decision
	Level    Level
	Reason   string
}

func IsIrreversibleAction(actionType string) bool {
	switch actionType {
	case "ubyport_submit", "submit_ubyport", "file_ubyport",
		"issue_invoice", "finalize_invoice",
		"delete_property", "delete_stay", "cancel_stay":
		return true
	}
	return false
}

func isFilingAction(actionType string) bool {
	switch actionType {
	case "ubyport_submit", "submit_ubyport", "file_ubyport":
		return true
	}
	return false
}

func CheckActionGate(ctx context.Context, pool *pgxpool.Pool, in GateInput) GateResult {
	apartmentID := in.ApartmentID
	if apartmentID == 0 && in.ReservationID > 0 && pool != nil {
		_ = pool.QueryRow(ctx, `SELECT apartment_id FROM reservation WHERE id = $1`, in.ReservationID).Scan(&apartmentID)
	}

	level := LevelManual
	if apartmentID > 0 {
		if lvl, err := LoadPropertyLevel(ctx, pool, apartmentID); err == nil {
			level = lvl
		}
	}

	var clean *actions.CleanCheckResult
	if isFilingAction(in.ActionType) && pool != nil && in.ReservationID > 0 && in.Tier > 0 && in.Tier < 3 {
		res, err := actions.CheckFilingReadiness(ctx, pool, actions.Actor{Type: actions.ActorHost, OwnerUserID: in.OwnerID}, in.ReservationID, in.Now)
		if err == nil {
			c := res.Data
			clean = &c
		}
	}

	return gateWithLevel(in, level, clean)
}

func gateWithLevel(in GateInput, level Level, clean *actions.CleanCheckResult) GateResult {
	if in.Tier >= 3 {
		return GateResult{Allowed: false, Decision: DecisionBlock, Level: level, Reason: "tier3_hard_blocked"}
	}
	if in.Tier == 0 {
		return GateResult{Allowed: true, Decision: DecisionAllow, Level: level, Reason: "read_only"}
	}

	if IsIrreversibleAction(in.ActionType) {
		if isFilingAction(in.ActionType) {
			if decision, reason := EvaluateAutonomy(level, in.Tier, true, clean); decision == DecisionAllow {
				return GateResult{Allowed: true, Decision: DecisionAllow, Level: level, Reason: reason}
			}
		}
		if !in.ExplicitConfirm {
			return GateResult{Allowed: false, Decision: DecisionRequireApproval, Level: level, Reason: "irreversible_requires_confirmation"}
		}
		return GateResult{Allowed: true, Decision: DecisionAllow, Level: level, Reason: "confirmed_or_permitted"}
	}

	if !in.ExplicitConfirm {
		if decision, _ := EvaluateAutonomy(level, in.Tier, false, nil); decision != DecisionAllow {
			reason := "tier_requires_confirmation"
			if level == LevelManual {
				reason = "manual_level_requires_confirmation"
			}
			return GateResult{Allowed: false, Decision: DecisionRequireApproval, Level: level, Reason: reason}
		}
	}

	return GateResult{Allowed: true, Decision: DecisionAllow, Level: level, Reason: "confirmed_or_permitted"}
}
