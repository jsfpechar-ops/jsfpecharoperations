package onboarding

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestWizardPostMatchesPython: POST /apartments/{id}/setup (brief 1602).
func TestWizardPostMatchesPython(t *testing.T) {
	wizardRunGoldenWith2092(t, "testdata/wizard_golden_post.json")
}

// TestWizardPostB6OrderCalendarAndPoliceWait verifies calendar skip and police
// wait (including bad hours 400 and 2092 24h cap) when guest_link is already
// done under the B6 step order (property -> guest_link -> calendar -> police).
func TestWizardPostB6OrderCalendarAndPoliceWait(t *testing.T) {
	g := wizardLoadGolden(t, "testdata/wizard_golden_post.json")
	pool := testPool(t)
	wizardGoldenSeed(t, pool, g)
	mustExec(t, pool, `UPDATE settings SET value = '{"celebrated": false, "finished": false, "hidden": false, "legacy": false, "steps": {"guest_link": "done"}, "tested": false}' WHERE key = 'property_setup:14'`)
	mustExec(t, pool, `UPDATE settings SET value = '{"celebrated": false, "finished": false, "hidden": false, "legacy": false, "steps": {"calendar": "skipped", "guest_link": "done"}, "tested": false}' WHERE key = 'property_setup:23'`)

	mux := http.NewServeMux()
	RegisterWizard(mux, func(_ string, h http.HandlerFunc) http.Handler { return h }, pool, wizardGoldenEnv(g),
		func() time.Time { return wizardGoldenNow })
	user := int64(1)

	// Calendar skip on apt 14 -> redirects to /apartments/14/setup/police.
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, wizardGoldenRequest(t, g, wizardGoldenCase{
		Name: "b6_calendar_skip", Method: http.MethodPost, Path: "/apartments/14/setup", User: &user, CSRF: true,
		Form: map[string]string{"step": "calendar", "action": "skip"},
	}))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/apartments/14/setup/police" {
		t.Fatalf("b6_calendar_skip: status %d loc %q", rec.Code, rec.Header().Get("Location"))
	}

	// Police wait with bad hours (0) on apt 23 -> 400 with 1 to 24 message.
	recBad := httptest.NewRecorder()
	mux.ServeHTTP(recBad, wizardGoldenRequest(t, g, wizardGoldenCase{
		Name: "b6_police_wait_bad_hours", Method: http.MethodPost, Path: "/apartments/23/setup", User: &user, CSRF: true,
		Form: map[string]string{
			"step": "police", "setup_step": "police", "action": "wait",
			"automation_mode": "scheduled", "submit_after_hours": "0",
			"internal_name": "My", "legal_entity_id": "31",
		},
	}))
	if recBad.Code != http.StatusBadRequest || !strings.Contains(recBad.Body.String(), "from 1 to 24") {
		t.Fatalf("b6_police_wait_bad_hours: status %d", recBad.Code)
	}

	// Police wait with valid timing on apt 23 -> caps 48h to 24h (2092) and finishes to /setup/done.
	recWait := httptest.NewRecorder()
	mux.ServeHTTP(recWait, wizardGoldenRequest(t, g, wizardGoldenCase{
		Name: "b6_police_wait_timing", Method: http.MethodPost, Path: "/apartments/23/setup", User: &user, CSRF: true,
		Form: map[string]string{
			"step": "police", "setup_step": "police", "action": "wait",
			"automation_mode": "immediate", "submit_after_hours": "48",
			"internal_name": "My", "legal_entity_id": "31",
		},
	}))
	if recWait.Code != http.StatusSeeOther || !strings.HasPrefix(recWait.Header().Get("Location"), "/apartments/23/setup/done") {
		t.Fatalf("b6_police_wait_timing: status %d loc %q", recWait.Code, recWait.Header().Get("Location"))
	}
	var hours int
	if err := pool.QueryRow(context.Background(), `SELECT submit_after_hours FROM apartment WHERE id = 23`).Scan(&hours); err != nil {
		t.Fatal(err)
	}
	if hours != 24 {
		t.Fatalf("apt 23 submit_after_hours = %d, want 24", hours)
	}
}
