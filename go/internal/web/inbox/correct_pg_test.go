package inbox

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/team"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/cleaning"
)

func TestLeonPolicyUpsertInheritanceAndClaimAutoReplyPG(t *testing.T) {
	pool := inboxTestPool(t)
	ctx := context.Background()
	store := &PGStore{Pool: pool}

	var ownerID, apt1, apt2 int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('leon-policy-owner@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	for i, dst := range []*int64{&apt1, &apt2} {
		if err := pool.QueryRow(ctx,
			`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
			 VALUES ($1, $2, 1, $3, '123456', '2026-01-01T00:00:00Z') RETURNING id`,
			ownerID, "Flat "+strconv.Itoa(i+1), "lp-tok-"+strconv.Itoa(i+1),
		).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}

	// Legacy fallback before any leon_autonomy_policy row exists.
	if _, err := pool.Exec(ctx,
		`INSERT INTO workspace_leon_settings (owner_user_id, tone, czech_addressing, auto_reply_level, updated_at)
		 VALUES ($1, 'friendly', 'vykani', 2, '2026-12-09T09:00:00Z')`, ownerID,
	); err != nil {
		t.Fatal(err)
	}
	legacyPol, err := store.GetLeonPolicy(ctx, ownerID, &apt1)
	if err != nil || !legacyPol.Autopilot {
		t.Fatalf("legacy fallback = %+v err=%v, want autopilot=true", legacyPol, err)
	}

	// Workspace policy upsert (twice to prove ON CONFLICT idempotency).
	wsPol := ai.DefaultLeonAutonomyPolicy()
	wsPol.Autopilot = true
	wsPol = wsPol.WithTopic(ai.LeonTopicHouseRules, ai.LeonSuggest)
	if err := store.SaveLeonPolicy(ctx, ownerID, nil, wsPol, "2026-12-09T10:00:00Z"); err != nil {
		t.Fatalf("save workspace policy 1: %v", err)
	}
	wsPol.Confidence = "balanced"
	if err := store.SaveLeonPolicy(ctx, ownerID, nil, wsPol, "2026-12-09T10:05:00Z"); err != nil {
		t.Fatalf("save workspace policy 2: %v", err)
	}
	gotWS, err := store.GetLeonPolicy(ctx, ownerID, &apt2)
	if err != nil || !gotWS.Autopilot || gotWS.Confidence != "balanced" || gotWS.Setting(ai.LeonTopicHouseRules) != ai.LeonSuggest {
		t.Fatalf("workspace inheritance for apt2 = %+v err=%v", gotWS, err)
	}

	// Per-flat override disables Autopilot for apt1 while apt2 inherits Autopilot.
	flatPol := ai.DefaultLeonAutonomyPolicy()
	flatPol.Autopilot = false
	if err := store.SaveLeonPolicy(ctx, ownerID, &apt1, flatPol, "2026-12-09T10:10:00Z"); err != nil {
		t.Fatalf("save flat policy 1: %v", err)
	}
	flatPol.QuietStart = "23:00"
	if err := store.SaveLeonPolicy(ctx, ownerID, &apt1, flatPol, "2026-12-09T10:15:00Z"); err != nil {
		t.Fatalf("save flat policy 2: %v", err)
	}
	gotApt1, err := store.GetLeonPolicy(ctx, ownerID, &apt1)
	if err != nil || gotApt1.Autopilot || gotApt1.QuietStart != "23:00" {
		t.Fatalf("flat override for apt1 = %+v err=%v", gotApt1, err)
	}

	// ClaimAutoReplyForSend must fail closed on apt1 (Suggest) and succeed on apt2 (Autopilot).
	seedThread := func(apt int64, extID string) (threadID, guestMsgID, draftID int64) {
		if err := pool.QueryRow(ctx,
			`INSERT INTO inbox_thread (owner_user_id, apartment_id, provider, external_thread_id, channel_name, guest_display_name, last_message_at, created_at, updated_at)
			 VALUES ($1, $2, 'channex', $3, 'Airbnb', 'Guest', '2026-12-09T10:00:00Z', '2026-12-09T10:00:00Z', '2026-12-09T10:00:00Z') RETURNING id`,
			ownerID, apt, extID,
		).Scan(&threadID); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx,
			`INSERT INTO inbox_message (thread_id, owner_user_id, external_message_id, sender, body, state, created_at, sent_at)
			 VALUES ($1, $2, 'g-1', 'guest', 'What is the Wi-Fi?', 'sent', '2026-12-09T10:01:00Z', '2026-12-09T10:01:00Z') RETURNING id`,
			threadID, ownerID,
		).Scan(&guestMsgID); err != nil {
			t.Fatal(err)
		}
		draftID, err := store.InsertDraft(ctx, ownerID, threadID, "The Wi-Fi is UbyGuest.", "answer", `["c1"]`, "2026-12-09T10:02:00Z")
		if err != nil {
			t.Fatal(err)
		}
		return threadID, guestMsgID, draftID
	}

	thr1, g1, d1 := seedThread(apt1, "thr-apt1")
	if won, err := store.ClaimAutoReplyForSend(ctx, ownerID, thr1, d1, g1, AutoReplyGuard{ApartmentID: &apt1, Confidence: "strict"}, "2026-12-09T10:03:00Z"); err != nil || won {
		t.Fatalf("ClaimAutoReplyForSend on Suggest flat apt1 = (%v, %v), want (false, nil)", won, err)
	}
	thr2, g2, d2 := seedThread(apt2, "thr-apt2")
	if won, err := store.ClaimAutoReplyForSend(ctx, ownerID, thr2, d2, g2, AutoReplyGuard{ApartmentID: &apt2, Confidence: "balanced"}, "2026-12-09T10:03:00Z"); err != nil || !won {
		t.Fatalf("ClaimAutoReplyForSend on Autopilot flat apt2 = (%v, %v), want (true, nil)", won, err)
	}
}

func TestInboxCorrectHandlerRuntimePG(t *testing.T) {
	pool := inboxTestPool(t)
	ctx := context.Background()
	store := &PGStore{Pool: pool}

	var ownerID, otherID, aptID, threadID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('correct-owner@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('correct-other@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&otherID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Karlin Studio', 1, 'corr-tok', '123456', '2026-01-01T00:00:00Z') RETURNING id`,
		ownerID,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO inbox_thread (owner_user_id, apartment_id, provider, external_thread_id, channel_name, guest_display_name, last_message_at, created_at, updated_at)
		 VALUES ($1, $2, 'channex', 'thr-corr-1', 'Airbnb', 'Anna', '2026-12-09T10:00:00Z', '2026-12-09T10:00:00Z', '2026-12-09T10:00:00Z') RETURNING id`,
		ownerID, aptID,
	).Scan(&threadID); err != nil {
		t.Fatal(err)
	}

	post := func(d InboxDeps, tid int64, form url.Values) *httptest.ResponseRecorder {
		mux := http.NewServeMux()
		mux.Handle("POST /inbox/{id}/correct", InboxCorrectHandler(d))
		req := httptest.NewRequest(http.MethodPost, "/inbox/"+strconv.FormatInt(tid, 10)+"/correct", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	ownerDeps := pgUltraDeps(pool, ownerID, nil, nil)

	// 1. action=guide saves a Guide card and writes a PII-free leon_correction_log row.
	rec := post(ownerDeps, threadID, url.Values{
		"_csrf":       {"ok"},
		"guide_topic": {"wifi"},
		"correction":  {"Wi-Fi name is KarlinGuest5G."},
		"action":      {"guide"},
	})
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "notice=corrected") {
		t.Fatalf("action=guide: code=%d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
	var cardSteps string
	if err := pool.QueryRow(ctx, `SELECT steps FROM guide_item WHERE owner_user_id = $1 AND apartment_id = $2 AND topic = 'wifi'`, ownerID, aptID).Scan(&cardSteps); err != nil {
		t.Fatalf("saved guide card missing: %v", err)
	}
	if cardSteps != "Wi-Fi name is KarlinGuest5G." {
		t.Fatalf("cardSteps = %q", cardSteps)
	}

	// 2. action=suggest works as 1-tap even without correction text and downgrades wifi_checkin to suggest.
	wsPol := ai.DefaultLeonAutonomyPolicy()
	wsPol.Autopilot = true
	if err := store.SaveLeonPolicy(ctx, ownerID, nil, wsPol, "2026-12-09T10:00:00Z"); err != nil {
		t.Fatal(err)
	}
	rec = post(ownerDeps, threadID, url.Values{
		"_csrf":       {"ok"},
		"guide_topic": {"wifi"},
		"action":      {"suggest"},
	})
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "notice=corrected") {
		t.Fatalf("action=suggest: code=%d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
	gotPol, err := store.GetLeonPolicy(ctx, ownerID, &aptID)
	if err != nil || gotPol.Setting(ai.LeonTopicWifiCheckIn) != ai.LeonSuggest {
		t.Fatalf("after action=suggest policy = %+v err=%v", gotPol, err)
	}
	var logCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM leon_correction_log WHERE owner_user_id = $1 AND apartment_id = $2`, ownerID, aptID).Scan(&logCount); err != nil || logCount != 2 {
		t.Fatalf("leon_correction_log count = %d err=%v, want 2", logCount, err)
	}

	// 3. Invalid guide topic (e.g. emergency) redirects to notice=invalid.
	rec = post(ownerDeps, threadID, url.Values{
		"_csrf":       {"ok"},
		"guide_topic": {"emergency"},
		"correction":  {"Call 112"},
		"action":      {"guide"},
	})
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "notice=invalid") {
		t.Fatalf("invalid topic: code=%d loc=%q", rec.Code, rec.Header().Get("Location"))
	}

	// 4. Reception member cannot change Leon autonomy policy (403 on action=suggest).
	recDeps := pgUltraDeps(pool, ownerID, nil, nil)
	recDeps.Login = func(_ http.ResponseWriter, _ *http.Request, _ time.Time) (*session.Host, error) {
		return &session.Host{
			Account:          session.Account{ID: ownerID + 100, Username: "rec@example.com", Role: "host"},
			Workspace:        session.Account{ID: ownerID, Username: "correct-owner@example.com", Role: "host"},
			WorkspaceRole:    team.RoleReception,
			WorkspaceBilling: &session.BillingInfo{Loaded: true, Plan: "ultra", Status: "active"},
		}, nil
	}
	rec = post(recDeps, threadID, url.Values{"_csrf": {"ok"}, "guide_topic": {"wifi"}, "action": {"suggest"}})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("reception action=suggest: code=%d, want 403", rec.Code)
	}

	// 5. Cross-tenant POST returns 404.
	otherDeps := pgUltraDeps(pool, otherID, nil, nil)
	rec = post(otherDeps, threadID, url.Values{"_csrf": {"ok"}, "guide_topic": {"wifi"}, "correction": {"x"}, "action": {"guide"}})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant correct: code=%d, want 404", rec.Code)
	}
}

func TestStayContextIncludesCleanerTurnoverWithoutPIIPG(t *testing.T) {
	pool := inboxTestPool(t)
	ctx := context.Background()

	var ownerID, aptID, resID, eventID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('turnover-ctx@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Vinohrady Loft', 1, 'v-loft', '123456', '2026-01-01T00:00:00Z') RETURNING id`,
		ownerID,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, declared_guests, status, created_at, updated_at)
		 VALUES ($1, 'channex', 'chx-turn-1', '2026-12-10', '2026-12-12', 2, 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z') RETURNING id`,
		aptID,
	).Scan(&resID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO cleaning_event (apartment_id, scheduled_date, state, created_at, updated_at)
		 VALUES ($1, '2026-12-10', 'scheduled', '2026-12-09T09:00:00Z', '2026-12-09T09:00:00Z') RETURNING id`,
		aptID,
	).Scan(&eventID); err != nil {
		t.Fatal(err)
	}
	secretEnv := func(k string) string {
		if k == "UBYHOST_SECRET_KEY" {
			return "test-secret-key-for-cleaner-turnover-pii-check"
		}
		return ""
	}
	now := time.Date(2026, 12, 10, 11, 0, 0, 0, time.UTC)
	if _, found, err := cleaning.SetTurnover(ctx, pool, secretEnv, []int64{aptID}, eventID, "issue", "Broken lamp by cleaner Jana 777123456", now); err != nil || !found {
		t.Fatalf("SetTurnover issue: found=%v err=%v", found, err)
	}

	thr := Thread{ID: 1, ApartmentID: &aptID, ReservationID: &resID, Channel: "Airbnb"}
	sd, err := LoadStayDetails(ctx, pool, "https://ubyhost.example", secretEnv, ownerID, thr, now)
	if err != nil {
		t.Fatal(err)
	}
	if sd.CleanerTurnoverState != cleaning.TurnoverIssue {
		t.Fatalf("CleanerTurnoverState = %q, want %q", sd.CleanerTurnoverState, cleaning.TurnoverIssue)
	}
	blocks := ai.LeonInboxSystemBlocks(nil, nil, sd.ApartmentName, sd.PromptContext("Airbnb"), ai.WorkspaceLeonTone{})
	stayBlock := blocks[2]
	if sd.CleanerIssueNote != "Broken lamp by cleaner Jana 777123456" {
		t.Fatalf("host stay context issue note = %q", sd.CleanerIssueNote)
	}
	if !strings.Contains(stayBlock, "cleaner_turnover: issue_reported") {
		t.Fatalf("stay block missing cleaner_turnover: issue_reported:\n%s", stayBlock)
	}
	for _, leak := range []string{"Broken lamp", "Jana", "777123456"} {
		if strings.Contains(stayBlock, leak) {
			t.Fatalf("stay block leaked cleaner issue note %q:\n%s", leak, stayBlock)
		}
	}

	if _, found, err := cleaning.SetTurnover(ctx, pool, secretEnv, []int64{aptID}, eventID, "ready", "", now.Add(time.Hour)); err != nil || !found {
		t.Fatalf("SetTurnover ready: found=%v err=%v", found, err)
	}
	sd2, err := LoadStayDetails(ctx, pool, "https://ubyhost.example", secretEnv, ownerID, thr, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if sd2.CleanerTurnoverState != cleaning.TurnoverReady {
		t.Fatalf("CleanerTurnoverState after ready = %q, want %q", sd2.CleanerTurnoverState, cleaning.TurnoverReady)
	}
}
