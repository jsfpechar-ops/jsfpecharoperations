package agentruntime

import (
	"context"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/exceptions"
)

func TestOutboxStateMachinePinned(t *testing.T) {
	states := []string{OutboxPending, OutboxProcessing, OutboxDone, OutboxFailed}
	allowed := map[[2]string]bool{
		{OutboxPending, OutboxProcessing}: true,
		{OutboxProcessing, OutboxDone}:    true,
		{OutboxProcessing, OutboxFailed}:  true,
		{OutboxProcessing, OutboxPending}: true,
		{OutboxFailed, OutboxPending}:     true,
	}
	for _, from := range states {
		for _, to := range states {
			want := allowed[[2]string{from, to}]
			if got := CanTransitionOutbox(from, to); got != want {
				t.Errorf("CanTransitionOutbox(%q, %q) = %v, want %v", from, to, got, want)
			}
		}
	}
}

func TestValidatePayloadBlocksSensitiveKeys(t *testing.T) {
	if _, err := ValidatePayload(map[string]any{"passport": "P999"}); err == nil {
		t.Fatal("passport key must be blocked in domain_outbox payload")
	}
	if _, err := ValidatePayload(map[string]any{"api_key": "sk-123"}); err == nil {
		t.Fatal("api_key must be blocked in domain_outbox payload")
	}
	if raw, err := ValidatePayload(map[string]any{"reservation_id": 42, "code": "106"}); err != nil || raw == "" {
		t.Fatalf("safe payload rejected: %v", err)
	}
}

func TestRouterRoutesEscalationEventsDeterministically(t *testing.T) {
	var raised []exceptions.RaiseInput
	var escalatedIDs []int64
	router := Router{
		RaiseException: func(_ context.Context, in exceptions.RaiseInput, _ time.Time) (int64, error) {
			raised = append(raised, in)
			return int64(len(raised) * 10), nil
		},
		OnEscalated: func(_ context.Context, _ Event, exID int64) error {
			escalatedIDs = append(escalatedIDs, exID)
			return nil
		},
	}

	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	events := []Event{
		{OwnerUserID: 7, EventType: EventLeonQuestionEscalated, AggregateID: 101, Payload: map[string]any{"apartment_id": 3, "summary": "Where do I park a van?"}},
		{OwnerUserID: 7, EventType: EventFilingRejected, AggregateID: 202, Payload: map[string]any{"reservation_id": 9, "summary_en": "Code 106 invalid birth date"}},
		{OwnerUserID: 7, EventType: EventDoorCodeFailed, AggregateID: 303, Payload: map[string]any{"reservation_id": 9, "summary_en": "Gateway offline"}},
		{OwnerUserID: 7, EventType: EventStayCreated, AggregateID: 404},
	}
	for _, ev := range events {
		if err := router.Route(context.Background(), ev, now); err != nil {
			t.Fatalf("Route(%s) failed: %v", ev.EventType, err)
		}
	}
	if len(raised) != 3 {
		t.Fatalf("expected 3 raised exceptions, got %d", len(raised))
	}
	if raised[0].Code != exceptions.CodeLeonQuestionEscalated ||
		raised[1].Code != exceptions.CodeFilingRejected ||
		raised[2].Code != exceptions.CodeLockCodeFailed {
		t.Fatalf("unexpected routed codes: %+v", raised)
	}
	if len(escalatedIDs) != 3 || escalatedIDs[0] != 10 {
		t.Fatalf("OnEscalated hook not fired properly: %v", escalatedIDs)
	}
}

func TestRouterDeliversWebhookForEveryEvent(t *testing.T) {
	raised := 0
	var delivered []string
	router := Router{
		RaiseException: func(ctx context.Context, in exceptions.RaiseInput, now time.Time) (int64, error) {
			raised++
			return 1, nil
		},
		DeliverWebhook: func(ctx context.Context, ev Event, now time.Time) error {
			delivered = append(delivered, ev.EventType)
			return nil
		},
	}
	now := time.Unix(1_800_000_000, 0)
	for _, typ := range []string{EventLeonQuestionEscalated, EventFilingRejected, EventDoorCodeFailed, EventStayUpdated} {
		ev := Event{OwnerUserID: 7, EventType: typ, AggregateID: 3, Payload: map[string]any{}}
		if err := router.Route(context.Background(), ev, now); err != nil {
			t.Fatalf("Route(%s) failed: %v", typ, err)
		}
	}
	if raised != 3 {
		t.Errorf("exception events raised %d times, want 3", raised)
	}
	if len(delivered) != 4 || delivered[3] != EventStayUpdated {
		t.Errorf("webhook dispatch = %v, want all four events", delivered)
	}
}

func TestBackoffDelay(t *testing.T) {
	if BackoffDelay(1) != time.Minute || BackoffDelay(2) != 5*time.Minute || BackoffDelay(3) != 15*time.Minute || BackoffDelay(9) != 60*time.Minute {
		t.Fatalf("unexpected backoff curve: %v %v %v %v", BackoffDelay(1), BackoffDelay(2), BackoffDelay(3), BackoffDelay(9))
	}
}
