package booking

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

type cancelPDFsGolden struct {
	Now   string `json:"now"`
	Seed  []any  `json:"seed"`
	Cases []struct {
		Name        string `json:"name"`
		Method      string `json:"method"`
		Path        string `json:"path"`
		Status      int    `json:"status"`
		Location    string `json:"location,omitempty"`
		ContentType string `json:"content_type,omitempty"`
	} `json:"cases"`
}

func loadCancelPDFsGolden(t *testing.T) cancelPDFsGolden {
	t.Helper()
	raw, err := os.ReadFile("testdata/cancel_pdfs_golden.json")
	if err != nil {
		t.Fatalf("golden: %v", err)
	}
	var g cancelPDFsGolden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestCancelPDFsGoldenShape(t *testing.T) {
	g := loadCancelPDFsGolden(t)
	if len(g.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range g.Cases {
		if c.Status == 0 {
			t.Errorf("%s: missing status", c.Name)
		}
		if c.Method == http.MethodPost && c.Status == http.StatusSeeOther && !strings.HasPrefix(c.Location, "/p/") {
			t.Errorf("%s: location %q", c.Name, c.Location)
		}
	}
}

func TestCancelPDFsRoutes(t *testing.T) {
	g := loadGolden(t)
	pool := testPool(t)
	seed(t, pool, g)
	env := map[string]string{"UBYHOST_SECRET_KEY": g.Secret}
	mux := http.NewServeMux()
	RegisterCancelPDFs(mux, pool, func(k string) string { return env[k] }, func() time.Time { return mustTime(t, g.Now) }, func(_ string, h http.HandlerFunc) http.Handler { return h })
	token := ManageToken(g.Secret, 501)
	bad := token + "x"
	for _, c := range []struct {
		method, path string
		want         int
	}{
		{http.MethodPost, "/p/old-town/b/501/" + bad + "/cancel", http.StatusNotFound},
		{http.MethodGet, "/p/old-town/b/501/" + bad + "/invoice.pdf", http.StatusNotFound},
		{http.MethodGet, "/p/old-town/b/501/" + token + "/correction.pdf", http.StatusNotFound},
	} {
		req := httptest.NewRequest(c.method, c.path, nil)
		req.RemoteAddr = "203.0.113.9:1"
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s %s: %d", c.method, c.path, rec.Code)
		}
	}
}

func TestGuestCancelIdempotentNotCancellable(t *testing.T) {
	url := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL unset")
	}
	pool := testPool(t)
	g := loadGolden(t)
	seed(t, pool, g)
	ctx := t.Context()
	now := mustTime(t, g.Now)
	_, err := GuestCancel(ctx, pool, 502, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := GuestCancel(ctx, pool, 502, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Error != "not_cancellable" {
		t.Fatalf("second cancel: %v", res)
	}
}

func TestGuestCancelExpiresClaimAndAlertsRegisteredGuests(t *testing.T) {
	url := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL unset")
	}
	pool := testPool(t)
	g := loadGolden(t)
	seed(t, pool, g)
	ctx := t.Context()
	now := mustTime(t, g.Now)

	var aptID int64
	if err := pool.QueryRow(ctx, `SELECT apartment_id FROM site_booking WHERE id = 502`).Scan(&aptID); err != nil {
		t.Fatalf("site_booking 502 apartment_id: %v", err)
	}
	var resID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, status, created_at, updated_at)
		 VALUES ($1, 'site', 'site-guest-cancel-502', '2027-06-01', '2027-06-03', 'active', '2027-01-01T00:00:00Z', '2027-01-01T00:00:00Z')
		 RETURNING id`, aptID).Scan(&resID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE site_booking SET status = 'paid', pay_method = 'card', date_from = '2027-06-01', date_to = '2027-06-03', reservation_id = $1 WHERE id = 502`, resID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO reservation_claim (reservation_id, state, token_hash, created_at, updated_at)
		 VALUES ($1, 'claimed', 'tok_hash_502', '2027-01-01T00:00:00Z', '2027-01-01T00:00:00Z')
		 ON CONFLICT (reservation_id) DO UPDATE SET token_hash = 'tok_hash_502', guest_access_locked_at = NULL`,
		resID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO email_outbox (kind, idempotency_key, to_email, subject, payload, state, reservation_id, created_at, updated_at)
		 VALUES ('guest_invite', 'test:502:invite', 'g@example.test', 'subj', '{}', 'queued', $1, '2027-01-01T00:00:00Z', '2027-01-01T00:00:00Z')`,
		resID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO guest (reservation_id, created_at, updated_at, submit_state, stay_from, stay_to)
		 VALUES ($1, '2027-01-01T00:00:00Z', '2027-01-01T00:00:00Z', 'pending', '2027-06-01', '2027-06-03')`,
		resID); err != nil {
		t.Fatal(err)
	}

	res, err := GuestCancelWithEnv(ctx, pool, 502, now, nil, func(string) string { return "" })
	if err != nil || res.Error != "" {
		t.Fatalf("GuestCancelWithEnv: res=%v err=%v", res, err)
	}
	var lockedAt *string
	var tokenHash *string
	if err := pool.QueryRow(ctx, `SELECT token_hash, guest_access_locked_at FROM reservation_claim WHERE reservation_id = $1`, resID).Scan(&tokenHash, &lockedAt); err != nil {
		t.Fatal(err)
	}
	if tokenHash != nil || lockedAt == nil {
		t.Fatalf("claim not locked: token_hash=%v guest_access_locked_at=%v", tokenHash, lockedAt)
	}
	var outboxState string
	if err := pool.QueryRow(ctx, `SELECT state FROM email_outbox WHERE idempotency_key = 'test:502:invite'`).Scan(&outboxState); err != nil {
		t.Fatal(err)
	}
	if outboxState != "failed" {
		t.Fatalf("outbox state = %q, want failed", outboxState)
	}
	var alertCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM alert WHERE dedupe_key = $1 AND resolved_at IS NULL`,
		fmt.Sprintf("cancelled_with_guests:%d", resID)).Scan(&alertCount); err != nil {
		t.Fatal(err)
	}
	if alertCount != 1 {
		t.Fatalf("cancelled_with_guests alerts = %d, want 1", alertCount)
	}
}
