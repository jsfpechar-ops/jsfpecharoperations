package inbox

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/team"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

func TestCanWriteWorkspaceGuideRequiresPricingWrite(t *testing.T) {
	cases := []struct {
		name string
		host *session.Host
		want bool
	}{
		{"owner workspace-wide", &session.Host{WorkspaceRole: team.RoleOwner}, true},
		{"manager workspace-wide", &session.Host{WorkspaceRole: team.RoleManager}, true},
		{"reception workspace-wide", &session.Host{WorkspaceRole: team.RoleReception}, false},
		{"reception property-scoped", &session.Host{WorkspaceRole: team.RoleReception, AllowedApartmentIDs: []int64{1}}, false},
		{"owner property-scoped", &session.Host{WorkspaceRole: team.RoleOwner, AllowedApartmentIDs: []int64{1}}, false},
	}
	for _, tc := range cases {
		if got := canWriteWorkspaceGuide(tc.host); got != tc.want {
			t.Errorf("%s: canWriteWorkspaceGuide = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestEffectiveLeonPolicyWorkspaceConfidenceReachesInheritingFlat(t *testing.T) {
	ws := ai.DefaultLeonAutonomyPolicy()
	ws.Confidence = "balanced"
	flat := inheritingFlatSeed(ws)
	ws.Confidence = "strict"
	if got := EffectiveLeonPolicy(ws, flat, true); got.Confidence != "strict" {
		t.Fatalf("inheriting flat confidence = %q, want strict", got.Confidence)
	}
}

func TestEffectiveLeonPolicyExplicitFlatConfidencePersists(t *testing.T) {
	ws := ai.DefaultLeonAutonomyPolicy()
	ws.Confidence = "strict"
	flat := ai.DefaultLeonAutonomyPolicy()
	flat.Confidence = "balanced"
	if got := EffectiveLeonPolicy(ws, flat, true); got.Confidence != "balanced" {
		t.Fatalf("explicit flat confidence = %q, want balanced", got.Confidence)
	}
}

func TestInheritingFlatSeedMarksConfidenceInherit(t *testing.T) {
	ws := ai.DefaultLeonAutonomyPolicy()
	ws.Confidence = "balanced"
	if got := inheritingFlatSeed(ws); got.Confidence != ai.LeonConfidenceInherit {
		t.Fatalf("seed confidence = %q, want %q", got.Confidence, ai.LeonConfidenceInherit)
	}
	if ws.Confidence != "balanced" {
		t.Fatalf("workspace confidence mutated to %q", ws.Confidence)
	}
}

func TestEffectiveLeonPolicyWorkspaceOffBeatsFlatAutopilot(t *testing.T) {
	ws := ai.DefaultLeonAutonomyPolicy()
	flat := ai.DefaultLeonAutonomyPolicy()
	flat.Autopilot = true
	flat = flat.WithTopic(ai.LeonTopicHouseRules, ai.LeonAutoSend)
	if got := EffectiveLeonPolicy(ws, flat, true); got.Autopilot {
		t.Fatalf("workspace off must beat flat autopilot, got %+v", got)
	}
}

func TestEffectiveLeonPolicyTopicOverrideNeedsWorkspaceAutopilot(t *testing.T) {
	ws := ai.DefaultLeonAutonomyPolicy()
	ws.Autopilot = true
	flat := ai.DefaultLeonAutonomyPolicy()
	flat.Autopilot = true
	flat = flat.WithTopic(ai.LeonTopicExtensions, ai.LeonAutoSend)

	got := EffectiveLeonPolicy(ws, flat, true)
	if !got.Autopilot || got.Setting(ai.LeonTopicExtensions) != ai.LeonAutoSend {
		t.Fatalf("workspace autopilot on: flat topic override must apply, got %+v", got)
	}
	ws.Autopilot = false
	if EffectiveLeonPolicy(ws, flat, true).Autopilot {
		t.Fatal("workspace autopilot off: topic override must not re-enable autopilot")
	}
}

func seedLeonGuardOwner(t *testing.T, pool *pgxpool.Pool, tag string) (int64, [2]int64) {
	t.Helper()
	ctx := context.Background()
	var ownerID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ($1, 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
		"leon-guard-"+tag+"@example.com",
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	var apts [2]int64
	for i := range apts {
		if err := pool.QueryRow(ctx,
			`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
			 VALUES ($1, $2, 1, $3, '123456', '2026-01-01T00:00:00Z') RETURNING id`,
			ownerID, fmt.Sprintf("%s flat %d", tag, i+1), fmt.Sprintf("lg-%s-%d", tag, i+1),
		).Scan(&apts[i]); err != nil {
			t.Fatal(err)
		}
	}
	return ownerID, apts
}

func seedLeonGuardThread(t *testing.T, pool *pgxpool.Pool, store *PGStore, ownerID, apt int64, ext string) (threadID, guestMsgID, draftID int64) {
	t.Helper()
	ctx := context.Background()
	if err := pool.QueryRow(ctx,
		`INSERT INTO inbox_thread (owner_user_id, apartment_id, provider, external_thread_id, channel_name, guest_display_name, last_message_at, created_at, updated_at)
		 VALUES ($1, $2, 'channex', $3, 'Airbnb', 'Guest', '2026-12-09T10:00:00Z', '2026-12-09T10:00:00Z', '2026-12-09T10:00:00Z') RETURNING id`,
		ownerID, apt, ext,
	).Scan(&threadID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO inbox_message (thread_id, owner_user_id, external_message_id, sender, body, state, created_at, sent_at)
		 VALUES ($1, $2, $3, 'guest', 'What is the Wi-Fi?', 'sent', '2026-12-09T10:01:00Z', '2026-12-09T10:01:00Z') RETURNING id`,
		threadID, ownerID, ext+"-g",
	).Scan(&guestMsgID); err != nil {
		t.Fatal(err)
	}
	draftID, err := store.InsertDraft(ctx, ownerID, threadID, "The Wi-Fi is UbyGuest.", "answer", `["c1"]`, "2026-12-09T10:02:00Z")
	if err != nil {
		t.Fatal(err)
	}
	return threadID, guestMsgID, draftID
}

func postLeonCorrectForTest(d InboxDeps, tid int64, form url.Values) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	mux.Handle("POST /inbox/{id}/correct", InboxCorrectHandler(d))
	req := httptest.NewRequest(http.MethodPost, "/inbox/"+strconv.FormatInt(tid, 10)+"/correct", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestCorrectDelegatedRoleOutsideAssignmentPG(t *testing.T) {
	pool := inboxTestPool(t)
	ctx := context.Background()
	store := &PGStore{Pool: pool}
	ownerID, apts := seedLeonGuardOwner(t, pool, "f02")
	threadID, _, _ := seedLeonGuardThread(t, pool, store, ownerID, apts[1], "thr-f02")

	deps := pgUltraDeps(pool, ownerID, nil, nil)
	deps.Login = func(_ http.ResponseWriter, _ *http.Request, _ time.Time) (*session.Host, error) {
		return &session.Host{
			Account:             session.Account{ID: ownerID + 200, Username: "mgr-f02@example.com", Role: "host"},
			Workspace:           session.Account{ID: ownerID, Username: "leon-guard-f02@example.com", Role: "host"},
			WorkspaceRole:       team.RoleManager,
			WorkspaceBilling:    &session.BillingInfo{Loaded: true, Plan: "ultra", Status: "active"},
			AllowedApartmentIDs: []int64{apts[0]},
		}, nil
	}
	for _, action := range []string{"guide", "suggest"} {
		rec := postLeonCorrectForTest(deps, threadID, url.Values{
			"_csrf":       {"ok"},
			"guide_topic": {"wifi"},
			"correction":  {"Wi-Fi is X."},
			"action":      {action},
		})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("delegated action=%s on unassigned flat: code=%d, want 403", action, rec.Code)
		}
	}
	var guides, policies int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM guide_item WHERE owner_user_id = $1 AND topic = 'wifi'`, ownerID).Scan(&guides); err != nil || guides != 0 {
		t.Fatalf("guide cards after 403 = %d err=%v, want 0", guides, err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM leon_autonomy_policy WHERE owner_user_id = $1`, ownerID).Scan(&policies); err != nil || policies != 0 {
		t.Fatalf("policy rows after 403 = %d err=%v, want 0", policies, err)
	}
}

func TestLeonTopicOverridesDoNotStompPG(t *testing.T) {
	pool := inboxTestPool(t)
	ctx := context.Background()
	store := &PGStore{Pool: pool}
	ownerID, apts := seedLeonGuardOwner(t, pool, "f09a")

	base := ai.DefaultLeonAutonomyPolicy()
	base.Autopilot = true
	base = base.WithTopic(ai.LeonTopicEarlyLate, ai.LeonEscalate)
	if err := store.SaveLeonPolicy(ctx, ownerID, nil, base, "2026-12-09T10:00:00Z"); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, topic := range []ai.LeonTopic{ai.LeonTopicWifiCheckIn, ai.LeonTopicHouseRules} {
		wg.Add(1)
		go func(topic ai.LeonTopic) {
			defer wg.Done()
			errs <- store.UpsertTopicOverride(ctx, ownerID, &apts[0], topic, ai.LeonSuggest, "2026-12-09T10:05:00Z")
		}(topic)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	got, err := store.GetLeonPolicy(ctx, ownerID, &apts[0])
	if err != nil {
		t.Fatal(err)
	}
	if got.Setting(ai.LeonTopicWifiCheckIn) != ai.LeonSuggest || got.Setting(ai.LeonTopicHouseRules) != ai.LeonSuggest {
		t.Fatalf("both concurrent overrides must persist, got %+v", got.Topics)
	}
	if got.Setting(ai.LeonTopicEarlyLate) != ai.LeonEscalate || !got.Autopilot {
		t.Fatalf("unrelated topic or mode stomped by correction, got %+v", got)
	}
	ws, err := store.GetLeonPolicy(ctx, ownerID, nil)
	if err != nil || ws.Setting(ai.LeonTopicWifiCheckIn) != ai.LeonAutoSend {
		t.Fatalf("workspace row changed by flat override: %+v err=%v", ws.Topics, err)
	}
}

func TestLeonWorkspaceOffWinsOverConcurrentCorrectionPG(t *testing.T) {
	pool := inboxTestPool(t)
	ctx := context.Background()
	store := &PGStore{Pool: pool}
	ownerID, apts := seedLeonGuardOwner(t, pool, "f09b")

	ws := ai.DefaultLeonAutonomyPolicy()
	ws.Autopilot = true
	if err := store.SaveLeonPolicy(ctx, ownerID, nil, ws, "2026-12-09T10:00:00Z"); err != nil {
		t.Fatal(err)
	}
	flat := ai.DefaultLeonAutonomyPolicy()
	flat.Autopilot = true
	if err := store.SaveLeonPolicy(ctx, ownerID, &apts[0], flat, "2026-12-09T10:01:00Z"); err != nil {
		t.Fatal(err)
	}
	ws.Autopilot = false
	if err := store.SaveLeonPolicy(ctx, ownerID, nil, ws, "2026-12-09T10:02:00Z"); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		errs <- store.UpsertTopicOverride(ctx, ownerID, &apts[0], ai.LeonTopicWifiCheckIn, ai.LeonSuggest, "2026-12-09T10:03:00Z")
	}()
	go func() {
		defer wg.Done()
		errs <- store.UpsertTopicOverride(ctx, ownerID, nil, ai.LeonTopicHouseRules, ai.LeonSuggest, "2026-12-09T10:03:00Z")
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	wsGot, err := store.GetLeonPolicy(ctx, ownerID, nil)
	if err != nil {
		t.Fatal(err)
	}
	flatRow, hasFlat, err := readLeonPolicyRow(ctx, pool, ownerID, &apts[0])
	if err != nil || !hasFlat {
		t.Fatalf("flat row = %v err=%v", hasFlat, err)
	}
	if EffectiveLeonPolicy(wsGot, flatRow, true).Autopilot || wsGot.Autopilot {
		t.Fatal("workspace stopped: autopilot must be off everywhere after concurrent corrections")
	}
}

func TestFlatInheritedTopicFollowsWorkspacePG(t *testing.T) {
	pool := inboxTestPool(t)
	ctx := context.Background()
	store := &PGStore{Pool: pool}
	ownerID, apts := seedLeonGuardOwner(t, pool, "r06a")

	ws := ai.DefaultLeonAutonomyPolicy()
	ws.Autopilot = true
	if err := store.SaveLeonPolicy(ctx, ownerID, nil, ws, "2026-12-09T10:00:00Z"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertTopicOverride(ctx, ownerID, &apts[0], ai.LeonTopicHouseRules, ai.LeonSuggest, "2026-12-09T10:01:00Z"); err != nil {
		t.Fatal(err)
	}
	var wifi, rules string
	if err := pool.QueryRow(ctx, `SELECT wifi_checkin, house_rules FROM leon_autonomy_policy WHERE owner_user_id = $1 AND apartment_id = $2`, ownerID, apts[0]).Scan(&wifi, &rules); err != nil {
		t.Fatal(err)
	}
	if wifi != "inherit" || rules != "suggest" {
		t.Fatalf("flat row wifi=%q house_rules=%q, want inherit/suggest", wifi, rules)
	}
	if err := store.UpsertTopicOverride(ctx, ownerID, nil, ai.LeonTopicWifiCheckIn, ai.LeonEscalate, "2026-12-09T10:02:00Z"); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetLeonPolicy(ctx, ownerID, &apts[0])
	if err != nil {
		t.Fatal(err)
	}
	if got.Setting(ai.LeonTopicWifiCheckIn) != ai.LeonEscalate {
		t.Fatalf("inherited wifi on flat = %q, want escalate after workspace change", got.Setting(ai.LeonTopicWifiCheckIn))
	}
	if got.Setting(ai.LeonTopicHouseRules) != ai.LeonSuggest {
		t.Fatalf("explicit house_rules on flat = %q, want suggest", got.Setting(ai.LeonTopicHouseRules))
	}
}

func TestFlatExplicitTopicKeepsValueWhenWorkspaceChangesPG(t *testing.T) {
	pool := inboxTestPool(t)
	ctx := context.Background()
	store := &PGStore{Pool: pool}
	ownerID, apts := seedLeonGuardOwner(t, pool, "r06b")

	ws := ai.DefaultLeonAutonomyPolicy()
	ws.Autopilot = true
	if err := store.SaveLeonPolicy(ctx, ownerID, nil, ws, "2026-12-09T10:00:00Z"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertTopicOverride(ctx, ownerID, &apts[0], ai.LeonTopicHouseRules, ai.LeonAutoSend, "2026-12-09T10:01:00Z"); err != nil {
		t.Fatal(err)
	}
	var rules string
	if err := pool.QueryRow(ctx, `SELECT house_rules FROM leon_autonomy_policy WHERE owner_user_id = $1 AND apartment_id = $2`, ownerID, apts[0]).Scan(&rules); err != nil || rules != "auto_send" {
		t.Fatalf("explicit flat house_rules = %q err=%v, want auto_send", rules, err)
	}
	if err := store.UpsertTopicOverride(ctx, ownerID, nil, ai.LeonTopicHouseRules, ai.LeonSuggest, "2026-12-09T10:02:00Z"); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetLeonPolicy(ctx, ownerID, &apts[0])
	if err != nil {
		t.Fatal(err)
	}
	if got.Setting(ai.LeonTopicHouseRules) != ai.LeonAutoSend {
		t.Fatalf("explicit flat house_rules = %q after workspace change, want auto_send", got.Setting(ai.LeonTopicHouseRules))
	}
}

func postLeonTeachForTest(d InboxDeps, tid int64, form url.Values) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	mux.Handle("POST /inbox/{id}/teach", InboxTeachHandler(d))
	req := httptest.NewRequest(http.MethodPost, "/inbox/"+strconv.FormatInt(tid, 10)+"/teach", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func loginLeonRoleForTest(deps *InboxDeps, ownerID int64, role string, allowed []int64) {
	deps.Login = func(_ http.ResponseWriter, _ *http.Request, _ time.Time) (*session.Host, error) {
		return &session.Host{
			Account:             session.Account{ID: ownerID + 200, Username: role + "-r05@example.com", Role: "host"},
			Workspace:           session.Account{ID: ownerID, Username: "leon-guard-r05@example.com", Role: "host"},
			WorkspaceRole:       role,
			WorkspaceBilling:    &session.BillingInfo{Loaded: true, Plan: "ultra", Status: "active"},
			AllowedApartmentIDs: allowed,
		}, nil
	}
}

func TestWorkspaceGuideRequiresPricingWritePG(t *testing.T) {
	pool := inboxTestPool(t)
	ctx := context.Background()
	store := &PGStore{Pool: pool}
	ownerID, apts := seedLeonGuardOwner(t, pool, "r05")
	flatThread, _, _ := seedLeonGuardThread(t, pool, store, ownerID, apts[0], "thr-r05-flat")
	var wsThread int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO inbox_thread (owner_user_id, provider, external_thread_id, channel_name, guest_display_name, last_message_at, created_at, updated_at)
		 VALUES ($1, 'channex', 'thr-r05-ws', 'Airbnb', 'Guest', '2026-12-09T10:00:00Z', '2026-12-09T10:00:00Z', '2026-12-09T10:00:00Z') RETURNING id`,
		ownerID,
	).Scan(&wsThread); err != nil {
		t.Fatal(err)
	}
	countGuides := func() int {
		var n int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM guide_item WHERE owner_user_id = $1 AND topic = 'wifi'`, ownerID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	guideForm := url.Values{"_csrf": {"ok"}, "guide_topic": {"wifi"}, "correction": {"Wi-Fi is X."}, "action": {"guide"}}
	teachForm := url.Values{"_csrf": {"ok"}, "scope": {"all_flats"}, "topic": {"wifi"}, "title": {"Wi-Fi"}, "steps": {"UbyGuest"}}
	deps := pgUltraDeps(pool, ownerID, nil, nil)
	redirected := func(code int) bool { return code >= 300 && code < 400 }

	loginLeonRoleForTest(&deps, ownerID, team.RoleReception, nil)
	if rec := postLeonCorrectForTest(deps, wsThread, guideForm); rec.Code != http.StatusForbidden {
		t.Fatalf("reception correct all_flats: code=%d, want 403", rec.Code)
	}
	if rec := postLeonTeachForTest(deps, flatThread, teachForm); rec.Code != http.StatusForbidden {
		t.Fatalf("reception teach all_flats on flat thread: code=%d, want 403", rec.Code)
	}
	if n := countGuides(); n != 0 {
		t.Fatalf("guide cards after 403s = %d, want 0", n)
	}

	loginLeonRoleForTest(&deps, ownerID, team.RoleReception, []int64{apts[0]})
	if rec := postLeonCorrectForTest(deps, flatThread, guideForm); !redirected(rec.Code) {
		t.Fatalf("property-scoped reception correct this_flat: code=%d, want redirect", rec.Code)
	}

	loginLeonRoleForTest(&deps, ownerID, team.RoleManager, nil)
	if rec := postLeonCorrectForTest(deps, wsThread, guideForm); !redirected(rec.Code) {
		t.Fatalf("manager correct all_flats: code=%d, want redirect", rec.Code)
	}
	if rec := postLeonTeachForTest(deps, wsThread, teachForm); !redirected(rec.Code) {
		t.Fatalf("manager teach all_flats: code=%d, want redirect", rec.Code)
	}
	if n := countGuides(); n != 3 {
		t.Fatalf("guide cards = %d, want 3 (flat correct, manager correct, manager teach)", n)
	}
}

func TestClaimSerializesBehindPolicyWritePG(t *testing.T) {
	pool := inboxTestPool(t)
	ctx := context.Background()
	store := &PGStore{Pool: pool}
	ownerID, apts := seedLeonGuardOwner(t, pool, "r14")

	ws := ai.DefaultLeonAutonomyPolicy()
	ws.Autopilot = true
	if err := store.SaveLeonPolicy(ctx, ownerID, nil, ws, "2026-12-09T10:00:00Z"); err != nil {
		t.Fatal(err)
	}
	guard := AutoReplyGuard{
		ApartmentID: &apts[1],
		Confidence:  "strict",
		Text:        "The Wi-Fi is UbyGuest.",
		Cards:       []ai.LeonCard{{ID: 7, Kind: "wifi", Title: "Wi-Fi", Steps: "UbyGuest"}},
		UsedCardIDs: []int64{7},
	}
	thread, guest, draft := seedLeonGuardThread(t, pool, store, ownerID, apts[1], "thr-r14")

	locked := make(chan struct{})
	writeDone := make(chan error, 1)
	go func() {
		writeDone <- store.WithLeonPolicyTx(ctx, ownerID, func(db leonPolicyDB) error {
			if err := upsertLeonTopicOverride(ctx, db, ownerID, nil, ai.LeonTopicWifiCheckIn, ai.LeonEscalate, "2026-12-09T10:03:00Z"); err != nil {
				return err
			}
			close(locked)
			time.Sleep(300 * time.Millisecond)
			return nil
		})
	}()
	select {
	case <-locked:
	case err := <-writeDone:
		t.Fatalf("policy write ended before claim: %v", err)
	}
	won, err := store.ClaimAutoReplyForSend(ctx, ownerID, thread, draft, guest, guard, "2026-12-09T10:04:00Z")
	if werr := <-writeDone; werr != nil {
		t.Fatal(werr)
	}
	if err != nil {
		t.Fatal(err)
	}
	if won {
		t.Fatal("claim won although the committed policy write downgraded wifi to escalate")
	}
}

func TestLeonClaimRechecksDowngradedTopicPG(t *testing.T) {
	pool := inboxTestPool(t)
	ctx := context.Background()
	store := &PGStore{Pool: pool}
	ownerID, apts := seedLeonGuardOwner(t, pool, "f03")

	ws := ai.DefaultLeonAutonomyPolicy()
	ws.Autopilot = true
	if err := store.SaveLeonPolicy(ctx, ownerID, nil, ws, "2026-12-09T10:00:00Z"); err != nil {
		t.Fatal(err)
	}
	guard := AutoReplyGuard{
		ApartmentID: &apts[1],
		Confidence:  "strict",
		Text:        "The Wi-Fi is UbyGuest.",
		Cards:       []ai.LeonCard{{ID: 7, Kind: "wifi", Title: "Wi-Fi", Steps: "UbyGuest"}},
		UsedCardIDs: []int64{7},
	}

	controlThread, controlGuest, controlDraft := seedLeonGuardThread(t, pool, store, ownerID, apts[1], "thr-f03-control")
	if won, err := store.ClaimAutoReplyForSend(ctx, ownerID, controlThread, controlDraft, controlGuest, guard, "2026-12-09T10:03:00Z"); err != nil || !won {
		t.Fatalf("control claim while topic is auto_send = (%v, %v), want (true, nil)", won, err)
	}

	thr, guest, draft := seedLeonGuardThread(t, pool, store, ownerID, apts[1], "thr-f03-downgrade")
	if err := store.UpsertTopicOverride(ctx, ownerID, nil, ai.LeonTopicWifiCheckIn, ai.LeonSuggest, "2026-12-09T10:04:00Z"); err != nil {
		t.Fatal(err)
	}
	if won, err := store.ClaimAutoReplyForSend(ctx, ownerID, thr, draft, guest, guard, "2026-12-09T10:05:00Z"); err != nil || won {
		t.Fatalf("claim after host downgraded wifi = (%v, %v), want (false, nil): provider send must not happen", won, err)
	}
}

func TestCorrectionAuditFailureRollsBackPG(t *testing.T) {
	pool := inboxTestPool(t)
	ctx := context.Background()
	store := &PGStore{Pool: pool}
	ownerID, apts := seedLeonGuardOwner(t, pool, "f10")
	threadID, _, _ := seedLeonGuardThread(t, pool, store, ownerID, apts[0], "thr-f10")

	if _, err := pool.Exec(ctx, `CREATE OR REPLACE FUNCTION leon_guard_fail_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced audit failure'; END $$`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `CREATE TRIGGER leon_guard_fail_audit BEFORE INSERT ON leon_correction_log FOR EACH ROW EXECUTE FUNCTION leon_guard_fail_audit()`); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = pool.Exec(ctx, `DROP TRIGGER IF EXISTS leon_guard_fail_audit ON leon_correction_log`)
		_, _ = pool.Exec(ctx, `DROP FUNCTION IF EXISTS leon_guard_fail_audit()`)
	}()

	deps := pgUltraDeps(pool, ownerID, nil, nil)
	rec := postLeonCorrectForTest(deps, threadID, url.Values{
		"_csrf": {"ok"}, "guide_topic": {"wifi"}, "correction": {"Wi-Fi is X."}, "action": {"guide"},
	})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("guide with failing audit: code=%d, want 500", rec.Code)
	}
	var guides int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM guide_item WHERE owner_user_id = $1 AND topic = 'wifi'`, ownerID).Scan(&guides); err != nil || guides != 0 {
		t.Fatalf("guide card survived failed audit: count=%d err=%v", guides, err)
	}

	rec = postLeonCorrectForTest(deps, threadID, url.Values{
		"_csrf": {"ok"}, "guide_topic": {"wifi"}, "action": {"suggest"},
	})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("suggest with failing audit: code=%d, want 500", rec.Code)
	}
	var policies int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM leon_autonomy_policy WHERE owner_user_id = $1`, ownerID).Scan(&policies); err != nil || policies != 0 {
		t.Fatalf("policy row survived failed audit: count=%d err=%v", policies, err)
	}
}
