package main

// Event-driven agent runtime worker (Phase 1 -> Phase 2 bridge).
// Dormant until AGENT_RUNTIME_ENABLED=1 is set; safely idles until migration
// 00031 (domain_outbox + agent_exception) is applied.

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/agentruntime"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/webhooks"
)

func init() {
	registerBackground("agent_runtime", agentRuntimeTask)
}

func agentRuntimeTask(pool *pgxpool.Pool) (func(context.Context), error) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("AGENT_RUNTIME_ENABLED"))) {
	case "1", "true", "yes", "on":
		if pool == nil {
			return nil, nil
		}
		w := &agentruntime.Worker{Pool: pool}
		store := webhooks.PGStore{Pool: pool, Getenv: os.Getenv}
		w.Router.DeliverWebhook = func(ctx context.Context, ev agentruntime.Event, now time.Time) error {
			return webhooks.DeliverForOwner(ctx, store, nil, ev.OwnerUserID, webhooks.EventPayload{
				DeliveryID:  fmt.Sprintf("outbox_%d", ev.ID),
				EventType:   ev.EventType,
				OwnerUserID: ev.OwnerUserID,
				OccurredAt:  ev.CreatedAt,
				Data:        ev.Payload,
			}, now)
		}
		return w.Run, nil
	default:
		return nil, nil
	}
}
