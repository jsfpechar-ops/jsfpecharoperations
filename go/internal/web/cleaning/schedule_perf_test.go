package cleaning

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type queryCounter struct {
	queries atomic.Int64
	begins  atomic.Int64
}

func (c *queryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	c.queries.Add(1)
	if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(data.SQL)), "BEGIN") {
		c.begins.Add(1)
	}
	return ctx
}

func (c *queryCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (c *queryCounter) reset() {
	c.queries.Store(0)
	c.begins.Store(0)
}

func tracedPool(t *testing.T, base *pgxpool.Pool) (*pgxpool.Pool, *queryCounter) {
	t.Helper()
	counter := &queryCounter{}
	cfg := base.Config().Copy()
	cfg.ConnConfig.Tracer = counter
	p, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p, counter
}

// TestReconcileAndScheduleBatched verifies that reconcile runs in a single
// set-based transaction and buildSchedule executes a bounded constant number of
// batched SQL queries regardless of property or reservation count.
func TestReconcileAndScheduleBatched(t *testing.T) {
	g := loadGolden(t)
	basePool := testPool(t)
	goldenSeed(t, basePool, g)
	pool, counter := tracedPool(t, basePool)
	ctx := context.Background()
	getenv := goldenEnv(g)

	// Add 10 more properties and 120 active reservations (plus 60 historical
	// stays from two years earlier) for owner 1.
	const stampVal = "2026-01-01T00:00:00+00:00"
	for i := 0; i < 10; i++ {
		aptID := int64(300 + i)
		if _, err := basePool.Exec(ctx,
			`INSERT INTO apartment (id, owner_user_id, internal_name, city_en, uby_name, permalink_token, created_at, checkin_hour, checkout_hour, active)
			 VALUES ($1, 1, $2, 'Brno', 'UBY', $3, $4, 15, 10, 1)`,
			aptID, fmt.Sprintf("Prop-%02d", i), fmt.Sprintf("tok%d", aptID), stampVal); err != nil {
			t.Fatal(err)
		}
		for j := 0; j < 12; j++ {
			resID := int64(10000 + i*100 + j)
			from := time.Date(2026, 5, 1+j*2, 0, 0, 0, 0, time.UTC)
			to := from.AddDate(0, 0, 2)
			if _, err := basePool.Exec(ctx,
				`INSERT INTO reservation (id, apartment_id, uid, date_from, date_to, summary, status, source, declared_guests, created_at, updated_at)
				 VALUES ($1, $2, $3, $4, $5, 'Stay', 'active', 'host', 1, $6, $6)`,
				resID, aptID, fmt.Sprintf("u-%d", resID), iso(from), iso(to), stampVal); err != nil {
				t.Fatal(err)
			}
		}
		for j := 0; j < 6; j++ {
			resID := int64(20000 + i*100 + j)
			from := time.Date(2024, 1, 1+j*3, 0, 0, 0, 0, time.UTC)
			to := from.AddDate(0, 0, 2)
			if _, err := basePool.Exec(ctx,
				`INSERT INTO reservation (id, apartment_id, uid, date_from, date_to, summary, status, source, declared_guests, created_at, updated_at)
				 VALUES ($1, $2, $3, $4, $5, 'Old stay', 'active', 'host', 1, $6, $6)`,
				resID, aptID, fmt.Sprintf("u-%d", resID), iso(from), iso(to), stampVal); err != nil {
				t.Fatal(err)
			}
		}
	}

	// First reconcile inserts all 120 missing events in a single transaction and
	// preserves deterministic reservation id ordering.
	counter.reset()
	if err := reconcile(ctx, pool, i64(1), goldenNow); err != nil {
		t.Fatalf("first reconcile: %v", err)
	}
	if got := counter.begins.Load(); got != 1 {
		t.Errorf("first reconcile opened %d transactions, want 1", got)
	}
	if got := counter.queries.Load(); got > 5 {
		t.Errorf("first reconcile executed %d SQL commands, want <= 5", got)
	}

	// Verify deterministic id assignment order matches reservation id order.
	rows, err := basePool.Query(ctx,
		`SELECT id, source_reservation_id FROM cleaning_event WHERE source_reservation_id >= 10000 AND source_reservation_id < 20000 ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var prevRes int64
	var inserted int
	for rows.Next() {
		var eid, rid int64
		if err := rows.Scan(&eid, &rid); err != nil {
			t.Fatal(err)
		}
		if rid <= prevRes {
			t.Fatalf("cleaning_event ids not in source_reservation_id order: %d after %d", rid, prevRes)
		}
		prevRes = rid
		inserted++
	}
	rows.Close()
	if inserted != 120 {
		t.Fatalf("inserted %d events, want 120", inserted)
	}

	// Steady-state buildSchedule across 13 active properties & 180+ stays must
	// execute only a constant number of batched queries (no N+1).
	counter.reset()
	first := time.Date(2026, 5, 10, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 0, 30)
	sch, err := buildSchedule(ctx, pool, getenv, i64(1), first, last, nil, goldenNow)
	if err != nil {
		t.Fatalf("buildSchedule: %v", err)
	}
	if len(sch.Cleanings) == 0 || len(sch.Events) == 0 {
		t.Fatalf("expected non-empty schedule, got %d cleanings / %d events", len(sch.Cleanings), len(sch.Events))
	}
	if got := counter.begins.Load(); got != 1 {
		t.Errorf("buildSchedule opened %d transactions, want 1", got)
	}
	// Expected: properties (1) + reconcile (begin + 3 + commit = 5) +
	// loadEventsBatch (1) + loadCodesBatch (1) + loadStaysBatch (1) = 9.
	if got := counter.queries.Load(); got > 10 {
		t.Errorf("buildSchedule across 13 properties executed %d SQL commands, want <= 10 (N+1 regression)", got)
	}
}

// TestScheduleOverriddenOldSourceStay verifies that an automatic cleaning
// overridden far forward still finds its pre-window source stay, next arrival,
// and any stay overlapping that source checkout date.
func TestScheduleOverriddenOldSourceStay(t *testing.T) {
	g := loadGolden(t)
	pool := testPool(t)
	goldenSeed(t, pool, g)
	ctx := context.Background()
	const stampVal = "2026-01-01T00:00:00+00:00"

	// Three historical stays on apartment 11 long before the May window:
	// 3001: source stay ending 2026-01-15
	// 3002: overlapping stay 2026-01-12..2026-01-18 (overlaps 2026-01-15)
	// 3003: next arrival 2026-01-20..2026-01-25
	for _, s := range []struct {
		id       int64
		from, to string
	}{
		{3001, "2026-01-10", "2026-01-15"},
		{3002, "2026-01-12", "2026-01-18"},
		{3003, "2026-01-20", "2026-01-25"},
	} {
		if _, err := pool.Exec(ctx,
			`INSERT INTO reservation (id, apartment_id, uid, date_from, date_to, summary, status, source, declared_guests, created_at, updated_at)
			 VALUES ($1, 11, $2, $3, $4, 'Old', 'active', 'host', 1, $5, $5)`,
			s.id, fmt.Sprintf("old-%d", s.id), s.from, s.to, stampVal); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO cleaning_event (id, apartment_id, source_reservation_id, source_date, scheduled_date, overridden, state, revision, created_at, updated_at)
		 VALUES (9001, 11, 3001, '2026-01-15', '2026-05-18', 1, 'scheduled', 2, $1, $1)`,
		stampVal); err != nil {
		t.Fatal(err)
	}

	first := time.Date(2026, 5, 10, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 0, 30)
	sch, err := buildSchedule(ctx, pool, goldenEnv(g), i64(1), first, last, []int64{11}, goldenNow)
	if err != nil {
		t.Fatalf("buildSchedule: %v", err)
	}
	var found *cleaningItem
	for _, c := range sch.Cleanings {
		if c.EventID == 9001 {
			found = c
			break
		}
	}
	if found == nil {
		t.Fatalf("overridden cleaning 9001 missing from schedule")
	}
	if found.Origin != "automatic" || str(found.Checkout) != "2026-01-15" || str(found.NextArrival) != "2026-01-20" || !found.Conflict {
		t.Errorf("cleaning 9001 = origin:%q checkout:%q next:%q conflict:%v, want automatic/2026-01-15/2026-01-20/true",
			found.Origin, str(found.Checkout), str(found.NextArrival), found.Conflict)
	}
	// Historical stays themselves must not appear as booking bars in May.
	for _, ev := range sch.Events {
		if b, ok := ev.(*booking); ok && b.End < "2026-05-10" {
			t.Errorf("historical booking leaked into May events: %+v", b)
		}
	}
}

// TestCalInitialScriptEscapesScriptTag verifies that user text containing
// "</script>" cannot break out of the embedded data-cal-initial JSON block.
func TestCalInitialScriptEscapesScriptTag(t *testing.T) {
	e := newHostEnv(t)
	e.exec(`UPDATE cleaning_property SET instructions = '</script><script>alert(1)</script>' WHERE apartment_id = 11`)
	rec := e.get(i64(1), "/cleaning", "")
	if rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
	body := rec.Body.String()
	re := regexp.MustCompile(`<script type="application/json" data-cal-initial>(.*?)</script>`)
	m := re.FindStringSubmatch(body)
	if len(m) != 2 {
		t.Fatalf("missing data-cal-initial script")
	}
	if strings.Contains(m[1], "</script>") {
		t.Fatalf("unescaped </script> inside data-cal-initial")
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(m[1]), &parsed); err != nil {
		t.Fatalf("invalid JSON after escaping: %v", err)
	}
	found := false
	for _, raw := range parsed["cleanings"].([]any) {
		c := raw.(map[string]any)
		if c["instructions"] == "</script><script>alert(1)</script>" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("round-tripped instructions missing from parsed data-cal-initial")
	}
}

// TestReconcileStateTransitions verifies set-based reconcile preserves every
// state-transition rule: overridden date preservation, source_cancelled and
// restore, dismissed staying dismissed, and zero-op idempotency.
func TestReconcileStateTransitions(t *testing.T) {
	g := loadGolden(t)
	pool := testPool(t)
	goldenSeed(t, pool, g)
	ctx := context.Background()

	// Initial reconcile: 502 (non-overridden, stale source_date 2026-05-15 -> 2026-05-16)
	// updates scheduled_date and bumps revision; 506 (cancelled stay 106) becomes source_cancelled.
	if err := reconcile(ctx, pool, i64(1), goldenNow); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	checkEvent := func(id int64, wantSource, wantSched, wantState string, wantRev int64) {
		t.Helper()
		var src, sched, state string
		var rev int64
		if err := pool.QueryRow(ctx,
			`SELECT COALESCE(source_date,''), scheduled_date, state, revision FROM cleaning_event WHERE id = $1`, id,
		).Scan(&src, &sched, &state, &rev); err != nil {
			t.Fatalf("event %d: %v", id, err)
		}
		if src != wantSource || sched != wantSched || state != wantState || rev != wantRev {
			t.Errorf("event %d = (%q,%q,%q,rev=%d), want (%q,%q,%q,rev=%d)",
				id, src, sched, state, rev, wantSource, wantSched, wantState, wantRev)
		}
	}
	checkEvent(502, "2026-05-16", "2026-05-16", "scheduled", 3)
	checkEvent(506, "2026-05-22", "2026-05-22", "source_cancelled", 2)

	// Re-running reconcile with no changes must be a complete no-op (no revision bumps).
	if err := reconcile(ctx, pool, i64(1), goldenNow); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	checkEvent(502, "2026-05-16", "2026-05-16", "scheduled", 3)
	checkEvent(506, "2026-05-22", "2026-05-22", "source_cancelled", 2)

	// Overridden event 511 (source 105, scheduled 2026-05-14): changing stay 105's
	// date_to updates source_date and revision, but preserves scheduled_date.
	if _, err := pool.Exec(ctx, `UPDATE reservation SET date_to = '2026-05-15' WHERE id = 105`); err != nil {
		t.Fatal(err)
	}
	// Restore cancelled stay 106 -> 506 returns to scheduled.
	if _, err := pool.Exec(ctx, `UPDATE reservation SET status = 'active' WHERE id = 106`); err != nil {
		t.Fatal(err)
	}
	// Dismiss event 501, cancel its stay 101, reconcile, then restore 101 -> stays dismissed.
	if _, err := pool.Exec(ctx, `UPDATE cleaning_event SET state = 'dismissed' WHERE id = 501`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE reservation SET status = 'cancelled' WHERE id = 101`); err != nil {
		t.Fatal(err)
	}
	if err := reconcile(ctx, pool, i64(1), goldenNow); err != nil {
		t.Fatalf("reconcile 3: %v", err)
	}
	checkEvent(511, "2026-05-15", "2026-05-14", "scheduled", 2)
	checkEvent(506, "2026-05-22", "2026-05-22", "scheduled", 3)
	checkEvent(501, "2026-05-10", "2026-05-10", "dismissed", 1)

	if _, err := pool.Exec(ctx, `UPDATE reservation SET status = 'active' WHERE id = 101`); err != nil {
		t.Fatal(err)
	}
	if err := reconcile(ctx, pool, i64(1), goldenNow); err != nil {
		t.Fatalf("reconcile 4: %v", err)
	}
	checkEvent(501, "2026-05-10", "2026-05-10", "dismissed", 1)
}
