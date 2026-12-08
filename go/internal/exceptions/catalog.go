// Package exceptions implements the canonical 12-code operational exception
// catalogue and unified exception stream for UbyHost (Agentic Spine).
//
// It works today against existing tables (alert, guest_question, door_code)
// and automatically includes persistent agent_exception rows once migration
// 00031 is applied. Zero guest PII is ever stored or returned.
package exceptions

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Lifecycle states for agent_exception.state.
const (
	StateOpen     = "open"
	StateSnoozed  = "snoozed"
	StateResolved = "resolved"
	StateExpired  = "expired"
)

// Severity tiers.
const (
	SeverityCritical = "critical"
	SeverityWarning  = "warning"
	SeverityInfo     = "info"
)

// Fixed 12-code canonical operational exception catalogue.
const (
	CodeFeedBroken            = "feed_broken"
	CodeDatesOverlap          = "dates_overlap"
	CodeGuestDataMissing      = "guest_data_missing"
	CodeFilingRejected        = "filing_rejected"
	CodeFilingUnanswered      = "filing_unanswered"
	CodePoliceSetupIncomplete = "police_setup_incomplete"
	CodeLockCodeFailed        = "lock_code_failed"
	CodeLockOffline           = "lock_offline"
	CodeFeeRateMissing        = "fee_rate_missing"
	CodeInvoiceNotIssued      = "invoice_not_issued"
	CodeActionNeedsApproval   = "action_needs_approval"
	CodeLeonQuestionEscalated = "leon_question_escalated"
	CodePMSLowReview          = "pms_low_review"
)

// Transitions pins the allowed state transitions for agent_exception.state.
var Transitions = map[string][]string{
	StateOpen:     {StateSnoozed, StateResolved, StateExpired},
	StateSnoozed:  {StateOpen, StateResolved, StateExpired},
	StateResolved: {},
	StateExpired:  {},
}

// CanTransition reports whether transitioning from -> to is permitted.
func CanTransition(from, to string) bool {
	for _, allowed := range Transitions[from] {
		if allowed == to {
			return true
		}
	}
	return false
}

// CodeDef describes one canonical exception code.
type CodeDef struct {
	Code            string   `json:"code"`
	DefaultSeverity string   `json:"default_severity"`
	Fixer           string   `json:"fixer"` // "guest" | "host" | "system"
	TitleCS         string   `json:"title_cs"`
	TitleEN         string   `json:"title_en"`
	OneTapActions   []string `json:"one_tap_actions"`
}

// Catalogue holds all 13 canonical operational exception definitions.
var Catalogue = map[string]CodeDef{
	CodePMSLowReview: {
		Code: CodePMSLowReview, DefaultSeverity: SeverityWarning, Fixer: "host",
		TitleCS: "Nízké hodnocení hosta", TitleEN: "Low guest review",
		OneTapActions: []string{"open_reviews"},
	},
	CodeFeedBroken: {
		Code: CodeFeedBroken, DefaultSeverity: SeverityWarning, Fixer: "host",
		TitleCS: "Synchronizace kalendáře selhala", TitleEN: "Calendar sync failed",
		OneTapActions: []string{"sync_calendars", "open_property_calendars"},
	},
	CodeDatesOverlap: {
		Code: CodeDatesOverlap, DefaultSeverity: SeverityCritical, Fixer: "host",
		TitleCS: "Překrývající se pobyty", TitleEN: "Overlapping stays detected",
		OneTapActions: []string{"open_stay", "open_calendar"},
	},
	CodeGuestDataMissing: {
		Code: CodeGuestDataMissing, DefaultSeverity: SeverityWarning, Fixer: "guest",
		TitleCS: "Chybí údaje hosta k registraci", TitleEN: "Guest registration data missing",
		OneTapActions: []string{"show_guest_link", "send_reminder"},
	},
	CodeFilingRejected: {
		Code: CodeFilingRejected, DefaultSeverity: SeverityCritical, Fixer: "host",
		TitleCS: "UbyPort odmítl hlášení", TitleEN: "UbyPort rejected filing",
		OneTapActions: []string{"check_filing_readiness", "open_stay"},
	},
	CodeFilingUnanswered: {
		Code: CodeFilingUnanswered, DefaultSeverity: SeverityCritical, Fixer: "system",
		TitleCS: "Hlášení UbyPort čeká příliš dlouho", TitleEN: "UbyPort filing stalled",
		OneTapActions: []string{"check_filing_readiness", "open_reports"},
	},
	CodePoliceSetupIncomplete: {
		Code: CodePoliceSetupIncomplete, DefaultSeverity: SeverityCritical, Fixer: "host",
		TitleCS: "Neúplné nastavení UbyPort", TitleEN: "Police reporting setup incomplete",
		OneTapActions: []string{"open_property_reporting"},
	},
	CodeLockCodeFailed: {
		Code: CodeLockCodeFailed, DefaultSeverity: SeverityCritical, Fixer: "host",
		TitleCS: "Vydání kódu k zámku selhalo", TitleEN: "Door code issuance failed",
		OneTapActions: []string{"queue_door_code", "open_property_lock"},
	},
	CodeLockOffline: {
		Code: CodeLockOffline, DefaultSeverity: SeverityWarning, Fixer: "host",
		TitleCS: "Chytrý zámek je offline nebo vybitý", TitleEN: "Smart lock offline or low battery",
		OneTapActions: []string{"open_property_lock"},
	},
	CodeFeeRateMissing: {
		Code: CodeFeeRateMissing, DefaultSeverity: SeverityInfo, Fixer: "host",
		TitleCS: "Chybí sazba poplatku z pobytu", TitleEN: "Stay-fee rate not configured",
		OneTapActions: []string{"open_property_reporting"},
	},
	CodeInvoiceNotIssued: {
		Code: CodeInvoiceNotIssued, DefaultSeverity: SeverityInfo, Fixer: "host",
		TitleCS: "Faktura k pobytu nebyla vystavena", TitleEN: "Stay invoice not yet issued",
		OneTapActions: []string{"prepare_invoice_draft"},
	},
	CodeActionNeedsApproval: {
		Code: CodeActionNeedsApproval, DefaultSeverity: SeverityInfo, Fixer: "host",
		TitleCS: "Návrh akce čeká na schválení", TitleEN: "Proposed action awaits approval",
		OneTapActions: []string{"review_standing_instruction"},
	},
	CodeLeonQuestionEscalated: {
		Code: CodeLeonQuestionEscalated, DefaultSeverity: SeverityInfo, Fixer: "host",
		TitleCS: "Leon předal dotaz hosta", TitleEN: "Leon escalated a guest question",
		OneTapActions: []string{"reply_guest_question", "upsert_guide_card"},
	},
}

// LookupCode returns the canonical definition for code.
func LookupCode(code string) (CodeDef, bool) {
	def, ok := Catalogue[code]
	return def, ok
}

// MapAlertKindToCode normalizes a legacy alert.kind string into one of the 12 canonical codes.
func MapAlertKindToCode(kind string) string {
	k := strings.ToLower(strings.TrimSpace(kind))
	switch {
	case strings.Contains(k, "ical") || strings.Contains(k, "feed") || strings.Contains(k, "calendar"):
		return CodeFeedBroken
	case strings.Contains(k, "overlap") || strings.Contains(k, "double_book"):
		return CodeDatesOverlap
	case strings.Contains(k, "guest") || strings.Contains(k, "incomplete") || strings.Contains(k, "checkin") || strings.Contains(k, "deadline"):
		return CodeGuestDataMissing
	case strings.Contains(k, "reject") || strings.Contains(k, "submission_error") || strings.Contains(k, "ubyport_error"):
		return CodeFilingRejected
	case strings.Contains(k, "stall") || strings.Contains(k, "unanswered") || strings.Contains(k, "timeout"):
		return CodeFilingUnanswered
	case strings.Contains(k, "auth") || strings.Contains(k, "cred") || strings.Contains(k, "setup") || strings.Contains(k, "idub"):
		return CodePoliceSetupIncomplete
	case strings.Contains(k, "door_code") || strings.Contains(k, "pin_fail") || strings.Contains(k, "code_fail"):
		return CodeLockCodeFailed
	case strings.Contains(k, "lock") || strings.Contains(k, "ttlock") || strings.Contains(k, "battery"):
		return CodeLockOffline
	case strings.Contains(k, "fee"):
		return CodeFeeRateMissing
	case strings.Contains(k, "invoice"):
		return CodeInvoiceNotIssued
	case strings.Contains(k, "leon") || strings.Contains(k, "question"):
		return CodeLeonQuestionEscalated
	default:
		return CodeActionNeedsApproval
	}
}

// Exception is one unified operational item surfaced to the host, Havel, or MCP.
type Exception struct {
	ID            int64    `json:"id"`
	Source        string   `json:"source"` // "agent_exception" | "alert" | "guest_question" | "door_code"
	OwnerUserID   int64    `json:"owner_user_id"`
	ApartmentID   int64    `json:"apartment_id,omitempty"`
	PropertyName  string   `json:"property_name,omitempty"`
	ReservationID int64    `json:"reservation_id,omitempty"`
	Code          string   `json:"code"`
	Severity      string   `json:"severity"`
	Fixer         string   `json:"fixer"`
	State         string   `json:"state"`
	Title         string   `json:"title"`
	Detail        string   `json:"detail,omitempty"`
	OneTapActions []string `json:"one_tap_actions,omitempty"`
	URL           string   `json:"url,omitempty"`
	CreatedAt     string   `json:"created_at"`
	DeadlineAt    string   `json:"deadline_at,omitempty"`
}

// RaiseInput holds fields for creating or refreshing an agent_exception row.
type RaiseInput struct {
	OwnerUserID   int64
	ApartmentID   *int64
	ReservationID *int64
	Code          string
	Severity      string
	DedupeKey     string
	SummaryCS     string
	SummaryEN     string
	DeadlineAt    string
}

// ErrTableNotReady is returned when agent_exception does not exist yet (pre-00031).
var ErrTableNotReady = errors.New("exceptions: agent_exception table is not migrated yet")

func tableExists(ctx context.Context, pool *pgxpool.Pool, name string) (bool, error) {
	if pool == nil {
		return false, nil
	}
	var reg *string
	if err := pool.QueryRow(ctx, `SELECT to_regclass($1)::text`, "public."+name).Scan(&reg); err != nil {
		return false, err
	}
	return reg != nil && *reg != "", nil
}
