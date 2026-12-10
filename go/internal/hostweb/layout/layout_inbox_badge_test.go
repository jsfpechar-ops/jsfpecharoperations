package layout

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

func layoutBadgePool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	name := fmt.Sprintf("ubyhost_go_layout_badge_%d", time.Now().UnixNano())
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
	files, _ := filepath.Glob("../../../../migrations_pg/*.sql")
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

func TestShellPillReflectsWorkspaceModePG(t *testing.T) {
	pool := layoutBadgePool(t)
	ctx := context.Background()
	cases := []struct {
		username string
		wsMode   string
		flatMode string
		want     bool
	}{
		{"r15-stopped-ws@example.com", "suggest", "autopilot", false},
		{"r15-ws-only@example.com", "autopilot", "", true},
		{"r15-stopped-flat@example.com", "autopilot", "suggest", false},
		{"r15-enabled-flat@example.com", "autopilot", "autopilot", true},
	}
	for _, tc := range cases {
		var ownerID int64
		if err := pool.QueryRow(ctx,
			`INSERT INTO user_account (username, password_hash, role, active, created_at)
			 VALUES ($1, 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
			tc.username,
		).Scan(&ownerID); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx,
			`INSERT INTO leon_autonomy_policy (owner_user_id, apartment_id, mode, updated_at)
			 VALUES ($1, NULL, $2, '2026-12-09T10:00:00Z')`,
			ownerID, tc.wsMode,
		); err != nil {
			t.Fatal(err)
		}
		if tc.flatMode != "" {
			var aptID int64
			if err := pool.QueryRow(ctx,
				`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
				 VALUES ($1, 'r15 flat', 1, $2, '123456', '2026-01-01T00:00:00Z') RETURNING id`,
				ownerID, tc.username,
			).Scan(&aptID); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx,
				`INSERT INTO leon_autonomy_policy (owner_user_id, apartment_id, mode, updated_at)
				 VALUES ($1, $2, $3, '2026-12-09T10:00:00Z')`,
				ownerID, aptID, tc.flatMode,
			); err != nil {
				t.Fatal(err)
			}
		}
		got, err := loadLeonAutopilot(ctx, pool, ownerID)
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Fatalf("%s: loadLeonAutopilot = %v, want %v", tc.username, got, tc.want)
		}
	}
}

func TestLoadShellPopulatesLiveInboxBadge(t *testing.T) {
	pool := layoutBadgePool(t)
	ctx := context.Background()

	var ownerID, otherID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('ultra-badge@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('other-badge@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&otherID); err != nil {
		t.Fatal(err)
	}

	// 2 open needs_host threads for owner, 1 closed needs_host, 1 open needs_host=false, 1 other owner.
	for i, tc := range []struct {
		owner  int64
		closed bool
		needs  bool
	}{
		{ownerID, false, true},
		{ownerID, false, true},
		{ownerID, true, true},
		{ownerID, false, false},
		{otherID, false, true},
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO inbox_thread (
			owner_user_id, provider, external_thread_id, channel_name, guest_display_name,
			is_inquiry, is_closed, needs_host, last_message_at, created_at, updated_at
		) VALUES ($1, 'channex', $2, 'ABB', 'Guest', false, $3, $4, '2026-12-09T10:00:00Z', '2026-12-09T10:00:00Z', '2026-12-09T10:00:00Z')`,
			tc.owner, fmt.Sprintf("thr-%d", i), tc.closed, tc.needs); err != nil {
			t.Fatal(err)
		}
	}

	h := &session.Host{
		Account:          session.Account{ID: ownerID, Username: "ultra-badge@example.com", Role: "host"},
		Workspace:        session.Account{ID: ownerID, Username: "ultra-badge@example.com", Role: "host"},
		WorkspaceBilling: &session.BillingInfo{Loaded: true, Plan: "ultra", Status: "active"},
		Payload:          map[string]any{},
	}
	pmsEnv := func(k string) string {
		switch k {
		case "UBYHOST_PMS_ENABLED":
			return "1"
		case "UBYHOST_SECRET_KEY":
			return "test-secret-key-for-layout-badge-render"
		}
		return ""
	}
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	sh, err := loadShell(ctx, httptest.NewRequest(http.MethodGet, "/inbox", nil), Env{Pool: pool, Getenv: pmsEnv, Now: now}, h)
	if err != nil {
		t.Fatal(err)
	}
	if sh.InboxUnread != 2 {
		t.Fatalf("InboxUnread = %d, want 2", sh.InboxUnread)
	}

	// Render V2 view and verify Ultra shell renders InboxBadge="2", accurate Suggest pill (never false Autopilot),
	// ultra-shell.css, Stays & Cleaning links, and the 5-slot phone tabbar.
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/inbox", nil)
	if err := Render(w, r, Env{Pool: pool, Getenv: pmsEnv, Now: now}, h, Page{Title: "Inbox", Nav: "inbox", V2: true}, goldenTemplates(t), "golden", map[string]any{"Value": "v", "M": map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	body := w.Body.String()
	if !strings.Contains(body, `<span class="badge" data-inbox-badge>2</span>`) || !strings.Contains(body, `<span class="n" data-inbox-badge>2</span>`) {
		t.Fatalf("rendered V2 shell missing live InboxBadge=2")
	}
	for _, want := range []string{
		"/static/ultra-shell.css",
		`data-ultra-autopilot="suggest"`,
		`href="/reservations"`,
		`href="/cleaning"`,
		`data-ultra-nav-reviews`,
		`data-ultra-nav-statements`,
		`data-ultra-nav-team`,
		`class="tabs ultra-tabs"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("rendered V2 Ultra shell missing %q", want)
		}
	}
	if strings.Contains(body, `data-ultra-autopilot="on"`) {
		t.Fatalf("rendered V2 Ultra shell falsely claimed Autopilot active when in Suggest mode")
	}

	// Flip workspace policy to autopilot and verify the pill updates to data-ultra-autopilot="on".
	if _, err := pool.Exec(ctx,
		`INSERT INTO leon_autonomy_policy (owner_user_id, apartment_id, mode, updated_at)
		 VALUES ($1, NULL, 'autopilot', '2026-12-09T10:00:00Z')`, ownerID,
	); err != nil {
		t.Fatal(err)
	}
	wOn := httptest.NewRecorder()
	if err := Render(wOn, r, Env{Pool: pool, Getenv: pmsEnv, Now: now}, h, Page{Title: "Inbox", Nav: "inbox", V2: true}, goldenTemplates(t), "golden", map[string]any{"Value": "v", "M": map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(wOn.Body.String(), `data-ultra-autopilot="on"`) {
		t.Fatalf("rendered V2 Ultra shell missing data-ultra-autopilot=\"on\" when autopilot enabled")
	}

	// Render non-V2 view and verify InboxBadge="2" also appears in ui-sidebar & ui-tabbar.
	w1 := httptest.NewRecorder()
	if err := Render(w1, r, Env{Pool: pool, Getenv: pmsEnv, Now: now}, h, Page{Title: "Inbox", Nav: "inbox", V2: false}, goldenTemplates(t), "golden", map[string]any{"Value": "v", "M": map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	body1 := w1.Body.String()
	if !strings.Contains(body1, `<span class="ui-nav-count">2</span>`) || !strings.Contains(body1, `<span class="ui-nav-count" data-inbox-badge>2</span>`) {
		t.Fatalf("rendered non-V2 shell missing live InboxBadge=2")
	}
	// Owner sees Reviews, Statements, and Team in both desktop account menu and mobile More sheet.
	for _, want := range []string{"data-ultra-nav-reviews", "data-ultra-nav-statements", "data-ultra-nav-team", "data-ultra-more-reviews", "data-ultra-more-statements", "data-ultra-more-team"} {
		if !strings.Contains(body1, want) {
			t.Fatalf("owner Ultra shell missing %q", want)
		}
	}
	// Reception member sees Reviews only (never Statements or Team).
	hRec := *h
	hRec.WorkspaceRole = "reception"
	wRec := httptest.NewRecorder()
	if err := Render(wRec, r, Env{Pool: pool, Getenv: pmsEnv, Now: now}, &hRec, Page{Title: "Inbox", Nav: "inbox", V2: false}, goldenTemplates(t), "golden", map[string]any{"Value": "v", "M": map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	bodyRec := wRec.Body.String()
	if !strings.Contains(bodyRec, "data-ultra-nav-reviews") || strings.Contains(bodyRec, "data-ultra-nav-statements") || strings.Contains(bodyRec, "data-ultra-nav-team") {
		t.Fatalf("reception Ultra shell has wrong permission-aware links")
	}

	// Standard/Max without PMS must keep InboxUnread=0 and zero badge.
	offEnv := func(string) string { return "" }
	shOff, err := loadShell(ctx, httptest.NewRequest(http.MethodGet, "/reservations", nil), Env{Pool: pool, Getenv: offEnv, Now: now}, h)
	if err != nil {
		t.Fatal(err)
	}
	if shOff.InboxUnread != 0 {
		t.Fatalf("InboxUnread with PMS off = %d, want 0", shOff.InboxUnread)
	}
}
