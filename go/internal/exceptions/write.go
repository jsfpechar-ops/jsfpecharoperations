package exceptions

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/telemetry"
)

// ErrNotFound is returned by Transition when no owned row matches the id.
var ErrNotFound = errors.New("exceptions: not found")

// ErrTransitionNotAllowed is returned by Transition for a state move the pinned machine forbids.
var ErrTransitionNotAllowed = errors.New("exceptions: transition not allowed")

// Raise inserts or refreshes an open agent_exception row (requires migration 00031).
func Raise(ctx context.Context, pool *pgxpool.Pool, in RaiseInput, now time.Time) (int64, error) {
	if in.OwnerUserID <= 0 {
		return 0, errors.New("exceptions: owner_user_id is required")
	}
	def, ok := LookupCode(in.Code)
	if !ok {
		return 0, fmt.Errorf("exceptions: unknown code %q", in.Code)
	}
	okTable, err := tableExists(ctx, pool, "agent_exception")
	if err != nil {
		return 0, err
	}
	if !okTable {
		return 0, ErrTableNotReady
	}
	sev := normalizeSeverity(in.Severity, def.DefaultSeverity)
	dedupe := strings.TrimSpace(in.DedupeKey)
	if dedupe == "" {
		var apt, res int64
		if in.ApartmentID != nil {
			apt = *in.ApartmentID
		}
		if in.ReservationID != nil {
			res = *in.ReservationID
		}
		dedupe = fmt.Sprintf("%s:%d:%d", in.Code, apt, res)
	}
	ts := now.UTC().Format("2006-01-02T15:04:05+00:00")
	sumCS := clipText(strings.TrimSpace(in.SummaryCS), 200)
	if sumCS == "" {
		sumCS = def.TitleCS
	}
	sumEN := clipText(strings.TrimSpace(in.SummaryEN), 200)
	if sumEN == "" {
		sumEN = def.TitleEN
	}
	var id int64
	err = pool.QueryRow(ctx, `
		INSERT INTO agent_exception (
			owner_user_id, apartment_id, reservation_id, code, dedupe_key,
			state, severity, summary_cs, summary_en, deadline_at, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, 'open', $6, $7, $8, NULLIF($9,''), $10, $10)
		ON CONFLICT (owner_user_id, dedupe_key) WHERE state IN ('open', 'snoozed')
		DO UPDATE SET severity = EXCLUDED.severity, summary_cs = EXCLUDED.summary_cs,
		              summary_en = EXCLUDED.summary_en,
		              deadline_at = COALESCE(EXCLUDED.deadline_at, agent_exception.deadline_at),
		              updated_at = EXCLUDED.updated_at
		RETURNING id`,
		in.OwnerUserID, in.ApartmentID, in.ReservationID, in.Code, dedupe,
		sev, sumCS, sumEN, strings.TrimSpace(in.DeadlineAt), ts,
	).Scan(&id)
	if err != nil {
		return id, err
	}
	_, _ = telemetry.RecordStayEvent(ctx, pool, telemetry.StayEvent{
		OwnerUserID:   in.OwnerUserID,
		ApartmentID:   in.ApartmentID,
		ReservationID: in.ReservationID,
		Stage:         telemetry.StageExceptionRaised,
		ActorType:     "system",
		Meta:          map[string]any{"code": in.Code, "severity": sev},
		OccurredAt:    now,
	})
	return id, nil
}

// Transition moves an owned agent_exception row through the pinned state machine.
func Transition(ctx context.Context, pool *pgxpool.Pool, ownerID, exceptionID int64, toState, actor, snoozedUntil string, now time.Time) error {
	if ownerID <= 0 || exceptionID <= 0 {
		return errors.New("exceptions: owner_id and exception_id are required")
	}
	okTable, err := tableExists(ctx, pool, "agent_exception")
	if err != nil {
		return err
	}
	if !okTable {
		return ErrTableNotReady
	}
	var cur string
	var aptID, resID *int64
	err = pool.QueryRow(ctx,
		`SELECT state, apartment_id, reservation_id FROM agent_exception WHERE id = $1 AND owner_user_id = $2`,
		exceptionID, ownerID,
	).Scan(&cur, &aptID, &resID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !CanTransition(cur, toState) {
		return fmt.Errorf("%w: %s -> %s", ErrTransitionNotAllowed, cur, toState)
	}
	ts := now.UTC().Format("2006-01-02T15:04:05+00:00")
	switch toState {
	case StateSnoozed:
		_, err = pool.Exec(ctx,
			`UPDATE agent_exception SET state = 'snoozed', snoozed_until = NULLIF($3,''), updated_at = $4
			 WHERE id = $1 AND owner_user_id = $2`,
			exceptionID, ownerID, strings.TrimSpace(snoozedUntil), ts)
	case StateResolved, StateExpired:
		_, err = pool.Exec(ctx,
			`UPDATE agent_exception SET state = $3, resolved_at = $4, resolved_by_actor = $5, updated_at = $4
			 WHERE id = $1 AND owner_user_id = $2`,
			exceptionID, ownerID, toState, ts, strings.TrimSpace(actor))
	default:
		_, err = pool.Exec(ctx,
			`UPDATE agent_exception SET state = $3, snoozed_until = NULL, updated_at = $4
			 WHERE id = $1 AND owner_user_id = $2`,
			exceptionID, ownerID, toState, ts)
	}
	if err != nil {
		return err
	}
	if toState == StateResolved {
		_, _ = telemetry.RecordStayEvent(ctx, pool, telemetry.StayEvent{
			OwnerUserID:   ownerID,
			ApartmentID:   aptID,
			ReservationID: resID,
			Stage:         telemetry.StageExceptionResolved,
			ActorType:     actor,
			Meta:          map[string]any{"exception_id": exceptionID},
			OccurredAt:    now,
		})
	}
	return nil
}
