package layout

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

func TestRenderRecordsShellAndRenderTiming(t *testing.T) {
	tpl, err := Parse(nil, os.DirFS("testdata"), "golden_page.html")
	if err != nil {
		t.Fatal(err)
	}
	ctx, rt := hostweb.WithRequestTiming(context.Background())
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/login", nil).WithContext(ctx)
	env := Env{Getenv: func(string) string { return "" }, Now: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)}
	if err := render(rec, req, env, shell{}, "CSRF", Page{Title: "Test"}, tpl, "golden", map[string]any{"Value": "ok"}); err != nil {
		t.Fatalf("render failed: %v", err)
	}
	_, renderMs := rt.Breakdown()
	if renderMs <= 0 {
		t.Fatalf("expected positive render_ms recorded, got %v", renderMs)
	}
}

func TestLoadShellBillingDedupAndConcurrency(t *testing.T) {
	base := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	name := fmt.Sprintf("ubyhost_go_layout_perf_%d", time.Now().UnixNano())
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal("admin connect failed")
	}
	defer admin.Close(ctx)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	cfg, err := pgxpool.ParseConfig(base)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	for _, q := range []string{
		`CREATE TABLE user_account (id BIGINT PRIMARY KEY, username TEXT NOT NULL, role TEXT NOT NULL DEFAULT 'host', active INTEGER NOT NULL DEFAULT 1, session_version INTEGER NOT NULL DEFAULT 1, display_name TEXT, deletion_due_at TEXT, email TEXT, two_factor_prompted_at TEXT, totp_enabled INTEGER, signup_at TEXT)`,
		`CREATE TABLE apartment (id BIGINT PRIMARY KEY, owner_user_id BIGINT, archived_at TEXT, internal_name TEXT)`,
		`CREATE TABLE billing_account (owner_user_id BIGINT PRIMARY KEY, status TEXT NOT NULL, plan TEXT, trial_ends_at TEXT, period_end TEXT)`,
		`CREATE TABLE reservation (id BIGINT PRIMARY KEY, apartment_id BIGINT, date_from TEXT, date_to TEXT, declared_guests INTEGER, expected_guests_override INTEGER, lead_reduced_guests INTEGER)`,
		`CREATE TABLE alert (id BIGINT PRIMARY KEY, level TEXT NOT NULL, kind TEXT NOT NULL, apartment_id INTEGER, reservation_id INTEGER, owner_user_id INTEGER, dedupe_key TEXT, message TEXT NOT NULL, detail TEXT, created_at TEXT NOT NULL, resolved_at TEXT, params TEXT)`,
		`CREATE TABLE guest (id BIGINT PRIMARY KEY, reservation_id BIGINT, is_lead INTEGER NOT NULL DEFAULT 0, archived_at TEXT, nationality TEXT, submit_state TEXT, manual_filed_at TEXT, submitted_at TEXT, identity_verified_at TEXT, stay_from TEXT, stay_to TEXT, surname TEXT, first_name TEXT, res_country TEXT, purpose TEXT, note TEXT, doc_number TEXT, doc_number_enc TEXT, visa_number TEXT, visa_number_enc TEXT, birth_date TEXT, birth_date_enc TEXT, res_street TEXT, res_street_enc TEXT, res_city TEXT, res_city_enc TEXT, signature_png TEXT, signature_png_enc TEXT)`,
		`CREATE TABLE rate_limit_event (id BIGSERIAL PRIMARY KEY, scope TEXT NOT NULL, key TEXT NOT NULL, at DOUBLE PRECISION NOT NULL)`,
		`CREATE TABLE legal_acceptance (id BIGINT PRIMARY KEY, user_account_id BIGINT NOT NULL, document TEXT NOT NULL, version TEXT NOT NULL, accepted_at TEXT, method TEXT)`,
		`INSERT INTO user_account (id, username, role, active, session_version, display_name, email) VALUES (1, 'host-1', 'host', 1, 1, 'Host One', 'host1@x.cz'), (2, 'paused-2', 'host', 1, 1, 'Paused', 'paused@x.cz')`,
		`INSERT INTO apartment VALUES (1, 1, NULL, 'Flat A')`,
		`INSERT INTO billing_account VALUES (1, 'active', 'standard', NULL, '2026-12-31'), (2, 'paused', 'standard', NULL, NULL)`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	dbEnv := func(k string) string {
		switch k {
		case "UBYHOST_BILLING_ENABLED":
			return "1"
		case "UBYHOST_SECRET_KEY":
			return "test-secret-key-for-layout-perf-0123456789"
		}
		return os.Getenv(k)
	}
	versions := session.CurrentVersions(dbEnv)
	var accID int64 = 1
	for _, uid := range []int64{1, 2} {
		for _, doc := range []string{"terms", "privacy", "dpa"} {
			if _, err := pool.Exec(ctx, `INSERT INTO legal_acceptance (id, user_account_id, document, version, accepted_at, method) VALUES ($1, $2, $3, $4, '2026-01-01T00:00:00+00:00', 'clickwrap')`,
				accID, uid, doc, versions[doc]); err != nil {
				t.Fatal(err)
			}
			accID++
		}
	}
	secret, err := secure.LoadSecret(dbEnv)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Verify gate.Login enforces paused billing on POST even when loadShell is never called.
	pausedCookie := session.Sign(secret, map[string]any{"uid": int64(2), "sv": int64(1), "iat": now.Unix(), "rf": now.Unix()}, now)
	pausedReq := httptest.NewRequest(http.MethodPost, "/apartments", nil)
	pausedReq.AddCookie(&http.Cookie{Name: session.CookieName, Value: pausedCookie})
	pausedRec := httptest.NewRecorder()
	gotHost, err := hostweb.Login(pausedRec, pausedReq, pool, dbEnv, now)
	if err != nil || gotHost != nil || pausedRec.Code != http.StatusSeeOther || pausedRec.Header().Get("Location") != "/predplatne?paused=1" {
		t.Fatalf("paused POST gate = host:%v err:%v code:%d loc:%q, want redirect to /predplatne?paused=1", gotHost, err, pausedRec.Code, pausedRec.Header().Get("Location"))
	}

	// 2. Verify gate.Login populates WorkspaceBilling on POST and loadShell produces identical shell.
	activeCookie := session.Sign(secret, map[string]any{"uid": int64(1), "sv": int64(1), "iat": now.Unix(), "rf": now.Unix()}, now)
	postReq := httptest.NewRequest(http.MethodPost, "/apartments", nil)
	postReq.AddCookie(&http.Cookie{Name: session.CookieName, Value: activeCookie})
	postRec := httptest.NewRecorder()
	hWithBilling, err := hostweb.Login(postRec, postReq, pool, dbEnv, now)
	if err != nil || hWithBilling == nil || hWithBilling.WorkspaceBilling == nil || !hWithBilling.WorkspaceBilling.Loaded {
		t.Fatalf("expected WorkspaceBilling populated by Login, got %+v err=%v", hWithBilling, err)
	}

	shDedup, err := loadShell(ctx, httptest.NewRequest(http.MethodGet, "/apartments", nil), Env{Pool: pool, Getenv: dbEnv, Now: now}, hWithBilling)
	if err != nil {
		t.Fatal(err)
	}
	hWithoutBilling := *hWithBilling
	hWithoutBilling.WorkspaceBilling = nil
	shFull, err := loadShell(ctx, httptest.NewRequest(http.MethodGet, "/apartments", nil), Env{Pool: pool, Getenv: dbEnv, Now: now}, &hWithoutBilling)
	if err != nil {
		t.Fatal(err)
	}
	if shDedup.Billing != shFull.Billing || shDedup.PropertyCount != shFull.PropertyCount || shDedup.WorkspaceName != shFull.WorkspaceName {
		t.Fatalf("dedup shell %+v != full shell %+v", shDedup, shFull)
	}

	// 3. Concurrent loadShell calls under -race.
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := loadShell(ctx, httptest.NewRequest(http.MethodGet, "/apartments", nil), Env{Pool: pool, Getenv: dbEnv, Now: now}, hWithBilling); err != nil {
				t.Errorf("concurrent loadShell failed: %v", err)
			}
		}()
	}
	wg.Wait()
}
