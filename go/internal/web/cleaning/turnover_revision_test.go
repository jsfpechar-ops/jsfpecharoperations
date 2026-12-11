package cleaning

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func copyFor(lang string) map[string]string {
	out := map[string]string{}
	for key := range turnoverCopy["en"] {
		out[key] = turnoverText(lang, key)
	}
	return out
}

func TestParseTurnoverRevisionRefusesMissingAndMalformed(t *testing.T) {
	for _, raw := range []string{"", "abc", "-1", "1.5"} {
		if _, ok := parseTurnoverRevision(raw); ok {
			t.Errorf("parseTurnoverRevision(%q) accepted", raw)
		}
	}
	if n, ok := parseTurnoverRevision("7"); !ok || n != 7 {
		t.Errorf("parseTurnoverRevision(7) = %d, %v", n, ok)
	}
}

func TestCleanerCardCarriesRevisionOnEveryTapForm(t *testing.T) {
	pg := cardPage{Lang: "cs", Token: "tok", T: copyFor("cs"), Rows: []cardRow{{
		EventID: 5, Property: "Alfa", Date: "10.05.", Action: "/a", CanStart: true, CanReady: true, Revision: 7,
	}}}
	body, err := renderCard(pg)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(body, `name="revision" value="7"`); n != 3 {
		t.Errorf("revision inputs = %d, want 3", n)
	}
	for _, want := range []string{`href="?lang=en"`, `href="?lang=cs"`, `href="/cleaning/shared/tok/schedule?lang=cs"`} {
		if !strings.Contains(body, want) {
			t.Errorf("card missing %s", want)
		}
	}
}

func TestScheduleViewIsReadOnlyWithLanguageSwitch(t *testing.T) {
	pg := schedulePage{Lang: "en", Token: "tok", T: copyFor("en"), Rows: []scheduleRow{{
		Property: "Alfa", Date: "10 May", Window: "10:00 – 15:00", Code: "4711",
	}}}
	body, err := renderSchedule(pg)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"<h1>Cleaning schedule</h1>", "Read-only · next 30 days", `href="?lang=cs"`,
		`href="/cleaning/shared/tok?lang=en"`, "Alfa · 10 May", "4711",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("schedule missing %q", want)
		}
	}
	if strings.Contains(body, "<form") {
		t.Error("schedule view must not render action forms")
	}
}

func TestSetTurnoverIfRevisionRejectsStaleRevision(t *testing.T) {
	pool, getenv, ids, eventID := turnoverFixture(t)
	ctx := context.Background()
	var current int64
	if err := pool.QueryRow(ctx, `SELECT revision FROM cleaning_event WHERE id = $1`, eventID).Scan(&current); err != nil {
		t.Fatal(err)
	}
	before, err := TurnoverStates(ctx, pool, []int64{eventID})
	if err != nil {
		t.Fatal(err)
	}
	if _, found, err := SetTurnoverIfRevision(ctx, pool, getenv, ids, eventID, "start", "", current-1, goldenNow); !errors.Is(err, errTurnoverStale) || !found {
		t.Fatalf("stale tap: found %v err %v", found, err)
	}
	after, err := TurnoverStates(ctx, pool, []int64{eventID})
	if err != nil {
		t.Fatal(err)
	}
	if before[eventID] != after[eventID] {
		t.Fatalf("stale tap changed state %q -> %q", before[eventID], after[eventID])
	}
	if state, found, err := SetTurnoverIfRevision(ctx, pool, getenv, ids, eventID, "start", "", current, goldenNow); err != nil || !found || state != TurnoverInProgress {
		t.Fatalf("current-revision tap: state %q found %v err %v", state, found, err)
	}
}

func TestResetMovedTurnoverClearsProgressAndNote(t *testing.T) {
	pool, getenv, ids, eventID := turnoverFixture(t)
	ctx := context.Background()
	var current int64
	if err := pool.QueryRow(ctx, `SELECT revision FROM cleaning_event WHERE id = $1`, eventID).Scan(&current); err != nil {
		t.Fatal(err)
	}
	if _, _, err := SetTurnoverIfRevision(ctx, pool, getenv, ids, eventID, "issue", "Lamp", current, goldenNow); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, resetMovedTurnoverSQL, eventID, stamp(goldenNow)); err != nil {
		t.Fatal(err)
	}
	var state string
	var note *string
	if err := pool.QueryRow(ctx, `SELECT state, issue_note_enc FROM cleaner_turnover_state WHERE cleaning_event_id = $1`, eventID).Scan(&state, &note); err != nil {
		t.Fatal(err)
	}
	if state != TurnoverScheduled || note != nil {
		t.Fatalf("after reset: state %q note set %v", state, note != nil)
	}
}
