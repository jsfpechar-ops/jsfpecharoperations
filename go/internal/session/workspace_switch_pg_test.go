package session

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func sessionSwitchPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	name := fmt.Sprintf("ubyhost_go_sess_ws_%d", time.Now().UnixNano())
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		admin.Close(ctx)
		t.Fatal(err)
	}
	admin.Close(ctx)
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), base)
		if err != nil {
			return
		}
		defer c.Close(context.Background())
		_, _ = c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	})
	cfg, err := pgxpool.ParseConfig(base)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	files, _ := filepath.Glob("../../../migrations_pg/*.sql")
	sort.Strings(files)
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		up := string(raw)
		if i := strings.Index(up, "-- +goose Up"); i >= 0 {
			up = up[i+len("-- +goose Up"):]
		}
		if i := strings.Index(up, "-- +goose Down"); i >= 0 {
			up = up[:i]
		}
		if _, err := pool.Exec(ctx, up); err != nil {
			t.Fatalf("%s: %v", filepath.Base(f), err)
		}
	}
	return pool
}

func TestWorkspaceSwitchingLiveRoleScopeAndRevocationPG(t *testing.T) {
	pool := sessionSwitchPool(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	secret := "test-session-secret-0123456789abcdef"
	env := func(k string) string {
		switch k {
		case "UBYHOST_SECRET_KEY":
			return secret
		case "UBYHOST_PMS_ENABLED", "UBYHOST_ULTRA_ENABLED":
			return "1"
		}
		return ""
	}

	var ownerID, memberID, adminID int64
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at)
		VALUES ('owner@ex.test', 'h', 'host', 1, 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&ownerID)
	_, _ = pool.Exec(ctx, `INSERT INTO billing_account (owner_user_id, status, plan, payment_method, founder, updated_at)
		VALUES ($1, 'active', 'ultra', 'card', 0, '2026-12-01T00:00:00Z')`, ownerID)
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, email, password_hash, role, active, session_version, created_at)
		VALUES ('member@ex.test', 'member@ex.test', 'h', 'host', 1, 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&memberID)
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at)
		VALUES ('admin@ex.test', 'h', 'admin', 1, 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&adminID)

	_, err := pool.Exec(ctx, `INSERT INTO workspace_member (
		owner_user_id, member_user_id, email, display_name, role, property_scope_json,
		invite_token_hash, status, invited_by_user_id, invited_at, accepted_at, updated_at
	) VALUES ($1, $2, 'member@ex.test', 'Member', 'reception', '[101]', '', 'active', $1, '2026-12-01T00:00:00Z', '2026-12-01T00:01:00Z', '2026-12-01T00:01:00Z')`,
		ownerID, memberID)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Active team session with "ws": ownerID resolves workspace, role, and scope [101].
	memberToken := Sign(secret, map[string]any{"uid": memberID, "sv": int64(1), "iat": now.Unix(), "ws": ownerID}, now)
	h, err := Load(ctx, pool, memberToken, now, env)
	if err != nil || h == nil {
		t.Fatalf("Load switched member failed: h=%+v err=%v", h, err)
	}
	if h.Account.ID != memberID || h.Workspace.ID != ownerID || !h.Delegated || h.WorkspaceRole != "reception" || !h.CanAccessApartment(101) || h.CanAccessApartment(202) {
		t.Fatalf("unexpected switched host: %+v", h)
	}

	// 1b. Disabling UBYHOST_PMS_ENABLED immediately drops delegated access on the existing cookie!
	offEnv := func(k string) string {
		if k == "UBYHOST_SECRET_KEY" {
			return secret
		}
		return "0"
	}
	hOff, err := Load(ctx, pool, memberToken, now, offEnv)
	if err != nil || hOff.Delegated || hOff.Workspace.ID != memberID || hOff.WorkspaceRole != "owner" {
		t.Fatalf("with PMS off, delegated cookie must fail closed to own workspace: %+v err=%v", hOff, err)
	}

	// 2. Role & scope update takes effect IMMEDIATELY in the SAME existing cookie!
	if _, err := pool.Exec(ctx, `UPDATE workspace_member SET role = 'manager', property_scope_json = '[101, 202]' WHERE owner_user_id = $1 AND member_user_id = $2`, ownerID, memberID); err != nil {
		t.Fatal(err)
	}
	h2, err := Load(ctx, pool, memberToken, now, env)
	if err != nil || h2.WorkspaceRole != "manager" || !h2.CanAccessApartment(202) {
		t.Fatalf("role/scope update not reflected live in existing session: %+v err=%v", h2, err)
	}

	// 3. Revocation immediately fails closed back to member's own workspace!
	if _, err := pool.Exec(ctx, `UPDATE workspace_member SET status = 'revoked' WHERE owner_user_id = $1 AND member_user_id = $2`, ownerID, memberID); err != nil {
		t.Fatal(err)
	}
	h3, err := Load(ctx, pool, memberToken, now, env)
	if err != nil || h3.Workspace.ID != memberID || h3.WorkspaceRole != "owner" {
		t.Fatalf("revoked member must fail closed back to own workspace, got %+v err=%v", h3, err)
	}

	// 4. Admin impersonation ("as") stays 100% preserved!
	adminToken := Sign(secret, map[string]any{"uid": adminID, "sv": int64(1), "iat": now.Unix(), "as": ownerID, "ast": now.Unix()}, now)
	ha, err := Load(ctx, pool, adminToken, now, env)
	if err != nil || !ha.Impersonating || ha.Workspace.ID != ownerID || ha.RoleOrOwner() != "owner" {
		t.Fatalf("admin impersonation broken: %+v err=%v", ha, err)
	}
}
