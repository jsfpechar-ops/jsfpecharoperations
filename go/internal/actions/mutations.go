package actions

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/agentruntime"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/doorcodes"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/exceptions"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ical"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/team"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/telemetry"
)

// ValidateExtendedActor validates owner scoping and allows every actor type
// defined in the Agentic Spine (host, havel, leon, mcp, autopilot, guest,
// system, api_key, team_member).
func ValidateExtendedActor(actor Actor) error {
	if actor.OwnerUserID <= 0 {
		return &ActionError{
			Code:      ErrForbidden,
			MessageCS: "Chybí platný vlastník účtu.",
			MessageEN: "Missing valid account owner.",
			Field:     "owner_user_id",
		}
	}
	switch actor.Type {
	case ActorHost, ActorHavel, ActorLeon, ActorMCP, ActorAutopilot, ActorGuest, ActorSystem, ActorAPIKey, ActorTeamMember:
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

func actionAuditActor(actor Actor) string {
	switch actor.Type {
	case ActorHavel, ActorLeon, ActorMCP, ActorAutopilot, ActorSystem, ActorAPIKey, ActorTeamMember, ActorGuest:
		return actor.Type
	default:
		return ActorHost
	}
}

func actionAuditDetail(base string, actor Actor) string {
	parts := []string{base}
	if actor.Type != "" {
		parts = append(parts, "actor_type="+actor.Type)
	}
	if g := strings.TrimSpace(actor.GrantID); g != "" {
		parts = append(parts, "grant_id="+g)
	}
	return strings.Join(parts, " ")
}

func writeActionAudit(ctx context.Context, pool *pgxpool.Pool, actor Actor, actionName, detail string, now time.Time) {
	if pool == nil {
		return
	}
	var actorUserID any
	if id := actor.effectiveActorUserID(); id > 0 {
		actorUserID = id
	}
	_, _ = pool.Exec(ctx,
		`INSERT INTO audit (at, actor, action, detail, owner_user_id, actor_user_id) VALUES ($1, $2, $3, $4, $5, $6)`,
		utcStamp(now), actionAuditActor(actor), actionName, actionAuditDetail(detail, actor), actor.OwnerUserID, actorUserID,
	)
}

// NewSixDigitPIN generates a cryptographically random 6-digit guest PIN (000000..999999).
func NewSixDigitPIN() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// UpdateStayInput holds optional fields for UpdateStay.
type UpdateStayInput struct {
	ReservationID int64   `json:"reservation_id"`
	DateFrom      string  `json:"date_from,omitempty"`
	DateTo        string  `json:"date_to,omitempty"`
	GuestCount    *int    `json:"guest_count,omitempty"`
	GuestEmail    *string `json:"guest_email,omitempty"`
	Note          *string `json:"note,omitempty"`
}

// StayMutationData is returned by UpdateStay and CancelStay.
type StayMutationData struct {
	ReservationID int64  `json:"reservation_id"`
	ApartmentID   int64  `json:"apartment_id"`
	PropertyName  string `json:"property_name"`
	Status        string `json:"status"`
}

// UpdateStay updates an owned stay with dry-run support, audit, and outbox event.
func UpdateStay(ctx context.Context, pool *pgxpool.Pool, actor Actor, in UpdateStayInput, dryRun bool) (Result[StayMutationData], error) {
	if err := ValidateExtendedActor(actor); err != nil {
		return Result[StayMutationData]{}, err
	}
	if err := requireActionPerm(actor, team.PermStaysWrite); err != nil {
		return Result[StayMutationData]{}, err
	}
	if in.ReservationID <= 0 {
		return Result[StayMutationData]{}, &ActionError{Code: ErrInvalidInput, MessageCS: "Chybí ID pobytu.", MessageEN: "reservation_id is required.", Field: "reservation_id"}
	}
	if in.DateFrom != "" {
		if _, ok := parseISODate(in.DateFrom); !ok {
			return Result[StayMutationData]{}, &ActionError{Code: ErrInvalidInput, MessageCS: "Neplatné datum příjezdu.", MessageEN: "Invalid date_from (YYYY-MM-DD).", Field: "date_from"}
		}
	}
	if in.DateTo != "" {
		if _, ok := parseISODate(in.DateTo); !ok {
			return Result[StayMutationData]{}, &ActionError{Code: ErrInvalidInput, MessageCS: "Neplatné datum odjezdu.", MessageEN: "Invalid date_to (YYYY-MM-DD).", Field: "date_to"}
		}
	}
	if in.GuestCount != nil && (*in.GuestCount < 1 || *in.GuestCount > 60) {
		return Result[StayMutationData]{}, &ActionError{Code: ErrInvalidInput, MessageCS: "Počet hostů musí být 1 až 60.", MessageEN: "Guest count must be between 1 and 60.", Field: "guest_count"}
	}
	if pool == nil {
		return Result[StayMutationData]{}, &ActionError{Code: ErrInternal, MessageCS: "Databáze není dostupná.", MessageEN: "Database is not available."}
	}

	var aptID int64
	var aptName, status, oldFrom, oldTo string
	err := pool.QueryRow(ctx,
		`SELECT r.apartment_id, a.internal_name, r.status, r.date_from, r.date_to
		 FROM reservation r JOIN apartment a ON a.id = r.apartment_id
		 WHERE r.id = $1 AND a.owner_user_id = $2`,
		in.ReservationID, actor.OwnerUserID,
	).Scan(&aptID, &aptName, &status, &oldFrom, &oldTo)
	if errors.Is(err, pgx.ErrNoRows) {
		return Result[StayMutationData]{}, &ActionError{Code: ErrNotFound, MessageCS: "Pobyt nebyl nalezen.", MessageEN: "Stay not found."}
	}
	if err != nil {
		return Result[StayMutationData]{}, err
	}
	if err := requireActionApartmentScope(actor, aptID); err != nil {
		return Result[StayMutationData]{}, err
	}
	data := StayMutationData{ReservationID: in.ReservationID, ApartmentID: aptID, PropertyName: aptName, Status: status}
	if dryRun {
		return Result[StayMutationData]{DryRun: true, Summary: fmt.Sprintf("Dry run: update stay #%d (%s)", in.ReservationID, aptName), Data: data}, nil
	}

	now := time.Now().UTC()
	ts := utcStamp(now)
	sets := []string{"updated_at = $2"}
	args := []any{in.ReservationID, ts}
	addSet := func(col string, val any) {
		args = append(args, val)
		sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	if in.DateFrom != "" {
		addSet("date_from", in.DateFrom)
	}
	if in.DateTo != "" {
		addSet("date_to", in.DateTo)
	}
	if in.GuestCount != nil {
		addSet("expected_guests_override", *in.GuestCount)
	}
	if in.GuestEmail != nil && strings.TrimSpace(*in.GuestEmail) != "" {
		addSet("guest_email", strings.TrimSpace(*in.GuestEmail))
	}
	if in.Note != nil {
		addSet("host_note", strings.TrimSpace(*in.Note))
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Result[StayMutationData]{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if in.DateFrom != "" || in.DateTo != "" {
		if err := pms.LockApartmentInventoryTx(ctx, tx, aptID); err != nil {
			return Result[StayMutationData]{}, err
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE reservation SET "+strings.Join(sets, ", ")+" WHERE id = $1", args...); err != nil {
		return Result[StayMutationData]{}, err
	}
	if in.DateFrom != "" || in.DateTo != "" {
		newFrom, newTo := oldFrom, oldTo
		if in.DateFrom != "" {
			newFrom = in.DateFrom
		}
		if in.DateTo != "" {
			newTo = in.DateTo
		}
		daySet := map[string]struct{}{}
		today := now.UTC().Format(time.DateOnly)
		pms.CollectNightRange(daySet, oldFrom, oldTo, today)
		pms.CollectNightRange(daySet, newFrom, newTo, today)
		if err := pms.EnqueueEffectiveAvailabilityTx(ctx, tx, actor.OwnerUserID, aptID, "channex", daySet, now); err != nil {
			return Result[StayMutationData]{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Result[StayMutationData]{}, err
	}
	writeActionAudit(ctx, pool, actor, "action_update_stay", fmt.Sprintf("reservation=%d property=%d", in.ReservationID, aptID), now)
	_, _ = agentruntime.Publish(ctx, pool, agentruntime.Event{
		OwnerUserID: actor.OwnerUserID, EventType: agentruntime.EventStayUpdated,
		AggregateKind: "reservation", AggregateID: in.ReservationID,
		ActorType: actor.Type, GrantID: actor.GrantID,
		Payload: map[string]any{"apartment_id": aptID, "reservation_id": in.ReservationID},
	}, now)
	return Result[StayMutationData]{Summary: fmt.Sprintf("Stay #%d updated", in.ReservationID), Data: data, AuditWritten: true}, nil
}

// CancelStay cancels an owned stay, writing audit + domain_outbox event.
func CancelStay(ctx context.Context, pool *pgxpool.Pool, actor Actor, reservationID int64, dryRun bool) (Result[StayMutationData], error) {
	if err := ValidateExtendedActor(actor); err != nil {
		return Result[StayMutationData]{}, err
	}
	if err := requireActionPerm(actor, team.PermStaysWrite); err != nil {
		return Result[StayMutationData]{}, err
	}
	if reservationID <= 0 {
		return Result[StayMutationData]{}, &ActionError{Code: ErrInvalidInput, MessageCS: "Chybí ID pobytu.", MessageEN: "reservation_id is required.", Field: "reservation_id"}
	}
	if pool == nil {
		return Result[StayMutationData]{}, &ActionError{Code: ErrInternal, MessageCS: "Databáze není dostupná.", MessageEN: "Database is not available."}
	}
	var aptID int64
	var aptName, oldFrom, oldTo string
	err := pool.QueryRow(ctx,
		`SELECT r.apartment_id, a.internal_name, r.date_from, r.date_to
		 FROM reservation r JOIN apartment a ON a.id = r.apartment_id
		 WHERE r.id = $1 AND a.owner_user_id = $2`,
		reservationID, actor.OwnerUserID,
	).Scan(&aptID, &aptName, &oldFrom, &oldTo)
	if errors.Is(err, pgx.ErrNoRows) {
		return Result[StayMutationData]{}, &ActionError{Code: ErrNotFound, MessageCS: "Pobyt nebyl nalezen.", MessageEN: "Stay not found."}
	}
	if err != nil {
		return Result[StayMutationData]{}, err
	}
	if err := requireActionApartmentScope(actor, aptID); err != nil {
		return Result[StayMutationData]{}, err
	}
	data := StayMutationData{ReservationID: reservationID, ApartmentID: aptID, PropertyName: aptName, Status: "cancelled"}
	if dryRun {
		return Result[StayMutationData]{DryRun: true, Summary: fmt.Sprintf("Dry run: cancel stay #%d (%s)", reservationID, aptName), Data: data}, nil
	}
	now := time.Now().UTC()
	if err := ical.ExpireOnCancel(ctx, pool, reservationID); err != nil {
		return Result[StayMutationData]{}, err
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Result[StayMutationData]{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := pms.LockApartmentInventoryTx(ctx, tx, aptID); err != nil {
		return Result[StayMutationData]{}, err
	}
	if _, err := tx.Exec(ctx,
		`UPDATE reservation SET status = 'cancelled', updated_at = $3
		 WHERE id = $1 AND apartment_id IN (SELECT id FROM apartment WHERE owner_user_id = $2)`,
		reservationID, actor.OwnerUserID, utcStamp(now),
	); err != nil {
		return Result[StayMutationData]{}, err
	}
	daySet := map[string]struct{}{}
	pms.CollectNightRange(daySet, oldFrom, oldTo, now.UTC().Format(time.DateOnly))
	if err := pms.EnqueueEffectiveAvailabilityTx(ctx, tx, actor.OwnerUserID, aptID, "channex", daySet, now); err != nil {
		return Result[StayMutationData]{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Result[StayMutationData]{}, err
	}
	writeActionAudit(ctx, pool, actor, "action_cancel_stay", fmt.Sprintf("reservation=%d property=%d", reservationID, aptID), now)
	_, _ = agentruntime.Publish(ctx, pool, agentruntime.Event{
		OwnerUserID: actor.OwnerUserID, EventType: agentruntime.EventStayCancelled,
		AggregateKind: "reservation", AggregateID: reservationID,
		ActorType: actor.Type, GrantID: actor.GrantID,
		Payload: map[string]any{"apartment_id": aptID, "reservation_id": reservationID},
	}, now)
	return Result[StayMutationData]{Summary: fmt.Sprintf("Stay #%d cancelled", reservationID), Data: data, AuditWritten: true}, nil
}

// CreateCleaningInput holds inputs for CreateCleaning.
type CreateCleaningInput struct {
	ApartmentID int64  `json:"apartment_id"`
	Date        string `json:"date"`
	StartTime   string `json:"start_time,omitempty"`
	EndTime     string `json:"end_time,omitempty"`
}

// CleaningData is returned by CreateCleaning and DismissCleaning.
type CleaningData struct {
	CleaningID   int64  `json:"cleaning_id"`
	ApartmentID  int64  `json:"apartment_id"`
	PropertyName string `json:"property_name"`
	Date         string `json:"date"`
	State        string `json:"state"`
}

// CreateCleaning schedules a cleaning event on an owned property.
func CreateCleaning(ctx context.Context, pool *pgxpool.Pool, actor Actor, in CreateCleaningInput, dryRun bool) (Result[CleaningData], error) {
	if err := ValidateExtendedActor(actor); err != nil {
		return Result[CleaningData]{}, err
	}
	if in.ApartmentID <= 0 {
		return Result[CleaningData]{}, &ActionError{Code: ErrInvalidInput, MessageCS: "Chybí ubytování.", MessageEN: "apartment_id is required.", Field: "apartment_id"}
	}
	if _, ok := parseISODate(in.Date); !ok {
		return Result[CleaningData]{}, &ActionError{Code: ErrInvalidInput, MessageCS: "Neplatné datum úklidu (RRRR-MM-DD).", MessageEN: "Invalid cleaning date (YYYY-MM-DD).", Field: "date"}
	}
	if pool == nil {
		return Result[CleaningData]{}, &ActionError{Code: ErrInternal, MessageCS: "Databáze není dostupná.", MessageEN: "Database is not available."}
	}
	var aptName string
	err := pool.QueryRow(ctx,
		`SELECT internal_name FROM apartment WHERE id = $1 AND owner_user_id = $2 AND archived_at IS NULL`,
		in.ApartmentID, actor.OwnerUserID,
	).Scan(&aptName)
	if errors.Is(err, pgx.ErrNoRows) {
		return Result[CleaningData]{}, &ActionError{Code: ErrNotFound, MessageCS: "Ubytování nebylo nalezeno.", MessageEN: "Property not found."}
	}
	if err != nil {
		return Result[CleaningData]{}, err
	}
	data := CleaningData{ApartmentID: in.ApartmentID, PropertyName: aptName, Date: in.Date, State: "scheduled"}
	if dryRun {
		return Result[CleaningData]{DryRun: true, Summary: fmt.Sprintf("Dry run: schedule cleaning at %s on %s", aptName, in.Date), Data: data}, nil
	}
	now := time.Now().UTC()
	ts := utcStamp(now)
	var cid int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO cleaning_event (apartment_id, scheduled_date, start_time, end_time, state, created_at, updated_at)
		 VALUES ($1, $2, NULLIF($3,''), NULLIF($4,''), 'scheduled', $5, $5) RETURNING id`,
		in.ApartmentID, in.Date, strings.TrimSpace(in.StartTime), strings.TrimSpace(in.EndTime), ts,
	).Scan(&cid); err != nil {
		return Result[CleaningData]{}, err
	}
	data.CleaningID = cid
	writeActionAudit(ctx, pool, actor, "action_create_cleaning", fmt.Sprintf("cleaning=%d property=%d", cid, in.ApartmentID), now)
	_, _ = agentruntime.Publish(ctx, pool, agentruntime.Event{
		OwnerUserID: actor.OwnerUserID, EventType: agentruntime.EventCleaningCreated,
		AggregateKind: "cleaning_event", AggregateID: cid,
		ActorType: actor.Type, GrantID: actor.GrantID,
		Payload: map[string]any{"apartment_id": in.ApartmentID, "cleaning_id": cid},
	}, now)
	return Result[CleaningData]{Summary: fmt.Sprintf("Cleaning #%d scheduled at %s", cid, aptName), Data: data, AuditWritten: true}, nil
}

// DismissCleaning marks an owned cleaning event as dismissed.
func DismissCleaning(ctx context.Context, pool *pgxpool.Pool, actor Actor, cleaningID int64, dryRun bool) (Result[CleaningData], error) {
	if err := ValidateExtendedActor(actor); err != nil {
		return Result[CleaningData]{}, err
	}
	if cleaningID <= 0 {
		return Result[CleaningData]{}, &ActionError{Code: ErrInvalidInput, MessageCS: "Chybí ID úklidu.", MessageEN: "cleaning_id is required.", Field: "cleaning_id"}
	}
	if pool == nil {
		return Result[CleaningData]{}, &ActionError{Code: ErrInternal, MessageCS: "Databáze není dostupná.", MessageEN: "Database is not available."}
	}
	var aptID int64
	var aptName, dt string
	err := pool.QueryRow(ctx,
		`SELECT c.apartment_id, a.internal_name, c.scheduled_date
		 FROM cleaning_event c JOIN apartment a ON a.id = c.apartment_id
		 WHERE c.id = $1 AND a.owner_user_id = $2`,
		cleaningID, actor.OwnerUserID,
	).Scan(&aptID, &aptName, &dt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Result[CleaningData]{}, &ActionError{Code: ErrNotFound, MessageCS: "Úklid nebyl nalezen.", MessageEN: "Cleaning event not found."}
	}
	if err != nil {
		return Result[CleaningData]{}, err
	}
	data := CleaningData{CleaningID: cleaningID, ApartmentID: aptID, PropertyName: aptName, Date: dt, State: "dismissed"}
	if dryRun {
		return Result[CleaningData]{DryRun: true, Summary: fmt.Sprintf("Dry run: dismiss cleaning #%d", cleaningID), Data: data}, nil
	}
	now := time.Now().UTC()
	if _, err := pool.Exec(ctx,
		`UPDATE cleaning_event SET state = 'dismissed', updated_at = $3
		 WHERE id = $1 AND apartment_id IN (SELECT id FROM apartment WHERE owner_user_id = $2)`,
		cleaningID, actor.OwnerUserID, utcStamp(now),
	); err != nil {
		return Result[CleaningData]{}, err
	}
	writeActionAudit(ctx, pool, actor, "action_dismiss_cleaning", fmt.Sprintf("cleaning=%d", cleaningID), now)
	_, _ = agentruntime.Publish(ctx, pool, agentruntime.Event{
		OwnerUserID: actor.OwnerUserID, EventType: agentruntime.EventCleaningDismissed,
		AggregateKind: "cleaning_event", AggregateID: cleaningID,
		ActorType: actor.Type, GrantID: actor.GrantID,
		Payload: map[string]any{"apartment_id": aptID, "cleaning_id": cleaningID},
	}, now)
	return Result[CleaningData]{Summary: fmt.Sprintf("Cleaning #%d dismissed", cleaningID), Data: data, AuditWritten: true}, nil
}

// RegeneratePINData is returned by RegenerateGuestPIN.
type RegeneratePINData struct {
	ApartmentID  int64  `json:"apartment_id"`
	PropertyName string `json:"property_name"`
	PIN          string `json:"pin,omitempty"`
}

// RegenerateGuestPIN replaces an owned property's guest permalink PIN with a fresh 6-digit PIN.
func RegenerateGuestPIN(ctx context.Context, pool *pgxpool.Pool, actor Actor, apartmentID int64, dryRun bool) (Result[RegeneratePINData], error) {
	if err := ValidateExtendedActor(actor); err != nil {
		return Result[RegeneratePINData]{}, err
	}
	if apartmentID <= 0 {
		return Result[RegeneratePINData]{}, &ActionError{Code: ErrInvalidInput, MessageCS: "Chybí ubytování.", MessageEN: "apartment_id is required.", Field: "apartment_id"}
	}
	if pool == nil {
		return Result[RegeneratePINData]{}, &ActionError{Code: ErrInternal, MessageCS: "Databáze není dostupná.", MessageEN: "Database is not available."}
	}
	var aptName string
	err := pool.QueryRow(ctx,
		`SELECT internal_name FROM apartment WHERE id = $1 AND owner_user_id = $2 AND archived_at IS NULL`,
		apartmentID, actor.OwnerUserID,
	).Scan(&aptName)
	if errors.Is(err, pgx.ErrNoRows) {
		return Result[RegeneratePINData]{}, &ActionError{Code: ErrNotFound, MessageCS: "Ubytování nebylo nalezeno.", MessageEN: "Property not found."}
	}
	if err != nil {
		return Result[RegeneratePINData]{}, err
	}
	if dryRun {
		return Result[RegeneratePINData]{
			DryRun:  true,
			Summary: fmt.Sprintf("Dry run: regenerate 6-digit PIN for %s", aptName),
			Data:    RegeneratePINData{ApartmentID: apartmentID, PropertyName: aptName},
		}, nil
	}
	newPIN, err := NewSixDigitPIN()
	if err != nil {
		return Result[RegeneratePINData]{}, err
	}
	now := time.Now().UTC()
	if _, err := pool.Exec(ctx,
		`UPDATE apartment SET permalink_pin = $3 WHERE id = $1 AND owner_user_id = $2 AND archived_at IS NULL`,
		apartmentID, actor.OwnerUserID, newPIN,
	); err != nil {
		return Result[RegeneratePINData]{}, err
	}
	writeActionAudit(ctx, pool, actor, "action_regenerate_pin", fmt.Sprintf("property=%d", apartmentID), now)
	_, _ = agentruntime.Publish(ctx, pool, agentruntime.Event{
		OwnerUserID: actor.OwnerUserID, EventType: agentruntime.EventPINRegenerated,
		AggregateKind: "apartment", AggregateID: apartmentID,
		ActorType: actor.Type, GrantID: actor.GrantID,
		Payload: map[string]any{"apartment_id": apartmentID},
	}, now)
	return Result[RegeneratePINData]{
		Summary:      fmt.Sprintf("New 6-digit guest PIN created for %s", aptName),
		Data:         RegeneratePINData{ApartmentID: apartmentID, PropertyName: aptName, PIN: newPIN},
		AuditWritten: true,
	}, nil
}

// DoorCodeActionData is returned by QueueDoorCode and RevokeDoorCode.
type DoorCodeActionData struct {
	ReservationID int64  `json:"reservation_id"`
	Action        string `json:"action"`
}

// QueueDoorCode queues a pending smart-lock code through package doorcodes.
func QueueDoorCode(ctx context.Context, pool *pgxpool.Pool, actor Actor, reservationID int64, dryRun bool) (Result[DoorCodeActionData], error) {
	if err := ValidateExtendedActor(actor); err != nil {
		return Result[DoorCodeActionData]{}, err
	}
	if reservationID <= 0 {
		return Result[DoorCodeActionData]{}, &ActionError{Code: ErrInvalidInput, MessageCS: "Chybí ID pobytu.", MessageEN: "reservation_id is required.", Field: "reservation_id"}
	}
	data := DoorCodeActionData{ReservationID: reservationID, Action: "queue"}
	if dryRun {
		return Result[DoorCodeActionData]{DryRun: true, Summary: fmt.Sprintf("Dry run: queue door code for stay #%d", reservationID), Data: data}, nil
	}
	now := time.Now().UTC()
	if err := doorcodes.QueuePending(ctx, pool, actor.OwnerUserID, reservationID, utcStamp(now)); err != nil {
		return Result[DoorCodeActionData]{}, &ActionError{Code: ErrConflict, MessageCS: err.Error(), MessageEN: err.Error()}
	}
	writeActionAudit(ctx, pool, actor, "action_queue_door_code", fmt.Sprintf("reservation=%d", reservationID), now)
	_, _ = agentruntime.Publish(ctx, pool, agentruntime.Event{
		OwnerUserID: actor.OwnerUserID, EventType: agentruntime.EventDoorCodeQueued,
		AggregateKind: "reservation", AggregateID: reservationID,
		ActorType: actor.Type, GrantID: actor.GrantID,
		Payload: map[string]any{"reservation_id": reservationID},
	}, now)
	return Result[DoorCodeActionData]{Summary: fmt.Sprintf("Door code queued for stay #%d", reservationID), Data: data, AuditWritten: true}, nil
}

// RevokeDoorCode revokes an active smart-lock code via the valid door_code.state machine.
func RevokeDoorCode(ctx context.Context, pool *pgxpool.Pool, actor Actor, reservationID int64, dryRun bool) (Result[DoorCodeActionData], error) {
	if err := ValidateExtendedActor(actor); err != nil {
		return Result[DoorCodeActionData]{}, err
	}
	if reservationID <= 0 {
		return Result[DoorCodeActionData]{}, &ActionError{Code: ErrInvalidInput, MessageCS: "Chybí ID pobytu.", MessageEN: "reservation_id is required.", Field: "reservation_id"}
	}
	data := DoorCodeActionData{ReservationID: reservationID, Action: "revoke"}
	if dryRun {
		return Result[DoorCodeActionData]{DryRun: true, Summary: fmt.Sprintf("Dry run: revoke door code for stay #%d", reservationID), Data: data}, nil
	}
	now := time.Now().UTC()
	if err := doorcodes.MarkRevoking(ctx, pool, actor.OwnerUserID, reservationID, utcStamp(now)); err != nil {
		return Result[DoorCodeActionData]{}, &ActionError{Code: ErrNotFound, MessageCS: err.Error(), MessageEN: err.Error()}
	}
	writeActionAudit(ctx, pool, actor, "action_revoke_door_code", fmt.Sprintf("reservation=%d", reservationID), now)
	_, _ = agentruntime.Publish(ctx, pool, agentruntime.Event{
		OwnerUserID: actor.OwnerUserID, EventType: agentruntime.EventDoorCodeRevoked,
		AggregateKind: "reservation", AggregateID: reservationID,
		ActorType: actor.Type, GrantID: actor.GrantID,
		Payload: map[string]any{"reservation_id": reservationID},
	}, now)
	return Result[DoorCodeActionData]{Summary: fmt.Sprintf("Door code revocation queued for stay #%d", reservationID), Data: data, AuditWritten: true}, nil
}

// ResolveAlert dismisses an owner-scoped operational alert.
func ResolveAlert(ctx context.Context, pool *pgxpool.Pool, actor Actor, alertID int64, dryRun bool) (Result[map[string]any], error) {
	if err := ValidateExtendedActor(actor); err != nil {
		return Result[map[string]any]{}, err
	}
	if alertID <= 0 {
		return Result[map[string]any]{}, &ActionError{Code: ErrInvalidInput, MessageCS: "Chybí ID upozornění.", MessageEN: "alert_id is required.", Field: "alert_id"}
	}
	if pool == nil {
		return Result[map[string]any]{}, &ActionError{Code: ErrInternal, MessageCS: "Databáze není dostupná.", MessageEN: "Database is not available."}
	}
	if dryRun {
		return Result[map[string]any]{DryRun: true, Summary: fmt.Sprintf("Dry run: dismiss alert #%d", alertID), Data: map[string]any{"alert_id": alertID}}, nil
	}
	tag, err := pool.Exec(ctx, `UPDATE alert SET user_dismissed = 1 WHERE id = $1 AND owner_user_id = $2`, alertID, actor.OwnerUserID)
	if err != nil {
		return Result[map[string]any]{}, err
	}
	if tag.RowsAffected() == 0 {
		return Result[map[string]any]{}, &ActionError{Code: ErrNotFound, MessageCS: "Upozornění nebylo nalezeno.", MessageEN: "Alert not found."}
	}
	now := time.Now().UTC()
	writeActionAudit(ctx, pool, actor, "action_resolve_alert", fmt.Sprintf("alert=%d", alertID), now)
	_, _ = agentruntime.Publish(ctx, pool, agentruntime.Event{
		OwnerUserID: actor.OwnerUserID, EventType: agentruntime.EventAlertResolved,
		AggregateKind: "alert", AggregateID: alertID,
		ActorType: actor.Type, GrantID: actor.GrantID,
		Payload: map[string]any{"alert_id": alertID},
	}, now)
	return Result[map[string]any]{Summary: fmt.Sprintf("Alert #%d dismissed", alertID), Data: map[string]any{"alert_id": alertID}, AuditWritten: true}, nil
}

// ExceptionsData is returned by ListExceptions.
type ExceptionsData struct {
	Count      int                    `json:"count"`
	Exceptions []exceptions.Exception `json:"exceptions"`
}

// ListExceptions returns the owner's unified canonical exception stream.
func ListExceptions(ctx context.Context, pool *pgxpool.Pool, actor Actor, limit int) (Result[ExceptionsData], error) {
	if err := ValidateExtendedActor(actor); err != nil {
		return Result[ExceptionsData]{}, err
	}
	items, err := exceptions.ListUnified(ctx, pool, actor.OwnerUserID, limit)
	if err != nil {
		return Result[ExceptionsData]{}, err
	}
	if items == nil {
		items = []exceptions.Exception{}
	}
	return Result[ExceptionsData]{
		DryRun:  true,
		Summary: fmt.Sprintf("%d open operational exception(s)", len(items)),
		Data:    ExceptionsData{Count: len(items), Exceptions: items},
	}, nil
}

// GetZeroTouchSummary returns the owner's live Zero-Touch Rate and stay funnel telemetry.
func GetZeroTouchSummary(ctx context.Context, pool *pgxpool.Pool, actor Actor, windowDays int, now time.Time) (Result[telemetry.ZeroTouchSummary], error) {
	if err := ValidateExtendedActor(actor); err != nil {
		return Result[telemetry.ZeroTouchSummary]{}, err
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	sum, err := telemetry.LiveZeroTouchSummary(ctx, pool, actor.OwnerUserID, windowDays, now)
	if err != nil {
		return Result[telemetry.ZeroTouchSummary]{}, err
	}
	return Result[telemetry.ZeroTouchSummary]{
		DryRun:  true,
		Summary: fmt.Sprintf("Zero-touch rate over last %d days: %.1f%% (%d/%d stays)", sum.WindowDays, sum.ZeroTouchRatePct, sum.ZeroTouchStays, sum.TotalStays),
		Data:    sum,
	}, nil
}
