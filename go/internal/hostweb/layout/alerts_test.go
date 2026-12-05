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

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/calendar"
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

func TestFilterTier1AlertRows(t *testing.T) {
	ridEmpty := int64(101)
	ridFilled := int64(102)
	exp := 2
	progress := map[int64]calendar.AlertProgress{
		ridEmpty:  {Filled: 0, Expected: &exp, Status: "awaiting_guest"},
		ridFilled: {Filled: 1, Expected: &exp, Status: "ready"},
	}
	rows := []alertRow{
		{ID: 1, Kind: "headcount_mismatch", ReservationID: &ridEmpty},
		{ID: 2, Kind: "guest_pin_rotated"},
		{ID: 3, Kind: "ubyport_auth_failed"},
		{ID: 4, Kind: "deadline", ReservationID: &ridEmpty, Stay: &alertStay{AlertStay: calendar.AlertStay{ID: ridEmpty}}},
		{ID: 5, Kind: "deadline", ReservationID: &ridFilled, Stay: &alertStay{AlertStay: calendar.AlertStay{ID: ridFilled}}},
	}
	got := filterTier1AlertRows(rows, progress)
	want := []int64{3, 5} // Tier-2 kinds and empty-stay deadlines drop out; filing auth + filled deadline stay.
	if len(got) != len(want) {
		t.Fatalf("got %d rows, want %d: %+v", len(got), len(want), got)
	}
	for i, id := range want {
		if got[i].ID != id {
			t.Fatalf("idx %d: got id %d want %d", i, got[i].ID, id)
		}
	}
}

func TestTier2AlertsExcludedFromGlobalBanner(t *testing.T) {
	ridEmpty := int64(101)
	ridFilled := int64(102)
	ridParamZero := int64(103)
	ridIncomplete := int64(104)
	exp := 2
	progress := map[int64]calendar.AlertProgress{
		ridEmpty:      {Filled: 0, Expected: &exp, Status: "awaiting_guest"},
		ridFilled:     {Filled: 1, Expected: &exp, Status: "ready"},
		ridIncomplete: {Filled: 0, Incomplete: 1, Expected: &exp, Status: "awaiting_guest"},
	}
	rows := []alertRow{
		{ID: 1, Level: "warning", Kind: "headcount_mismatch", ReservationID: &ridEmpty},
		{ID: 2, Level: "warning", Kind: "guest_incomplete_checkin", ReservationID: &ridEmpty},
		{ID: 3, Level: "info", Kind: "stay_dismissed", ReservationID: &ridEmpty},
		{ID: 4, Level: "warning", Kind: "guest_pin_rotated"},
		{ID: 5, Level: "warning", Kind: "guest_question"},
		{ID: 6, Level: "critical", Kind: "deadline", ReservationID: &ridEmpty, Stay: &alertStay{AlertStay: calendar.AlertStay{ID: ridEmpty, DateFrom: "2026-11-10", DateTo: "2026-11-12"}, Property: "Flat A"}},
		{ID: 7, Level: "critical", Kind: "deadline", ReservationID: &ridParamZero, Params: `{"filled": 0}`},
		// Rule 1: deadline with filled > 0 or incomplete > 0 MUST stay in global banner.
		{ID: 8, Level: "critical", Kind: "deadline", ReservationID: &ridFilled, Stay: &alertStay{AlertStay: calendar.AlertStay{ID: ridFilled, DateFrom: "2026-11-10", DateTo: "2026-11-12"}, Property: "Flat A"}},
		{ID: 10, Level: "critical", Kind: "deadline", ReservationID: &ridIncomplete, Stay: &alertStay{AlertStay: calendar.AlertStay{ID: ridIncomplete, DateFrom: "2026-11-10", DateTo: "2026-11-12"}, Property: "Flat A"}},
		// Tier 1 system/filing alert MUST stay.
		{ID: 9, Level: "critical", Kind: "ubyport_auth_failed", Message: "auth failed"},
	}
	x := alertText{lang: "en", now: time.Date(2026, 11, 13, 9, 0, 0, 0, time.UTC)}
	cards := presentMany(rows, progress, x)
	if len(cards) != 3 {
		t.Fatalf("got %d cards, want 3 (deadline filled>0 + deadline incomplete>0 + ubyport_auth_failed): %+v", len(cards), cards)
	}
	if cards[0].ID != 8 || cards[1].ID != 10 || cards[2].ID != 9 {
		t.Fatalf("unexpected cards: %+v", cards)
	}
}

func TestBuildAlertStackGroupsSameKindAndProperty(t *testing.T) {
	apt7 := int64(7)
	cards := make([]alertCard, 0, 5)
	for i := int64(1); i <= 5; i++ {
		lvl := "warning"
		if i == 3 {
			lvl = "critical"
		}
		cards = append(cards, alertCard{
			ID:          i * 10,
			Level:       lvl,
			Kind:        "feed_error",
			ApartmentID: &apt7,
			Property:    "Loft A",
			Title:       "Calendar sync failed",
		})
	}
	tr := func(k string, kv ...any) string {
		params := map[string]any{}
		for i := 0; i+1 < len(kv); i += 2 {
			if ks, ok := kv[i].(string); ok {
				params[ks] = kv[i+1]
			}
		}
		return Strings.T("en", k, params)
	}
	st := buildAlertStack(cards, 0, "/", "", false, false, tr)
	if !st.Show || len(st.Lines) != 1 || st.Summary {
		t.Fatalf("expected 1 grouped banner line and no summary, got %+v", st)
	}
	got := st.Lines[0]
	if got.Level != "critical" {
		t.Fatalf("expected highest severity critical, got %q", got.Level)
	}
	if got.GroupIDsCSV != "10,20,30,40,50" {
		t.Fatalf("GroupIDsCSV = %q, want 10,20,30,40,50", got.GroupIDsCSV)
	}
	if got.ActionHref != "/apartments/7?view=bookings" {
		t.Fatalf("ActionHref = %q, want /apartments/7?view=bookings", got.ActionHref)
	}
	if !strings.Contains(got.Title, "5") || !strings.Contains(got.Title, "Loft A") {
		t.Fatalf("unexpected grouped title %q", got.Title)
	}
	if !got.Dismiss {
		t.Fatalf("expected grouped feed_error to be dismissible")
	}

	// Non-dismissible kind in group disables group dismiss.
	lockedCards := []alertCard{
		{ID: 1, Level: "warning", Kind: "dates_changed_resign", ApartmentID: &apt7, Property: "Loft A", Title: "Dates changed"},
		{ID: 2, Level: "warning", Kind: "dates_changed_resign", ApartmentID: &apt7, Property: "Loft A", Title: "Dates changed"},
	}
	stLocked := buildAlertStack(lockedCards, 0, "/", "", false, false, tr)
	if len(stLocked.Lines) != 1 || stLocked.Lines[0].Dismiss {
		t.Fatalf("expected dates_changed_resign group to be non-dismissible, got %+v", stLocked)
	}
}

func TestBuildAlertStackCapsInlineCriticalAtTwo(t *testing.T) {
	cards := make([]alertCard, 0, 10)
	for i := int64(1); i <= 10; i++ {
		apt := i
		cards = append(cards, alertCard{
			ID:          i,
			Level:       "critical",
			Kind:        "submission_rejected",
			ApartmentID: &apt,
			Title:       fmt.Sprintf("Submission rejected #%d", i),
		})
	}
	tr := func(k string, kv ...any) string {
		params := map[string]any{}
		for i := 0; i+1 < len(kv); i += 2 {
			if ks, ok := kv[i].(string); ok {
				params[ks] = kv[i+1]
			}
		}
		return Strings.T("en", k, params)
	}
	st := buildAlertStack(cards, 0, "/", "", false, false, tr)
	if !st.Show {
		t.Fatalf("expected stack to show")
	}
	if len(st.Lines) != maxBannerLines {
		t.Fatalf("got %d inline lines, want %d", len(st.Lines), maxBannerLines)
	}
	if !st.Summary || st.SummaryLevel != "critical" {
		t.Fatalf("expected critical summary bubble, got Summary=%v Level=%q", st.Summary, st.SummaryLevel)
	}
	if !strings.Contains(st.SummaryT, "8") {
		t.Fatalf("expected 8 more alerts in summary, got %q", st.SummaryT)
	}

	// Expanded shows all 10 inline without summary.
	expSt := buildAlertStack(cards, 0, "/", "", true, false, tr)
	if len(expSt.Lines) != 10 || expSt.Summary {
		t.Fatalf("expanded: got %d lines, summary=%v, want 10 and false", len(expSt.Lines), expSt.Summary)
	}
}
