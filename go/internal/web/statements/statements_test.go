package statements

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	stmt "github.com/jsfpechar-ops/jsfpecharoperations/go/internal/statements"
)

var testNow = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

var rawColorRe = regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`)

var tmplKeyRe = regexp.MustCompile(`\{\{t "([a-z_.]+)"`)

func testEnv(key string) string {
	switch key {
	case "UBYHOST_PMS_ENABLED", "UBYHOST_ULTRA_ENABLED":
		return "1"
	case "UBYHOST_SECRET_KEY":
		return "test-secret-key-0123456789abcdef0123456789abcdef"
	}
	return ""
}

func ultraHost(acct int64, email string) *session.Host {
	return &session.Host{
		Account:          session.Account{ID: acct, Username: email, Role: "host"},
		Workspace:        session.Account{ID: acct, Username: email, Role: "host"},
		WorkspaceBilling: &session.BillingInfo{Loaded: true, Plan: "ultra", Status: "active"},
	}
}

func deps(pool *pgxpool.Pool, h *session.Host, seen *pageData) StatementsDeps {
	return StatementsDeps{
		Pool:   pool,
		Getenv: testEnv,
		Now:    func() time.Time { return testNow },
		Login: func(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, error) {
			return h, nil
		},
		Render: func(w http.ResponseWriter, _ *http.Request, _ *session.Host, data pageData) error {
			if seen != nil {
				*seen = data
			}
			w.WriteHeader(http.StatusOK)
			return nil
		},
	}
}

func get(h http.HandlerFunc, target string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func mkUser(t *testing.T, pool *pgxpool.Pool, name string) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ($1, 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`, name,
	).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func mkApt(t *testing.T, pool *pgxpool.Pool, owner int64, name string) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin,
		 uby_idub, uby_ws_user, uby_ws_password_enc, stay_fee_rate_czk, stay_fee_collect, lock_provider, lock_id, created_at)
		 VALUES ($1, $2, 1, $3, '111111', 'IDUB-' || $3, 'u', 'p', 50, 0, 'ttlock', 'lock-' || $3, '2026-01-01T00:00:00Z')
		 RETURNING id`, owner, name, fmt.Sprintf("stmt-%s-%d", name, owner),
	).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestStatementsNonUltraIsNotFound(t *testing.T) {
	pool := pgtestdb.Open(t)
	owner := mkUser(t, pool, "owner@example.com")
	h := &session.Host{
		Account:          session.Account{ID: owner, Username: "owner@example.com"},
		Workspace:        session.Account{ID: owner, Username: "owner@example.com"},
		WorkspaceBilling: &session.BillingInfo{Loaded: true, Plan: "standard", Status: "active"},
	}
	d := deps(pool, h, nil)
	if rec := get(d.StatementsPageHandler, "/statements"); rec.Code != http.StatusNotFound {
		t.Fatalf("GET /statements status %d, want 404", rec.Code)
	}
	if rec := get(d.StatementsCSVHandler, "/statements/export.csv"); rec.Code != http.StatusNotFound {
		t.Fatalf("GET CSV status %d, want 404", rec.Code)
	}
}

func TestStatementsPageSelectionPG(t *testing.T) {
	pool := pgtestdb.Open(t)
	owner := mkUser(t, pool, "owner@example.com")
	other := mkUser(t, pool, "other@example.com")
	apt := mkApt(t, pool, owner, "A")
	otherApt := mkApt(t, pool, other, "B")
	var seen pageData
	d := deps(pool, ultraHost(owner, "owner@example.com"), &seen)

	if rec := get(d.StatementsPageHandler, "/statements?month=2026-12"); rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if seen.YearMonth != "2026-12" || len(seen.Apartments) != 1 || seen.Stmt.Apartments != 1 || seen.Stmt.DaysInMonth != 31 {
		t.Fatalf("page data %+v", seen)
	}
	if seen.Stmt.ApartmentID != nil || seen.Empty || seen.CSVPath != "/statements/export.csv?month=2026-12" {
		t.Fatalf("page data %+v", seen)
	}

	if rec := get(d.StatementsPageHandler, "/statements?month=2026-12&apartment_id="+strconv.FormatInt(apt, 10)); rec.Code != http.StatusOK {
		t.Fatalf("apartment status %d", rec.Code)
	}
	if seen.Stmt.ApartmentID == nil || *seen.Stmt.ApartmentID != apt || !seen.Apartments[0].Selected {
		t.Fatalf("apartment selection %+v", seen)
	}

	if rec := get(d.StatementsPageHandler, "/statements?apartment_id="+strconv.FormatInt(otherApt, 10)); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign apartment status %d, want 404", rec.Code)
	}
	for _, bad := range []string{"/statements?month=2026-13", "/statements?month=bogus"} {
		if rec := get(d.StatementsPageHandler, bad); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status %d, want 400", bad, rec.Code)
		}
	}
	if rec := get(d.StatementsPageHandler, "/statements"); rec.Code != http.StatusOK || seen.YearMonth != "2026-12" {
		t.Fatalf("default month status %d month %s", rec.Code, seen.YearMonth)
	}
}

func TestStatementsCSVDownloadPG(t *testing.T) {
	pool := pgtestdb.Open(t)
	owner := mkUser(t, pool, "owner@example.com")
	mkApt(t, pool, owner, "A")
	d := deps(pool, ultraHost(owner, "owner@example.com"), nil)

	rec := get(d.StatementsCSVHandler, "/statements/export.csv?month=2026-12")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "text/csv; charset=utf-8" {
		t.Fatalf("content type %q", got)
	}
	if got := rec.Header().Get("Content-Disposition"); got != `attachment; filename="ubyhost-statement-2026-12.csv"` {
		t.Fatalf("content disposition %q", got)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "year_month,2026-12") || !strings.Contains(body, "available_nights,31") {
		t.Fatalf("csv body misses the summary: %s", body)
	}
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimRight(line, "\r")
		if line != "" && strings.ContainsAny(line[:1], "=+-@\t\r") {
			t.Fatalf("formula-like csv line: %q", line)
		}
	}

	if rec := get(d.StatementsCSVHandler, "/statements/export.csv"); !strings.Contains(rec.Header().Get("Content-Disposition"), "ubyhost-statement-2026-12.csv") {
		t.Fatalf("default month disposition %q", rec.Header().Get("Content-Disposition"))
	}
	if rec := get(d.StatementsCSVHandler, "/statements/export.csv?month=2026-00"); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad month CSV status %d, want 400", rec.Code)
	}
}

func TestStatementsCSVNeutralizesFormulas(t *testing.T) {
	out, err := stmt.FormatCSV(stmt.MonthlyStatement{
		YearMonth: "2026-12",
		Channels:  []stmt.ChannelBreakdown{{Channel: `=HYPERLINK("http://x")`, Stays: 1, Nights: 2, SharePercent: 100}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"'=HYPERLINK`) {
		t.Fatalf("formula not neutralized: %s", out)
	}
}

func TestStatementsRealLayoutRenders(t *testing.T) {
	pool := pgtestdb.Open(t)
	owner := mkUser(t, pool, "owner@example.com")
	mkApt(t, pool, owner, "A")
	d := deps(pool, ultraHost(owner, "owner@example.com"), nil)
	d.Render = nil
	rec := get(d.StatementsPageHandler, "/statements?month=2026-12")
	if rec.Code != http.StatusOK {
		t.Fatalf("real render status %d: %s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{"agency-statements", "/statements/export.csv?month=2026-12"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("rendered page misses %q", want)
		}
	}
}

func TestStatementsI18nParity(t *testing.T) {
	raw, err := os.ReadFile("i18n.json")
	if err != nil {
		t.Fatal(err)
	}
	var cat map[string]map[string]string
	if err := json.Unmarshal(raw, &cat); err != nil {
		t.Fatal(err)
	}
	if len(cat["cs"]) == 0 || len(cat["cs"]) != len(cat["en"]) {
		t.Fatalf("cs has %d keys, en has %d", len(cat["cs"]), len(cat["en"]))
	}
	for lang, keys := range cat {
		for k, v := range keys {
			if strings.TrimSpace(v) == "" || strings.ContainsAny(v, "—–") {
				t.Errorf("%s %s: empty or dash", lang, k)
			}
			other := "cs"
			if lang == "cs" {
				other = "en"
			}
			if _, ok := cat[other][k]; !ok {
				t.Errorf("key %s missing in %s", k, other)
			}
		}
	}
	tmpl, err := os.ReadFile("templates/statements.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range tmplKeyRe.FindAllStringSubmatch(string(tmpl), -1) {
		for _, lang := range []string{"cs", "en"} {
			if _, ok := cat[lang][m[1]]; !ok {
				t.Errorf("%s missing in %s", m[1], lang)
			}
		}
	}
}

func TestStatementsDesignInvariants(t *testing.T) {
	tmpl, err := os.ReadFile("templates/statements.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	css, err := os.ReadFile("../../../../static/pms-agency.css")
	if err != nil {
		t.Fatal(err)
	}
	checkDesign(t, "statements.tmpl", string(tmpl))
	checkDesign(t, "pms-agency.css", string(css))
	if n := strings.Count(string(tmpl), "ui-btn-primary"); n > 1 {
		t.Fatalf("statements.tmpl has %d ui-btn-primary", n)
	}
	if !strings.Contains(string(css), "gap: var(--space-4)") {
		t.Fatal("pms-agency.css lacks the 16px control gap")
	}
}

func checkDesign(t *testing.T, name, src string) {
	t.Helper()
	if strings.ContainsAny(src, "—–") {
		t.Errorf("%s: em or en dash", name)
	}
	for _, bad := range []string{"style=", "<style", "rgb(", "hsl(", "var(--acc)", "prefers-color-scheme"} {
		if strings.Contains(src, bad) {
			t.Errorf("%s: contains %q", name, bad)
		}
	}
	if m := rawColorRe.FindString(src); m != "" {
		t.Errorf("%s: raw color %q", name, m)
	}
}
