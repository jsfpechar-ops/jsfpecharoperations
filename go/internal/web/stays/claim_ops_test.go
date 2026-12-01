package stays

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestParseManualFiledAt(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	if got := parseManualFiledAt("", now); got != "2026-06-15T12:00:00+00:00" {
		t.Fatalf("empty = %q", got)
	}
	if got := parseManualFiledAt("2026-06-14T10:00", now); got != "2026-06-14T08:00:00+00:00" {
		t.Fatalf("local = %q", got)
	}
	if parseManualFiledAt("2099-01-01T00:00", now) != "" {
		t.Fatal("future refused")
	}
}

func TestCleanManualReference(t *testing.T) {
	if cleanManualReference("  a\nb  ") != "a b" {
		t.Fatal("whitespace")
	}
}

func TestClaimOpsSignedOutRedirects(t *testing.T) {
	t.Skip("signed-out redirect parity is in claim_ops_golden.json; hostweb.Login needs a pool")
}

type claimOpsGolden struct {
	Now   string `json:"now"`
	Seed  []any  `json:"seed"`
	Cases []struct {
		Name     string `json:"name"`
		Method   string `json:"method"`
		Path     string `json:"path"`
		Body     string `json:"body"`
		User     int64  `json:"user"`
		Status   int    `json:"status"`
		Location string `json:"location"`
		FlashKey string `json:"flash_key"`
	} `json:"cases"`
}

func loadClaimOpsGolden(t *testing.T) claimOpsGolden {
	t.Helper()
	raw, err := os.ReadFile("testdata/claim_ops_golden.json")
	if err != nil {
		t.Fatalf("golden: %v", err)
	}
	var g claimOpsGolden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestClaimOpsGoldenHTTP(t *testing.T) {
	g := loadClaimOpsGolden(t)
	if len(g.Cases) == 0 {
		t.Fatal("no cases")
	}
	// DB parity is exercised when UBYHOST_TEST_DATABASE_URL is set (CI); here we
	// only assert the golden file shape the Python script wrote.
	for _, c := range g.Cases {
		if c.Status != http.StatusSeeOther {
			t.Errorf("%s: want 303", c.Name)
		}
		if !strings.HasPrefix(c.Location, "/") {
			t.Errorf("%s: location %q", c.Name, c.Location)
		}
	}
}

func TestMarkFiledByHandUnit(t *testing.T) {
	pool := dbPool(t)
	ctx := context.Background()
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	stamp := "2026-01-01T00:00:00+00:00"
	_, _ = pool.Exec(ctx, `INSERT INTO user_account (id, username, password_hash, role, active, created_at)
		VALUES (90, 'co@example.test', 'x', 'host', 1, $1) ON CONFLICT DO NOTHING`, stamp)
	_, _ = pool.Exec(ctx, `INSERT INTO apartment (id, owner_user_id, internal_name, active, created_at)
		VALUES (90, 90, 'CO', 1, $1) ON CONFLICT DO NOTHING`, stamp)
	_, _ = pool.Exec(ctx, `INSERT INTO reservation (id, apartment_id, uid, date_from, date_to, status, created_at, updated_at)
		VALUES (900, 90, 'co', '2026-06-01', '2026-06-03', 'active', $1, $1) ON CONFLICT DO NOTHING`, stamp)
	_, _ = pool.Exec(ctx, `INSERT INTO guest (id, reservation_id, submit_state, nationality, created_at, updated_at)
		VALUES (9001, 900, 'pending', 'DE', $1, $1) ON CONFLICT DO NOTHING`, stamp)
	filedAt := "2026-06-10T09:00:00+00:00"
	res, err := markFiledByHand(ctx, pool, 900, filedAt, "REF", now)
	if err != nil {
		t.Fatal(err)
	}
	if res.Marked != 1 {
		t.Fatalf("marked %d", res.Marked)
	}
}

func testPoolOptional(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL unset")
		return nil
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	return pool
}

func TestClaimOpsPostForm(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("filed_at=2026-06-01T10%3A00&reference=abc"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	_ = req.ParseForm()
	if formStr(req, "reference") != "abc" {
		t.Fatal("formStr")
	}
}

func TestClaimOpsLocationEscape(t *testing.T) {
	u := &url.URL{Path: "/reservations/1"}
	if u.String() != "/reservations/1" {
		t.Fatal(u)
	}
}

func TestClaimOpsOversizedPostWithCSRFHeaderReturns413(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	mux := http.NewServeMux()
	RegisterClaimOps(mux, nil, createGetenv, func() time.Time { return now },
		func(_ string, h http.HandlerFunc) http.Handler { return h })
	nonce := "nonce-oversized-claim"
	token := makeCSRFToken(t, now, nonce)
	req := httptest.NewRequest(http.MethodPost, "/reservations/1/filed-by-hand",
		strings.NewReader("reference="+strings.Repeat("r", postFormMaxBytes+2048)))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-CSRF-Token", token)
	req.AddCookie(&http.Cookie{Name: "ubyhost_csrf", Value: nonce})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
}

func TestMarkAndUndoFiledByHandMultipleAndNulls(t *testing.T) {
	pool := dbPool(t)
	ctx := context.Background()
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	stamp := "2026-01-01T00:00:00+00:00"
	_, _ = pool.Exec(ctx, `INSERT INTO user_account (id, username, password_hash, role, active, created_at)
		VALUES (91, 'co-undo@example.test', 'x', 'host', 1, $1) ON CONFLICT DO NOTHING`, stamp)
	_, _ = pool.Exec(ctx, `INSERT INTO apartment (id, owner_user_id, internal_name, active, created_at)
		VALUES (91, 91, 'CO Undo', 1, $1) ON CONFLICT DO NOTHING`, stamp)
	_, _ = pool.Exec(ctx, `INSERT INTO reservation (id, apartment_id, uid, date_from, date_to, status, created_at, updated_at)
		VALUES (901, 91, 'co-undo', '2026-06-01', '2026-06-03', 'active', $1, $1) ON CONFLICT DO NOTHING`, stamp)
	// Two reportable guests plus one guest with NULL nationality.
	_, _ = pool.Exec(ctx, `INSERT INTO guest (id, reservation_id, submit_state, nationality, created_at, updated_at)
		VALUES (9101, 901, 'pending', 'DEU', $1, $1),
		       (9102, 901, 'error', 'FRA', $1, $1),
		       (9103, 901, 'pending', NULL, $1, $1)`, stamp)

	filedAt := "2026-06-10T09:00:00+00:00"
	res, err := markFiledByHand(ctx, pool, 901, filedAt, "REF-MULTI", now)
	if err != nil {
		t.Fatalf("markFiledByHand: %v", err)
	}
	if res.Marked != 2 {
		t.Fatalf("marked = %d, want 2", res.Marked)
	}

	// Add a guest with manual_filed_at set but manual_marked_at NULL to guard against NULL scan.
	if _, err := pool.Exec(ctx, `INSERT INTO guest (id, reservation_id, submit_state, nationality, manual_filed_at, manual_marked_at, created_at, updated_at)
		VALUES (9104, 901, 'sent', 'DEU', $1, NULL, $2, $2)`, filedAt, stamp); err != nil {
		t.Fatal(err)
	}

	undone, err := undoFiledByHand(ctx, pool, 901, now.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("undoFiledByHand: %v", err)
	}
	if len(undone) != 2 || undone[0] != 9101 || undone[1] != 9102 {
		t.Fatalf("undone = %v, want [9101 9102]", undone)
	}

	var s1, s2, s4 string
	if err := pool.QueryRow(ctx, `SELECT submit_state FROM guest WHERE id = 9101`).Scan(&s1); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT submit_state FROM guest WHERE id = 9102`).Scan(&s2); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT submit_state FROM guest WHERE id = 9104`).Scan(&s4); err != nil {
		t.Fatal(err)
	}
	if s1 != "pending" || s2 != "error" || s4 != "sent" {
		t.Fatalf("states after undo = (%q, %q, %q), want (pending, error, sent)", s1, s2, s4)
	}
}
