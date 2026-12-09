package actions

import (
	"errors"
	"fmt"
	"strings"
)

// ActorType values identify who initiated an action.
const (
	ActorHost       = "host"
	ActorHavel      = "havel"
	ActorLeon       = "leon"
	ActorMCP        = "mcp"
	ActorAutopilot  = "autopilot"
	ActorGuest      = "guest"
	ActorSystem     = "system"
	ActorAPIKey     = "api_key"
	ActorTeamMember = "team_member"
)

// Fixed ActionError codes shared across Havel, MCP, API, and host actions.
const (
	ErrNotFound         = "not_found"
	ErrForbidden        = "forbidden"
	ErrInvalidInput     = "invalid_input"
	ErrPlanRequired     = "plan_required"
	ErrConflict         = "conflict"
	ErrInternal         = "internal"
	ErrUbyPortRejected  = "ubyport_rejected"
	ErrUbyPortDuplicate = "ubyport_duplicate"
	ErrUbyPortAuth      = "ubyport_auth"
	ErrUbyPortTransport = "ubyport_transport"
)

// Actor identifies the authenticated principal and channel invoking an action.
// Every action scopes all database reads and writes to OwnerUserID.
// For team members acting inside an owner's workspace, ActorUserID holds the
// real user ID, ActorRole holds the team RBAC role, and AllowedApartmentIDs
// restricts property access (empty/nil = all properties).
type Actor struct {
	Type                string  `json:"type"`
	OwnerUserID         int64   `json:"owner_user_id"`
	ActorUserID         int64   `json:"actor_user_id,omitempty"`
	ActorUsername       string  `json:"actor_username,omitempty"`
	ActorRole           string  `json:"actor_role,omitempty"`
	AllowedApartmentIDs []int64 `json:"allowed_apartment_ids,omitempty"`
	GrantID             string  `json:"grant_id,omitempty"`
}

func (a Actor) effectiveRole() string {
	if a.ActorRole == "" {
		return "owner"
	}
	return a.ActorRole
}

func (a Actor) effectiveActorUserID() int64 {
	if a.ActorUserID > 0 {
		return a.ActorUserID
	}
	return a.OwnerUserID
}

func (a Actor) canAccessApartment(aptID int64) bool {
	if len(a.AllowedApartmentIDs) == 0 {
		return true
	}
	for _, id := range a.AllowedApartmentIDs {
		if id == aptID {
			return true
		}
	}
	return false
}

// ActionError is a structured, localized error with a fixed machine-readable code.
type ActionError struct {
	Code      string `json:"code"`
	MessageCS string `json:"message_cs"`
	MessageEN string `json:"message_en"`
	Field     string `json:"field,omitempty"`
	Fixer     string `json:"fixer,omitempty"` // "host" | "guest" | "system"
}

func (e *ActionError) Error() string {
	if e == nil {
		return ""
	}
	msg := e.MessageEN
	if msg == "" {
		msg = e.MessageCS
	}
	if e.Field != "" {
		return fmt.Sprintf("%s (%s): %s", e.Code, e.Field, msg)
	}
	return fmt.Sprintf("%s: %s", e.Code, msg)
}

// Message returns the localized message for lang ("cs" or "en").
func (e *ActionError) Message(lang string) string {
	if e == nil {
		return ""
	}
	if strings.EqualFold(strings.TrimSpace(lang), "cs") && e.MessageCS != "" {
		return e.MessageCS
	}
	if e.MessageEN != "" {
		return e.MessageEN
	}
	return e.MessageCS
}

// AsActionError unwraps err into an *ActionError when possible.
func AsActionError(err error) (*ActionError, bool) {
	var ae *ActionError
	if errors.As(err, &ae) {
		return ae, true
	}
	return nil, false
}

// Result is the uniform envelope returned by every action in go/internal/actions.
type Result[T any] struct {
	DryRun       bool   `json:"dry_run"`
	Summary      string `json:"summary"`
	Data         T      `json:"data"`
	AuditWritten bool   `json:"audit_written"`
}

// ArrivalItem is one upcoming active non-demo stay returned by ListArrivals.
type ArrivalItem struct {
	ReservationID   int64  `json:"reservation_id"`
	ApartmentID     int64  `json:"apartment_id"`
	ApartmentName   string `json:"apartment_name"`
	DateFrom        string `json:"date_from"`
	DateTo          string `json:"date_to"`
	Nights          int    `json:"nights"`
	ExpectedGuests  int    `json:"expected_guests"`
	CompletedGuests int    `json:"completed_guests"`
	MissingGuests   int    `json:"missing_guests"`
	FilingState     string `json:"filing_state"`
}

// ListArrivalsData is the payload of ListArrivals.
type ListArrivalsData struct {
	DaysAhead int           `json:"days_ahead"`
	FromDate  string        `json:"from_date"`
	ToDate    string        `json:"to_date"`
	Arrivals  []ArrivalItem `json:"arrivals"`
}

// FilingStatusData summarizes UbyPort police filings across an owner's active properties.
// It never includes raw document numbers or guest PII.
type FilingStatusData struct {
	ActiveProperties int `json:"active_properties"`
	Pending          int `json:"pending"`
	Ready            int `json:"ready"`
	Accepted         int `json:"accepted"`
	Failed           int `json:"failed"`
	Overdue          int `json:"overdue"`
}

// StayFeeApartmentSummary is one apartment's monthly stay fee summary.
type StayFeeApartmentSummary struct {
	ApartmentID   int64  `json:"apartment_id"`
	ApartmentName string `json:"apartment_name"`
	RateCZK       int64  `json:"rate_czk"`
	Nights        int    `json:"nights"`
	Guests        int    `json:"guests"`
	FeeCZK        int64  `json:"fee_czk"`
}

// StayFeeSummaryData is the payload of GetStayFeeSummary.
type StayFeeSummaryData struct {
	Year        int                       `json:"year"`
	Month       int                       `json:"month"`
	PeriodKey   string                    `json:"period_key"`
	TotalNights int                       `json:"total_nights"`
	TotalGuests int                       `json:"total_guests"`
	TotalFeeCZK int64                     `json:"total_fee_czk"`
	Apartments  []StayFeeApartmentSummary `json:"apartments"`
}

// GuestLinkData is the payload of GetGuestLink.
type GuestLinkData struct {
	ApartmentID   int64  `json:"apartment_id"`
	ApartmentName string `json:"apartment_name"`
	GuestURL      string `json:"guest_url"`
	PIN           string `json:"pin"`
}

// DraftGuestMessageData is the payload of DraftGuestMessage.
type DraftGuestMessageData struct {
	ApartmentID   int64  `json:"apartment_id"`
	ApartmentName string `json:"apartment_name"`
	Lang          string `json:"lang"`
	GuestURL      string `json:"guest_url"`
	PIN           string `json:"pin"`
	Message       string `json:"message"`
}

// CreateStayInput holds the validated inputs for CreateStay.
type CreateStayInput struct {
	ApartmentID    int64  `json:"apartment_id"`
	DateFrom       string `json:"date_from"`
	DateTo         string `json:"date_to"`
	GuestEmail     string `json:"guest_email,omitempty"`
	GuestCount     int    `json:"guest_count,omitempty"`
	Note           string `json:"note,omitempty"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
	Summary        string `json:"summary,omitempty"`
	OverlapPolicy  string `json:"overlap_policy,omitempty"`
}

// Overlap policies for CreateStay. Empty means OverlapWarn.
const (
	OverlapWarn   = "warn"
	OverlapReject = "reject"
)

// Availability sync outcomes reported by CreateStay for the PMS outbox.
const (
	AvailabilitySyncEnqueued = "enqueued"
	AvailabilitySyncUnmapped = "unmapped"
	AvailabilitySyncFailed   = "failed"
)

// CreateStayData is the payload of CreateStay (both dry-run preview and committed stay).
type CreateStayData struct {
	ReservationID int64  `json:"reservation_id,omitempty"`
	ApartmentID   int64  `json:"apartment_id"`
	ApartmentName string `json:"apartment_name"`
	DateFrom      string `json:"date_from"`
	DateTo        string `json:"date_to"`
	Nights        int    `json:"nights"`
	GuestCount    int    `json:"guest_count"`
	GuestEmail    string `json:"guest_email,omitempty"`
	Note          string `json:"note,omitempty"`
	Overlap       bool   `json:"overlap"`
	IdempotentHit bool   `json:"idempotent_hit,omitempty"`

	AvailabilitySyncStatus string `json:"availability_sync_status,omitempty"`
	AvailabilitySyncError  string `json:"availability_sync_error,omitempty"`
}
