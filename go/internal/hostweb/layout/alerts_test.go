package layout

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

func TestOpenAlertsSQLUsesUnionBranches(t *testing.T) {
	if !strings.Contains(openAlertsSQL, "WITH matched_ids AS") {
		t.Fatalf("expected WITH matched_ids CTE in openAlertsSQL")
	}
	if strings.Count(openAlertsSQL, "\n  UNION\n") != 2 {
		t.Fatalf("expected 3 UNION branches in openAlertsSQL, got:\n%s", openAlertsSQL)
	}
	if !strings.Contains(openAlertsSQL, "ORDER BY al.created_at DESC, al.id DESC") {
		t.Fatalf("expected ORDER BY al.created_at DESC, al.id DESC")
	}
}

func alertsDBPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	name := "ubyhost_go_layout_alerts_" + fmt.Sprintf("%d", time.Now().UnixNano())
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
	files, err := filepath.Glob("../../../../App/migrations_pg/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatal("no migrations found")
	}
	sort.Strings(files)
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		up := string(raw)
		if i := strings.Index(up, "-- +goose Down"); i >= 0 {
			up = up[:i]
		}
		if _, err := pool.Exec(ctx, up); err != nil {
			t.Fatalf("migration %s: %v", f, err)
		}
	}
	return pool
}

func TestLoadAlertsDeduplicatesAndOrders(t *testing.T) {
	pool := alertsDBPool(t)
	ctx := context.Background()
	var ownerID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at)
		VALUES ('alerts-host', 'x', 'host', 1, 1, '2026-06-15T10:00:00Z') RETURNING id`).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}

	// Insert an alert matching BOTH owner_user_id = ownerID AND kind IN systemAlertKinds.
	var bothSysID int64
	if err := pool.QueryRow(ctx, `INSERT INTO alert (level, kind, owner_user_id, dedupe_key, message, created_at)
		VALUES ('warning', 'turnstile_unavailable', $1, 'sys-1', 'turnstile', '2026-06-15T10:00:00Z') RETURNING id`, ownerID).Scan(&bothSysID); err != nil {
		t.Fatal(err)
	}
	// Insert an alert matching BOTH owner_user_id = ownerID AND job_failed hostJobFailedKeys.
	var bothJobID int64
	if err := pool.QueryRow(ctx, `INSERT INTO alert (level, kind, owner_user_id, dedupe_key, message, created_at)
		VALUES ('warning', 'job_failed', $1, 'job_failed:submit', 'job', '2026-06-15T10:00:00Z') RETURNING id`, ownerID).Scan(&bothJobID); err != nil {
		t.Fatal(err)
	}
	// Insert a newer owner alert.
	var newerID int64
	if err := pool.QueryRow(ctx, `INSERT INTO alert (level, kind, owner_user_id, dedupe_key, message, created_at)
		VALUES ('warning', 'feed_error', $1, 'feed-1', 'feed', '2026-06-15T11:00:00Z') RETURNING id`, ownerID).Scan(&newerID); err != nil {
		t.Fatal(err)
	}
	// Insert a critical alert (sorted first by sortAlerts regardless of created_at).
	var critID int64
	if err := pool.QueryRow(ctx, `INSERT INTO alert (level, kind, owner_user_id, dedupe_key, message, created_at)
		VALUES ('critical', 'ubyport_auth_failed', $1, 'auth-1', 'auth', '2026-06-15T09:00:00Z') RETURNING id`, ownerID).Scan(&critID); err != nil {
		t.Fatal(err)
	}
	// Insert an unrelated job_failed alert that must NOT be returned.
	if _, err := pool.Exec(ctx, `INSERT INTO alert (level, kind, owner_user_id, dedupe_key, message, created_at)
		VALUES ('warning', 'job_failed', NULL, 'job_failed:internal', 'internal', '2026-06-15T12:00:00Z')`); err != nil {
		t.Fatal(err)
	}

	got, err := loadAlerts(ctx, pool, ownerID)
	if err != nil {
		t.Fatal(err)
	}
	// Expected order: critID (critical), newerID (11:00), bothJobID (10:00, higher id), bothSysID (10:00, lower id).
	want := []int64{critID, newerID, bothJobID, bothSysID}
	if len(got) != len(want) {
		t.Fatalf("got %d alerts, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i].ID != want[i] {
			t.Fatalf("alert[%d].ID = %d, want %d", i, got[i].ID, want[i])
		}
	}
}

func TestBuildAlertStackSuppressesCurrentReservation(t *testing.T) {
	id42 := int64(42)
	id99 := int64(99)
	cards := []alertCard{
		{ID: 1, Level: "critical", Kind: "deadline_overdue", ReservationID: &id42, ActionKey: "notification.open_stay", ActionHref: "/reservations/42"},
		{ID: 2, Level: "critical", Kind: "deadline_overdue", ReservationID: &id99, ActionKey: "notification.open_stay", ActionHref: "/reservations/99"},
		{ID: 3, Level: "warning", Kind: "ubyport_auth_failed"},
	}
	noopT := func(k string, _ ...any) string { return k }

	st := buildAlertStack(cards, 0, "/reservations/42", "", true, false, noopT)
	if !st.Show {
		t.Fatalf("expected stack to show for remaining alerts")
	}
	if len(st.Lines) != 2 {
		t.Fatalf("got %d lines, want 2: %+v", len(st.Lines), st.Lines)
	}
	for _, line := range st.Lines {
		if line.ReservationID != nil && *line.ReservationID == 42 {
			t.Fatalf("expected reservation 42 alert to be suppressed on /reservations/42")
		}
	}

	onlySelf := buildAlertStack(cards[:1], 0, "/reservations/42", "", true, false, noopT)
	if onlySelf.Show || len(onlySelf.Lines) != 0 {
		t.Fatalf("expected empty hidden stack when only current reservation alert exists, got %+v", onlySelf)
	}

	onDash := buildAlertStack(cards[:1], 0, "/", "", true, false, noopT)
	if !onDash.Show || len(onDash.Lines) != 1 || onDash.Lines[0].ID != 1 {
		t.Fatalf("expected reservation 42 alert to still show on /, got %+v", onDash)
	}
}

