package guest

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/apartmententrycode"
)

func TestAccessBlockTemplateOrder(t *testing.T) {
	view := stayView{
		Page: Page{Lang: "en"},
		AccessBlock: &stayAccessBlock{
			ShowTitle: true,
			Lines: []stayAccessLine{
				{Label: "Gate", Code: "1111", Instructions: "Press the call button"},
				{Label: "Building entrance", Code: "2222"},
				{Label: "Your door code", Instructions: "Lock is on the left", Door: &doorCodeCard{State: "issued", PIN: "4815", Checkin: "14:00", Checkout: "10:00"}},
				{Label: "Garage", Code: "3333"},
			},
		},
		HasExpected: true, Expected: 1, Filled: 1, HasRemaining: true, Remaining: 0, Confirmed: true,
		StayFrom: "2026-06-01", StayTo: "2026-06-05",
	}
	var buf bytes.Buffer
	if err := staySet.ExecuteTemplate(&buf, "guest.base", view); err != nil {
		t.Fatal(err)
	}
	html := buf.String()
	if !strings.Contains(html, "How to get in") {
		t.Fatal("missing section title")
	}
	gate := strings.Index(html, "Gate")
	building := strings.Index(html, "Building entrance")
	door := strings.Index(html, "4815")
	garage := strings.Index(html, "Garage")
	if gate < 0 || building < 0 || door < 0 || garage < 0 || !(gate < building && building < door && door < garage) {
		t.Fatalf("order wrong: gate=%d building=%d door=%d garage=%d", gate, building, door, garage)
	}
	if !strings.Contains(html, `id="door-code"`) {
		t.Fatal("door-code id")
	}
	if !strings.Contains(html, "Press the call button") || !strings.Contains(html, "Lock is on the left") {
		t.Fatal("host instructions should render on entry and door lines")
	}
}

func TestGuideBlockExternalOnly(t *testing.T) {
	view := stayView{
		Page:        Page{Lang: "en"},
		Base:        "/l/tok/1",
		GuideBlock:  &stayGuideBlock{ExternalURL: "https://www.notion.so/page", ExternalHost: "www.notion.so"},
		StayFrom:    "2026-06-01",
		StayTo:      "2026-06-05",
		HasExpected: true, Expected: 1, Filled: 1, HasRemaining: true, Remaining: 0, Confirmed: true,
	}
	var buf bytes.Buffer
	if err := staySet.ExecuteTemplate(&buf, "guest.base", view); err != nil {
		t.Fatal(err)
	}
	html := buf.String()
	if !strings.Contains(html, "www.notion.so") || !strings.Contains(html, `rel="noopener noreferrer"`) {
		t.Fatal("external guide host/link", html)
	}
	if strings.Contains(html, "/guide") {
		t.Fatal("unexpected internal guide")
	}
}

func TestBuildStayAccessDegradesOnEntryLoadError(t *testing.T) {
	// Template: door still shows via AccessBlock when no entry rows but Door set on line.
	door := &doorCodeCard{State: "issued", PIN: "4815", Checkin: "14:00", Checkout: "10:00"}
	block := &stayAccessBlock{
		ShowTitle: true,
		Lines:     []stayAccessLine{{Label: "Your door code", Door: door}},
	}
	view := stayView{
		Page:        Page{Lang: "en"},
		AccessBlock: block,
		DoorCode:    door,
		StayFrom:    "2026-06-01", StayTo: "2026-06-05",
		HasExpected: true, Expected: 1, Filled: 1, HasRemaining: true, Remaining: 0, Confirmed: true,
	}
	var buf bytes.Buffer
	if err := staySet.ExecuteTemplate(&buf, "guest.base", view); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "4815") {
		t.Fatal("door pin missing on degrade path")
	}
}

func TestExternalGuideHostRejectsBadURL(t *testing.T) {
	cases := []string{
		"http://evil.test/",
		"https://user:pass@host.test/",
		"https://host.test:8443/",
		"https://127.0.0.1/",
	}
	for _, raw := range cases {
		if u, h := apartmententrycode.ExternalGuideHost(raw); u != "" || h != "" {
			t.Fatalf("%q: got %q %q", raw, u, h)
		}
	}
}

func TestStayHasActiveLock(t *testing.T) {
	cases := []struct {
		name         string
		lockProvider string
		lockID       string
		want         bool
	}{
		{name: "disabled empty provider with retained lock_id", lockProvider: "", lockID: "lock-1", want: false},
		{name: "disabled whitespace provider with retained lock_id", lockProvider: "   ", lockID: "lock-1", want: false},
		{name: "unknown provider with lock_id", lockProvider: "other", lockID: "lock-1", want: false},
		{name: "ttlock without lock_id", lockProvider: "ttlock", lockID: "", want: false},
		{name: "ttlock with whitespace lock_id", lockProvider: "ttlock", lockID: "   ", want: false},
		{name: "ttlock with lock_id", lockProvider: "ttlock", lockID: "lock-1", want: true},
		{name: "ttlock with surrounding whitespace", lockProvider: " ttlock ", lockID: " lock-1 ", want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := stayHasActiveLock(tc.lockProvider, tc.lockID); got != tc.want {
				t.Fatalf("stayHasActiveLock(%q, %q) = %v, want %v", tc.lockProvider, tc.lockID, got, tc.want)
			}
		})
	}
}

func TestLoadEntryCodesStayRequiresTTLockProvider(t *testing.T) {
	pool := testPool(t)
	if pool == nil {
		t.Skip("UBYHOST_TEST_DATABASE_URL")
	}
	defer pool.Close()
	ctx := context.Background()
	var schemaOK int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = 'public' AND table_name = 'apartment'`).Scan(&schemaOK); err != nil || schemaOK == 0 {
		t.Skip("needs migrated Postgres schema")
	}
	now := time.Date(2026, 6, 2, 12, 0, 0, 0, time.UTC)
	stamp := isoNow(now)
	ensureClaimTestOwner(t, pool, stamp)
	const aptID int64 = 172199
	mustExec(t, pool, `INSERT INTO apartment (id, owner_user_id, internal_name, permalink_token, active, created_at, lock_provider, lock_id)
		VALUES ($1, 1, 'LockTest', 'locktesttok', 1, $2, NULL, 'lock-1')
		ON CONFLICT (id) DO UPDATE SET lock_provider = NULL, lock_id = 'lock-1'`, aptID, stamp)
	deps := stayClaimDeps{
		pool: pool,
		now:  func() time.Time { return now },
		getenv: func(k string) string {
			if k == "UBYHOST_SECRET_KEY" {
				return "stay-access-test-secret-0123456789abcdef"
			}
			return ""
		},
	}

	_, hasLock, _, _, err := deps.loadEntryCodesStay(ctx, aptID, "2026-06-01", "2026-06-05")
	if err != nil {
		t.Fatalf("loadEntryCodesStay disabled: %v", err)
	}
	if hasLock {
		t.Fatal("disabled door codes with retained lock_id should return hasLock=false")
	}

	mustExec(t, pool, `UPDATE apartment SET lock_provider = 'ttlock', lock_id = 'lock-1' WHERE id = $1`, aptID)
	_, hasLock, _, _, err = deps.loadEntryCodesStay(ctx, aptID, "2026-06-01", "2026-06-05")
	if err != nil {
		t.Fatalf("loadEntryCodesStay enabled: %v", err)
	}
	if !hasLock {
		t.Fatal("ttlock with lock_id should return hasLock=true")
	}
}
