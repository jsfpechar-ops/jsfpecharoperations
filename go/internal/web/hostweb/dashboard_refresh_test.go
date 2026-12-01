package hostweb

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	hw "github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

func TestDashboardRefreshesRememberMeSessionCookie(t *testing.T) {
	url := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL unset")
	}
	raw, err := os.ReadFile("testdata/dashboard_golden.json")
	if err != nil {
		t.Fatalf("golden: %v", err)
	}
	var g dashGolden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := seedGolden(ctx, pool, g.Seed); err != nil {
		if strings.Contains(err.Error(), "does not exist") {
			t.Skip("dashboard golden needs migrated test schema: ", err)
		}
		t.Fatal(err)
	}
	getenv := func(k string) string {
		if v, ok := g.Env[k]; ok {
			return v
		}
		if k == "UBYHOST_SECRET_KEY" {
			return "golden-secret-key-not-for-real-use"
		}
		return ""
	}
	issuedAt, _ := time.Parse(time.RFC3339, "2026-06-13T12:00:00Z")
	nowAt, _ := time.Parse(time.RFC3339, "2026-06-15T12:00:00Z") // 48h later -> refresh triggers
	secret, err := secure.LoadSecret(getenv)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := session.IssueSession(secret, 1, 1, session.IssueOptions{Remember: true}, issuedAt)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "app.ubyhost.example"
	req.AddCookie(&http.Cookie{Name: session.CookieName, Value: tok})
	reqCtx, rt := hw.WithRequestTiming(req.Context())
	req = req.WithContext(reqCtx)

	rec := httptest.NewRecorder()
	DashboardHandler(pool, getenv, nil, func() time.Time { return nowAt }).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status=%d want 200", rec.Code)
	}
	outHeader := http.Header{}
	if err := rt.RefreshSession(outHeader); err != nil {
		t.Fatalf("RefreshSession: %v", err)
	}
	found := false
	for _, sc := range outHeader.Values("Set-Cookie") {
		if strings.HasPrefix(sc, session.CookieName+"=") {
			found = true
			if strings.Contains(sc, tok) {
				t.Fatalf("expected refreshed session token, got original token")
			}
		}
	}
	if !found {
		t.Fatalf("expected GET / to record remember-me session for refresh, got Set-Cookie=%v", outHeader.Values("Set-Cookie"))
	}
}
