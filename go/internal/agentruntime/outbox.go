// Package agentruntime implements the transactional domain event outbox and
// deterministic event-driven triage worker (Phase 1 -> Phase 2 bridge).
//
// Inspired by Agentforce Guided Determinism: deterministic Go owns event
// delivery, retry backoff, state transitions, and exception creation; narrow
// LLM calls are invoked only via optional pluggable hooks when language
// synthesis or proposal drafting is needed.
package agentruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/exceptions"
)

// Domain outbox states (domain_outbox.state).
const (
	OutboxPending    = "pending"
	OutboxProcessing = "processing"
	OutboxDone       = "done"
	OutboxFailed     = "failed"
)

// OutboxTransitions pins every legal transition of domain_outbox.state.
var OutboxTransitions = map[string][]string{
	OutboxPending:    {OutboxProcessing},
	OutboxProcessing: {OutboxDone, OutboxFailed, OutboxPending},
	OutboxFailed:     {OutboxPending},
	OutboxDone:       {},
}

// CanTransitionOutbox reports whether from -> to is a legal outbox transition.
func CanTransitionOutbox(from, to string) bool {
	for _, next := range OutboxTransitions[from] {
		if next == to {
			return true
		}
	}
	return false
}

// Canonical domain event types emitted by go/internal/actions and workers.
const (
	EventStayCreated           = "stay.created"
	EventStayUpdated           = "stay.updated"
	EventStayCancelled         = "stay.cancelled"
	EventCleaningCreated       = "cleaning.created"
	EventCleaningDismissed     = "cleaning.dismissed"
	EventGuestFormComplete     = "guest.form_complete"
	EventFilingAccepted        = "filing.accepted"
	EventFilingRejected        = "filing.rejected"
	EventDoorCodeQueued        = "door_code.queued"
	EventDoorCodeRevoked       = "door_code.revoked"
	EventDoorCodeFailed        = "door_code.failed"
	EventPINRegenerated        = "pin.regenerated"
	EventAlertResolved         = "alert.resolved"
	EventLeonQuestionEscalated = "leon.question_escalated"
	EventExceptionRaised       = "exception.raised"
	EventExceptionResolved     = "exception.resolved"
)

const MaxOutboxAttempts = 5

var outboxBackoffMinutes = []int{1, 5, 15, 60}

// BackoffDelay returns the retry backoff for the given 1-based attempt number.
func BackoffDelay(attempt int) time.Duration {
	if attempt <= 1 {
		return time.Duration(outboxBackoffMinutes[0]) * time.Minute
	}
	idx := attempt - 1
	if idx >= len(outboxBackoffMinutes) {
		idx = len(outboxBackoffMinutes) - 1
	}
	return time.Duration(outboxBackoffMinutes[idx]) * time.Minute
}

// Event is one typed, zero-PII record stored in domain_outbox.
type Event struct {
	ID            int64
	OwnerUserID   int64
	EventType     string
	AggregateKind string
	AggregateID   int64
	ActorType     string
	GrantID       string
	Payload       map[string]any
	Attempts      int
	CreatedAt     string
}

var forbiddenPayloadKeys = []string{
	"passport", "doc_number", "visa_number", "birth_date", "rodne_cislo",
	"password", "secret", "api_key", "iban",
}

// ValidatePayload blocks sensitive PII/secrets from ever entering domain_outbox.
func ValidatePayload(payload map[string]any) (string, error) {
	if len(payload) == 0 {
		return "{}", nil
	}
	for k := range payload {
		low := strings.ToLower(strings.TrimSpace(k))
		for _, bad := range forbiddenPayloadKeys {
			if strings.Contains(low, bad) {
				return "", fmt.Errorf("agentruntime: forbidden sensitive key %q in event payload", k)
			}
		}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// Publish enqueues a typed domain event into domain_outbox when migrated.
// Returns (false, nil) gracefully before migration 00031.
func Publish(ctx context.Context, pool *pgxpool.Pool, ev Event, now time.Time) (bool, error) {
	if pool == nil || ev.OwnerUserID <= 0 || strings.TrimSpace(ev.EventType) == "" {
		return false, nil
	}
	payloadJSON, err := ValidatePayload(ev.Payload)
	if err != nil {
		return false, err
	}
	var reg *string
	if err := pool.QueryRow(ctx, `SELECT to_regclass('public.domain_outbox')::text`).Scan(&reg); err != nil {
		return false, err
	}
	if reg == nil || *reg == "" {
		return false, nil
	}
	actor := strings.TrimSpace(ev.ActorType)
	if actor == "" {
		actor = "system"
	}
	ts := now.UTC().Format("2006-01-02T15:04:05+00:00")
	_, err = pool.Exec(ctx, `
		INSERT INTO domain_outbox (
			owner_user_id, event_type, aggregate_kind, aggregate_id,
			actor_type, grant_id, payload_json, state, attempts, available_at, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, 'pending', 0, $8, $8)`,
		ev.OwnerUserID, strings.TrimSpace(ev.EventType), strings.TrimSpace(ev.AggregateKind),
		ev.AggregateID, actor, strings.TrimSpace(ev.GrantID), payloadJSON, ts,
	)
	if err != nil {
		return false, err
	}
	return true, nil
}

// ClaimNext leases one due pending outbox event using FOR UPDATE SKIP LOCKED.
func ClaimNext(ctx context.Context, pool *pgxpool.Pool, now time.Time) (*Event, error) {
	if pool == nil {
		return nil, errors.New("agentruntime: pool is nil")
	}
	ts := now.UTC().Format("2006-01-02T15:04:05+00:00")
	var ev Event
	var rawPayload string
	err := pool.QueryRow(ctx, `
		UPDATE domain_outbox
		SET state = 'processing', attempts = attempts + 1
		WHERE id = (
			SELECT id FROM domain_outbox
			WHERE state = 'pending' AND available_at <= $1
			ORDER BY available_at ASC, id ASC
			FOR UPDATE SKIP LOCKED
			LIMIT 1
		)
		RETURNING id, owner_user_id, event_type, aggregate_kind, aggregate_id,
		          actor_type, grant_id, payload_json, attempts, created_at`,
		ts,
	).Scan(
		&ev.ID, &ev.OwnerUserID, &ev.EventType, &ev.AggregateKind, &ev.AggregateID,
		&ev.ActorType, &ev.GrantID, &rawPayload, &ev.Attempts, &ev.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ev.Payload = map[string]any{}
	if rawPayload != "" {
		_ = json.Unmarshal([]byte(rawPayload), &ev.Payload)
	}
	return &ev, nil
}

// MarkDone completes a leased outbox event.
func MarkDone(ctx context.Context, pool *pgxpool.Pool, id int64, now time.Time) error {
	ts := now.UTC().Format("2006-01-02T15:04:05+00:00")
	_, err := pool.Exec(ctx,
		`UPDATE domain_outbox SET state = 'done', processed_at = $2, last_error = '' WHERE id = $1 AND state = 'processing'`,
		id, ts)
	return err
}

// MarkFailed retries a leased event with backoff or marks it permanently failed.
func MarkFailed(ctx context.Context, pool *pgxpool.Pool, id int64, attempts int, cause error, now time.Time) error {
	msg := ""
	if cause != nil {
		r := []rune(cause.Error())
		if len(r) > 300 {
			r = r[:300]
		}
		msg = string(r)
	}
	if attempts >= MaxOutboxAttempts {
		_, err := pool.Exec(ctx,
			`UPDATE domain_outbox SET state = 'failed', last_error = $2 WHERE id = $1 AND state = 'processing'`,
			id, msg)
		return err
	}
	nextAt := now.UTC().Add(BackoffDelay(attempts)).Format("2006-01-02T15:04:05+00:00")
	_, err := pool.Exec(ctx,
		`UPDATE domain_outbox SET state = 'pending', available_at = $2, last_error = $3 WHERE id = $1 AND state = 'processing'`,
		id, nextAt, msg)
	return err
}

// ExceptionRaiser abstracts exceptions.Raise for deterministic routing & unit tests.
type ExceptionRaiser func(ctx context.Context, in exceptions.RaiseInput, now time.Time) (int64, error)

// Router routes deterministic domain events into canonical operational exceptions
// and optional proactive agent hooks.
type Router struct {
	RaiseException ExceptionRaiser
	OnEscalated    func(ctx context.Context, ev Event, exceptionID int64) error
	DeliverWebhook func(ctx context.Context, ev Event, now time.Time) error
}

// Route processes one domain event deterministically.
func (r Router) Route(ctx context.Context, ev Event, now time.Time) error {
	var in *exceptions.RaiseInput
	switch ev.EventType {
	case EventLeonQuestionEscalated:
		aptID := int64PtrFromPayload(ev.Payload, "apartment_id")
		resID := int64PtrFromPayload(ev.Payload, "reservation_id")
		summary := strFromPayload(ev.Payload, "summary")
		in = &exceptions.RaiseInput{
			OwnerUserID:   ev.OwnerUserID,
			ApartmentID:   aptID,
			ReservationID: resID,
			Code:          exceptions.CodeLeonQuestionEscalated,
			DedupeKey:     fmt.Sprintf("leon_question:%d", ev.AggregateID),
			SummaryCS:     summary,
			SummaryEN:     summary,
		}
	case EventFilingRejected:
		aptID := int64PtrFromPayload(ev.Payload, "apartment_id")
		resID := int64PtrFromPayload(ev.Payload, "reservation_id")
		in = &exceptions.RaiseInput{
			OwnerUserID:   ev.OwnerUserID,
			ApartmentID:   aptID,
			ReservationID: resID,
			Code:          exceptions.CodeFilingRejected,
			DedupeKey:     fmt.Sprintf("filing_rejected:%d", ev.AggregateID),
			SummaryCS:     strFromPayload(ev.Payload, "summary_cs"),
			SummaryEN:     strFromPayload(ev.Payload, "summary_en"),
			DeadlineAt:    strFromPayload(ev.Payload, "deadline_at"),
		}
	case EventDoorCodeFailed:
		aptID := int64PtrFromPayload(ev.Payload, "apartment_id")
		resID := int64PtrFromPayload(ev.Payload, "reservation_id")
		in = &exceptions.RaiseInput{
			OwnerUserID:   ev.OwnerUserID,
			ApartmentID:   aptID,
			ReservationID: resID,
			Code:          exceptions.CodeLockCodeFailed,
			DedupeKey:     fmt.Sprintf("lock_code_failed:%d", ev.AggregateID),
			SummaryCS:     strFromPayload(ev.Payload, "summary_cs"),
			SummaryEN:     strFromPayload(ev.Payload, "summary_en"),
		}
	}
	if in != nil && r.RaiseException != nil {
		exID, err := r.RaiseException(ctx, *in, now)
		if err != nil {
			if !errors.Is(err, exceptions.ErrTableNotReady) {
				return err
			}
		} else if r.OnEscalated != nil {
			if err := r.OnEscalated(ctx, ev, exID); err != nil {
				return err
			}
		}
	}
	if r.DeliverWebhook != nil {
		return r.DeliverWebhook(ctx, ev, now)
	}
	return nil
}

// Worker drains domain_outbox on a short poll interval when enabled.
type Worker struct {
	Pool         *pgxpool.Pool
	PollInterval time.Duration
	Router       Router
	Now          func() time.Time
}

// Run polls domain_outbox until ctx is cancelled. Safely idles if migration
// 00031 has not been applied yet.
func (w *Worker) Run(ctx context.Context) {
	interval := w.PollInterval
	if interval <= 0 {
		interval = 10 * time.Second
	}
	nowFn := w.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	if w.Router.RaiseException == nil {
		w.Router.RaiseException = func(ctx context.Context, in exceptions.RaiseInput, now time.Time) (int64, error) {
			return exceptions.Raise(ctx, w.Pool, in, now)
		}
	}

	tk := time.NewTicker(interval)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			w.drainOnce(ctx, nowFn())
		}
	}
}

func (w *Worker) drainOnce(ctx context.Context, now time.Time) {
	if w.Pool == nil {
		return
	}
	var reg *string
	if err := w.Pool.QueryRow(ctx, `SELECT to_regclass('public.domain_outbox')::text`).Scan(&reg); err != nil || reg == nil || *reg == "" {
		return
	}
	for i := 0; i < 20; i++ {
		ev, err := ClaimNext(ctx, w.Pool, now)
		if err != nil {
			slog.Error("agent runtime claim failed", "err", err)
			return
		}
		if ev == nil {
			return
		}
		if err := w.Router.Route(ctx, *ev, now); err != nil {
			slog.Warn("agent runtime event routing failed", "event_id", ev.ID, "type", ev.EventType, "err", err)
			_ = MarkFailed(ctx, w.Pool, ev.ID, ev.Attempts, err, now)
			continue
		}
		_ = MarkDone(ctx, w.Pool, ev.ID, now)
	}
}

func int64PtrFromPayload(p map[string]any, key string) *int64 {
	raw, ok := p[key]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case int64:
		if v > 0 {
			return &v
		}
	case int:
		if v > 0 {
			n := int64(v)
			return &n
		}
	case float64:
		if v > 0 {
			n := int64(v)
			return &n
		}
	}
	return nil
}

func strFromPayload(p map[string]any, key string) string {
	raw, ok := p[key]
	if !ok || raw == nil {
		return ""
	}
	s, _ := raw.(string)
	return strings.TrimSpace(s)
}
