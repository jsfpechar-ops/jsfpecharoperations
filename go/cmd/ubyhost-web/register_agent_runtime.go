package main

// Event-driven agent runtime worker (Phase 1 -> Phase 2 bridge).
// Dormant until AGENT_RUNTIME_ENABLED=1 is set; safely idles until migration
// 00031 (domain_outbox + agent_exception) is applied.

import (
	"context"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/agentruntime"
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
		return w.Run, nil
	default:
		return nil, nil
	}
}
