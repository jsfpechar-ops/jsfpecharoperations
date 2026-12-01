package mcp

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Enabled reports whether the UbyHost MCP server is switched on via UBYHOST_MCP_ENABLED.
func Enabled(getenv func(string) string) bool {
	if getenv == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(getenv("UBYHOST_MCP_ENABLED"))) {
	case "1", "true", "yes":
		return true
	}
	return false
}

func billingEnabled(getenv func(string) string) bool {
	if getenv == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(getenv("UBYHOST_BILLING_ENABLED"))) {
	case "1", "true", "yes":
		return true
	}
	return false
}

// evalOwnerAllowed checks the plan requirement for UbyHost MCP:
//   - When billing is disabled (dev/staging): allowed.
//   - When billing is enabled: requires active Max plan.
func evalOwnerAllowed(billingOn, hasAccount bool, status, plan string) bool {
	if !billingOn {
		return true
	}
	if !hasAccount {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(status), "active") &&
		strings.EqualFold(strings.TrimSpace(plan), "max")
}

// OwnerAllowed reports whether ownerID is entitled to use the UbyHost MCP server.
func OwnerAllowed(ctx context.Context, pool *pgxpool.Pool, getenv func(string) string, ownerID int64) (bool, error) {
	if ownerID <= 0 {
		return false, nil
	}
	billingOn := billingEnabled(getenv)
	if !billingOn {
		return true, nil
	}
	if pool == nil {
		return false, nil
	}
	var status string
	var plan *string
	err := pool.QueryRow(ctx, `SELECT status, plan FROM billing_account WHERE owner_user_id = $1`, ownerID).Scan(&status, &plan)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	planName := ""
	if plan != nil {
		planName = *plan
	}
	return evalOwnerAllowed(billingOn, true, status, planName), nil
}
