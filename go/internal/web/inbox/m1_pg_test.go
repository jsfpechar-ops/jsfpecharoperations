package inbox

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

type pgMockSender struct {
	mu         sync.Mutex
	calls      int
	lastThread string
	lastBody   string
	returnID   string
	err        error
	onSendHook func()
}

func (s *pgMockSender) SendThreadMessage(_ context.Context, tid, body string) error {
	_, err := s.SendThreadMessageWithID(context.Background(), tid, body)
	return err
}

func (s *pgMockSender) SendThreadMessageWithID(_ context.Context, tid, body string) (string, error) {
	s.mu.Lock()
	s.calls++
	s.lastThread = tid
	s.lastBody = body
	hook := s.onSendHook
	retID := s.returnID
	err := s.err
	s.mu.Unlock()
	if hook != nil {
		hook()
	}
	return retID, err
}

func pgUltraDeps(pool *pgxpool.Pool, owner int64, sender ThreadSender, broker *Broker) InboxDeps {
	return InboxDeps{
		Pool: pool,
		Getenv: func(k string) string {
			switch k {
			case "UBYHOST_PMS_ENABLED", "UBYHOST_ULTRA_ENABLED":
				return "1"
			case "UBYHOST_PUBLIC_BASE_URL":
				return "https://ubyhost.example"
			}
			return ""
		},
		Now: func() time.Time { return time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC) },
		Login: func(_ http.ResponseWriter, _ *http.Request, _ time.Time) (*session.Host, error) {
			return &session.Host{
				Account:          session.Account{ID: owner, Username: "host@example.com", Role: "host"},
				Workspace:        session.Account{ID: owner, Username: "host@example.com", Role: "host"},
				WorkspaceBilling: &session.BillingInfo{Loaded: true, Plan: "ultra", Status: "active"},
			}, nil
		},
		CSRF: func(_ http.ResponseWriter, r *http.Request, _ time.Time) bool {
			return r.PostFormValue("_csrf") == "ok"
		},
		Store:  &PGStore{Pool: pool},
		Sender: sender,
		Broker: broker,
		Render: func(w http.ResponseWriter, _ *http.Request, _ *session.Host, _ pageData) error {
			w.WriteHeader(http.StatusOK)
			return nil
		},
		RenderSettings: func(w http.ResponseWriter, _ *http.Request, _ *session.Host, _ settingsPageData) error {
			w.WriteHeader(http.StatusOK)
			return nil
		},
	}
}

func TestLoadStayDetailsAndLiveComplianceRailPG(t *testing.T) {
	pool := inboxTestPool(t)
	ctx := context.Background()

	var ownerID, otherID, aptID, resID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('stay-rail@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('other-rail@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&otherID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin,
		 uby_idub, uby_ws_user, uby_ws_password_enc, stay_fee_rate_czk, stay_fee_collect, lock_provider, lock_id, created_at)
		 VALUES ($1, 'Vinohrady Loft', 1, 'vloft-tok', '111111', 'IDUB1', 'u', 'p', 50, 0, 'ttlock', 'lock-9', '2026-01-01T00:00:00Z')
		 RETURNING id`, ownerID,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	// Main stay: 2026-12-09 to 2026-12-12 (3 nights, 2 guests).
	if err := pool.QueryRow(ctx,
		`INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, declared_guests, status, created_at, updated_at)
		 VALUES ($1, 'channex', 'u-main', '2026-12-09', '2026-12-12', 2, 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z')
		 RETURNING id`, aptID,
	).Scan(&resID); err != nil {
		t.Fatal(err)
	}
	// Adjacent stays triggering same_day_checkout_before AND same_day_checkin_after!
	if _, err := pool.Exec(ctx,
		`INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, status, created_at, updated_at)
		 VALUES ($1, 'channex', 'u-prev', '2026-12-06', '2026-12-09', 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z'),
		        ($1, 'channex', 'u-next', '2026-12-12', '2026-12-15', 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z')`,
		aptID,
	); err != nil {
		t.Fatal(err)
	}
	// 1 of 2 guests filled + verified + sent to UbyPort.
	if _, err := pool.Exec(ctx,
		`INSERT INTO guest (reservation_id, is_lead, nationality, entered_by, filled_at, identity_verified_at, submit_state, submit_attempts, created_at, updated_at)
		 VALUES ($1, 1, 'DEU', 'guest', '2026-12-08T10:00:00Z', '2026-12-08T11:00:00Z', 'sent', 1, '2026-12-08T10:00:00Z', '2026-12-08T11:00:00Z')`,
		resID,
	); err != nil {
		t.Fatal(err)
	}
	// TTLock door_code with encrypted PIN (must NEVER leak digits into DoorCodeState!).
	if _, err := pool.Exec(ctx,
		`INSERT INTO door_code (reservation_id, apartment_id, lock_id, pin_enc, state, valid_from, valid_to, created_at, updated_at)
		 VALUES ($1, $2, 'lock-9', '987654-secret', 'active', '2026-12-09T15:00:00Z', '2026-12-12T11:00:00Z', '2026-12-08T12:00:00Z', '2026-12-08T12:00:00Z')`,
		resID, aptID,
	); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	thr := Thread{ID: 1, ApartmentID: &aptID, ReservationID: &resID, Channel: "ABB"}
	sd, err := LoadStayDetails(ctx, pool, "https://ubyhost.com", nil, ownerID, thr, now)
	if err != nil {
		t.Fatal(err)
	}
	if !sd.HasStay || sd.Nights != 3 || sd.GuestProgress() != "1/2" {
		t.Fatalf("stay details = %+v", sd)
	}
	if sd.DateRangeDisplay != "09.12.2026 - 12.12.2026" {
		t.Fatalf("DateRangeDisplay = %q, want dd.mm.yyyy range", sd.DateRangeDisplay)
	}
	if !sd.SameDayCheckoutBefore || !sd.SameDayCheckinAfter {
		t.Fatalf("turnaround flags = before:%v after:%v, want true/true", sd.SameDayCheckoutBefore, sd.SameDayCheckinAfter)
	}
	wantURL := "https://ubyhost.com/l/vloft-tok/" + strconv.FormatInt(resID, 10)
	if sd.PermanentCheckInURL != wantURL {
		t.Fatalf("PermanentCheckInURL = %q, want %q", sd.PermanentCheckInURL, wantURL)
	}
	if sd.DoorCodeState != "ready" {
		t.Fatalf("DoorCodeState = %q, want ready (never digits)", sd.DoorCodeState)
	}
	prompt := sd.PromptContext("ABB")
	if prompt.CheckInFormStatus != "partial" || prompt.Nights != 3 || prompt.GuestCount != 2 || !prompt.SameDayCheckoutBefore || !prompt.SameDayCheckinAfter {
		t.Fatalf("PromptContext = %+v", prompt)
	}
	steps := railStepsForStay(sd)
	if len(steps) != 5 || steps[0].State != "attention" || steps[0].Detail != "1/2" || steps[1].State != "done" || steps[2].State != "done" || steps[3].State != "done" || steps[4].State != "done" {
		t.Fatalf("rail steps = %+v", steps)
	}

	// Cross-tenant check: other owner gets zero stay data.
	otherSD, err := LoadStayDetails(ctx, pool, "https://ubyhost.com", nil, otherID, thr, now)
	if err != nil || otherSD.HasStay {
		t.Fatalf("cross-tenant LoadStayDetails leaked: %+v err=%v", otherSD, err)
	}
}

func TestComposerEditDraftCustomReplyAndUnresolvedLockPG(t *testing.T) {
	pool := inboxTestPool(t)
	ctx := context.Background()

	var ownerID, aptID, tid int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('composer-pg@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Composer Flat', 1, 'comp-tok', '111111', '2026-01-01T00:00:00Z') RETURNING id`, ownerID,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	store := &PGStore{Pool: pool}
	var err error
	tid, _, err = store.UpsertFromProviderWithCount(ctx, ownerID, &aptID, "channex",
		pms.MessageThread{ID: "ext-comp-1", OTAName: "Airbnb", Title: "Guest A"},
		[]pms.Message{{ID: "g-1", Sender: "guest", Body: "Is early check-in possible?", CreatedAt: "2026-12-09T10:00:00Z"}},
		"2026-12-09T10:00:05Z")
	if err != nil {
		t.Fatal(err)
	}
	draftMsgID, err := store.InsertDraft(ctx, ownerID, tid, "Original Leon draft", "answer", `["c1"]`, "2026-12-09T10:01:00Z")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Inline Leon draft edit + detached outcome context survival!
	reqCtx, cancelReq := context.WithCancel(ctx)
	sender := &pgMockSender{
		returnID:   "chx-msg-edited-1",
		onSendHook: func() { cancelReq() }, // simulate browser closing connection right after provider accepts
	}
	broker := NewBroker()
	sub, unsub := broker.Subscribe(ownerID)
	defer unsub()

	d := pgUltraDeps(pool, ownerID, sender, broker)
	mux := http.NewServeMux()
	mux.Handle("POST /inbox/{id}/send", InboxSendHandler(d))
	mux.Handle("POST /inbox/{id}/reply", InboxReplyHandler(d))
	mux.Handle("POST /inbox/{id}/draft", InboxDraftHandler(d))

	form := url.Values{"_csrf": {"ok"}, "message_id": {strconv.FormatInt(draftMsgID, 10)}, "body": {"Edited Leon draft for guest"}}
	req := httptest.NewRequest(http.MethodPost, "/inbox/"+strconv.FormatInt(tid, 10)+"/send", strings.NewReader(form.Encode())).WithContext(reqCtx)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if sender.lastBody != "Edited Leon draft for guest" {
		t.Fatalf("provider received %q, want edited body", sender.lastBody)
	}
	var state, savedBody, extID string
	var needsHost bool
	if err := pool.QueryRow(ctx, `SELECT state, body, external_message_id FROM inbox_message WHERE id = $1`, draftMsgID).Scan(&state, &savedBody, &extID); err != nil {
		t.Fatal(err)
	}
	if state != "sent" || savedBody != "Edited Leon draft for guest" || extID != "chx-msg-edited-1" {
		t.Fatalf("after inline edited send: state=%q body=%q extID=%q", state, savedBody, extID)
	}
	if err := pool.QueryRow(ctx, `SELECT needs_host FROM inbox_thread WHERE id = $1`, tid).Scan(&needsHost); err != nil {
		t.Fatal(err)
	}
	if needsHost {
		t.Fatal("needs_host should be cleared after host sends reply")
	}
	select {
	case ev := <-sub:
		if ev.Type != "message_sent" || ev.ThreadID != tid || ev.Unread != 0 {
			t.Fatalf("unexpected SSE event: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("expected SSE message_sent event")
	}

	// 2. Free-text custom host reply -> succeeds & persists provider ID!
	sender.onSendHook = nil
	sender.returnID = "chx-msg-custom-2"
	formReply := url.Values{"_csrf": {"ok"}, "body": {"Sure, 13:00 works great!"}}
	req2 := httptest.NewRequest(http.MethodPost, "/inbox/"+strconv.FormatInt(tid, 10)+"/reply", strings.NewReader(formReply.Encode()))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, req2)
	if rec2.Header().Get("Location") != "/inbox/"+strconv.FormatInt(tid, 10)+"?notice=sent" {
		t.Fatalf("custom reply redirect = %q, want sent", rec2.Header().Get("Location"))
	}

	// 3. Ambiguous upstream failure -> marks unknown_outcome AND locks subsequent replies/sends!
	sender.err = errors.Join(pms.ErrUpstream, errors.New("timeout"))
	sender.returnID = ""
	formFail := url.Values{"_csrf": {"ok"}, "body": {"Second custom message"}}
	req3 := httptest.NewRequest(http.MethodPost, "/inbox/"+strconv.FormatInt(tid, 10)+"/reply", strings.NewReader(formFail.Encode()))
	req3.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec3 := httptest.NewRecorder()
	mux.ServeHTTP(rec3, req3)
	if rec3.Header().Get("Location") != "/inbox/"+strconv.FormatInt(tid, 10)+"?notice=failed" {
		t.Fatalf("ambiguous failure redirect = %q, want failed", rec3.Header().Get("Location"))
	}
	callsBeforeLock := sender.calls
	req4 := httptest.NewRequest(http.MethodPost, "/inbox/"+strconv.FormatInt(tid, 10)+"/reply", strings.NewReader(url.Values{"_csrf": {"ok"}, "body": {"Should be blocked"}}.Encode()))
	req4.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec4 := httptest.NewRecorder()
	mux.ServeHTTP(rec4, req4)
	if rec4.Header().Get("Location") != "/inbox/"+strconv.FormatInt(tid, 10)+"?notice=conflict" || sender.calls != callsBeforeLock {
		t.Fatalf("unresolved-send lock failed: loc=%q calls=%d (before %d)", rec4.Header().Get("Location"), sender.calls, callsBeforeLock)
	}
}

type stubMetaDrafter struct {
	meta DraftMeta
	err  error
}

func (s stubMetaDrafter) DraftWithMeta(context.Context, int64, Thread, []Message) (DraftMeta, error) {
	return s.meta, s.err
}

func TestAutoDrafterLevel1Level2AndRateCapPG(t *testing.T) {
	pool := inboxTestPool(t)
	ctx := context.Background()

	var ownerID, aptID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('autodraft-pg@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Auto Flat', 1, 'auto-tok', '111111', '2026-01-01T00:00:00Z') RETURNING id`, ownerID,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}

	store := &PGStore{Pool: pool}
	tid, newGuests, err := store.UpsertFromProviderWithCount(ctx, ownerID, &aptID, "channex",
		pms.MessageThread{ID: "ext-auto-1", OTAName: "Booking.com", Title: "Guest B"},
		[]pms.Message{{ID: "gm-1", Sender: "guest", Body: "What is the Wi-Fi?", CreatedAt: "2026-12-09T11:00:00Z"}},
		"2026-12-09T11:00:05Z")
	if err != nil || newGuests != 1 {
		t.Fatalf("first upsert: tid=%d newGuests=%d err=%v", tid, newGuests, err)
	}
	// Repeat sync of same message -> newGuests == 0!
	_, repeatGuests, err := store.UpsertFromProviderWithCount(ctx, ownerID, &aptID, "channex",
		pms.MessageThread{ID: "ext-auto-1", OTAName: "Booking.com", Title: "Guest B"},
		[]pms.Message{{ID: "gm-1", Sender: "guest", Body: "What is the Wi-Fi?", CreatedAt: "2026-12-09T11:00:00Z"}},
		"2026-12-09T11:01:00Z")
	if err != nil || repeatGuests != 0 {
		t.Fatalf("repeat upsert: newGuests=%d err=%v, want 0", repeatGuests, err)
	}

	wifiCard := ai.LeonCard{ID: 12, Kind: "wifi", Title: "Wi-Fi", Steps: "Network UbyGuest"}
	sender := &pgMockSender{returnID: "chx-l2-1"}

	// Level 2 with second-model VETO -> stays draft, never sent!
	adVeto := &AutoDrafter{
		Store: store,
		Drafter: stubMetaDrafter{meta: DraftMeta{
			Draft:       Draft{Body: "Wi-Fi is UbyGuest.", Kind: "answer", Sources: []string{"c12"}},
			Verdict:     ai.LeonVerdict{Kind: "answer", Text: "Wi-Fi is UbyGuest.", Sources: []int64{12}},
			MergedCards: []ai.LeonCard{wifiCard},
			UsedCardIDs: []int64{12},
			Tone:        ai.WorkspaceLeonTone{Tone: "friendly", CzechAddressing: "vykani", AutoReplyLevel: 2},
		}},
		Sender: sender,
		SecondVerifier: func(context.Context, int64, string) (bool, error) {
			return false, nil
		},
		Now: func() time.Time { return time.Date(2026, 12, 9, 11, 2, 0, 0, time.UTC) },
	}
	if err := adVeto.RunOnce(ctx, ownerID, tid); err != nil {
		t.Fatal(err)
	}
	if sender.calls != 0 {
		t.Fatalf("Level 2 veto still called sender (%d times)", sender.calls)
	}

	// Add a new guest message + Level 2 with second-model APPROVAL -> auto-sent!
	_, newGuests2, err := store.UpsertFromProviderWithCount(ctx, ownerID, &aptID, "channex",
		pms.MessageThread{ID: "ext-auto-1", OTAName: "Booking.com", Title: "Guest B"},
		[]pms.Message{{ID: "gm-2", Sender: "guest", Body: "Thanks, and the Wi-Fi password?", CreatedAt: "2026-12-09T11:05:00Z"}},
		"2026-12-09T11:05:05Z")
	if err != nil || newGuests2 != 1 {
		t.Fatalf("second guest message: %d %v", newGuests2, err)
	}
	if err := store.SaveLeonSettings(ctx, ownerID, ai.WorkspaceLeonTone{Tone: "friendly", CzechAddressing: "vykani", AutoReplyLevel: 2}, "2026-12-09T11:05:10Z"); err != nil {
		t.Fatal(err)
	}
	adApprove := &AutoDrafter{
		Store: store,
		Drafter: stubMetaDrafter{meta: DraftMeta{
			Draft:       Draft{Body: "The network is UbyGuest.", Kind: "answer", Sources: []string{"c12"}},
			Verdict:     ai.LeonVerdict{Kind: "answer", Text: "The network is UbyGuest.", Sources: []int64{12}},
			MergedCards: []ai.LeonCard{wifiCard},
			UsedCardIDs: []int64{12},
			Tone:        ai.WorkspaceLeonTone{Tone: "friendly", CzechAddressing: "vykani", AutoReplyLevel: 2},
		}},
		Sender: sender,
		SecondVerifier: func(context.Context, int64, string) (bool, error) {
			return true, nil
		},
		Now: func() time.Time { return time.Date(2026, 12, 9, 11, 6, 0, 0, time.UTC) },
	}
	if err := adApprove.RunOnce(ctx, ownerID, tid); err != nil {
		t.Fatal(err)
	}
	if sender.calls != 1 {
		t.Fatalf("Level 2 approved sender calls = %d, want 1", sender.calls)
	}
	var needsHost bool
	if err := pool.QueryRow(ctx, `SELECT needs_host FROM inbox_thread WHERE id = $1`, tid).Scan(&needsHost); err != nil {
		t.Fatal(err)
	}
	if needsHost {
		t.Fatal("Level 2 auto-send should clear needs_host")
	}
}

func TestInboxSettingsAndWorkspaceGuideCardsPG(t *testing.T) {
	pool := inboxTestPool(t)
	ctx := context.Background()

	var ownerID, otherID, aptID, otherAptID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('settings-pg@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('settings-other@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&otherID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Settings Flat', 1, 'set-tok', '111111', '2026-01-01T00:00:00Z') RETURNING id`, ownerID,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Other Flat', 1, 'oth-tok', '111111', '2026-01-01T00:00:00Z') RETURNING id`, otherID,
	).Scan(&otherAptID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO pms_property_map (apartment_id, owner_user_id, provider, external_property_id, external_room_type_id, external_rate_plan_id, chat_enabled, status, created_at, updated_at)
		 VALUES ($1, $2, 'channex', 'p-own', 'rt-1', 'rp-1', true, 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z'),
		        ($3, $4, 'channex', 'p-oth', 'rt-2', 'rp-2', true, 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z')`,
		aptID, ownerID, otherAptID, otherID,
	); err != nil {
		t.Fatal(err)
	}

	d := pgUltraDeps(pool, ownerID, nil, nil)
	mux := http.NewServeMux()
	mux.Handle("GET /inbox/settings", InboxSettingsPageHandler(d))
	mux.Handle("POST /inbox/settings/leon", InboxLeonSettingsPostHandler(d))
	mux.Handle("POST /inbox/settings/journey", InboxJourneySettingsPostHandler(d))
	mux.Handle("POST /inbox/settings/guide", InboxWorkspaceGuidePostHandler(d))
	mux.Handle("POST /inbox/settings/guide/{id}/delete", InboxWorkspaceGuideDeleteHandler(d))

	// 1. Save Leon settings (Autonomy Matrix + tone + Czech addressing).
	fLeon := url.Values{
		"_csrf":                     {"ok"},
		"tone":                      {"formal"},
		"czech_addressing":          {"tykani"},
		"mode":                      {"autopilot"},
		"topic_wifi_checkin":        {"auto_send"},
		"topic_house_rules":         {"auto_send"},
		"topic_early_late":          {"suggest"},
		"topic_extensions_pricing":  {"suggest"},
		"topic_cleaner_maintenance": {"escalate"},
		"confidence":                {"strict"},
		"quiet_start":               {"22:00"},
		"quiet_end":                 {"07:30"},
	}
	req := httptest.NewRequest(http.MethodPost, "/inbox/settings/leon", strings.NewReader(fLeon.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "settings_saved") {
		t.Fatalf("save leon: code=%d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
	store := &PGStore{Pool: pool}
	gotTone, err := store.GetLeonSettings(ctx, ownerID)
	if err != nil || gotTone.Tone != "formal" || gotTone.CzechAddressing != "tykani" || gotTone.AutoReplyLevel != 2 {
		t.Fatalf("saved leon tone = %+v err=%v", gotTone, err)
	}
	gotPolicy, err := store.GetLeonPolicy(ctx, ownerID, nil)
	if err != nil || !gotPolicy.Autopilot || gotPolicy.Setting(ai.LeonTopicCleaner) != ai.LeonEscalate || gotPolicy.Setting(ai.LeonTopicComplaints) != ai.LeonEscalate {
		t.Fatalf("saved leon policy = %+v err=%v", gotPolicy, err)
	}

	// 2. Save Journey toggles (and confirm other owner's property is untouched).
	fJourney := url.Values{
		"_csrf": {"ok"},
		"welcome_" + strconv.FormatInt(aptID, 10):      {"1"},
		"reminder_" + strconv.FormatInt(aptID, 10):     {"1"},
		"welcome_" + strconv.FormatInt(otherAptID, 10): {"1"}, // cross-tenant attempt
	}
	reqJ := httptest.NewRequest(http.MethodPost, "/inbox/settings/journey", strings.NewReader(fJourney.Encode()))
	reqJ.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recJ := httptest.NewRecorder()
	mux.ServeHTTP(recJ, reqJ)
	var ownW, ownR, othW bool
	_ = pool.QueryRow(ctx, `SELECT auto_welcome_enabled, auto_reminder_enabled FROM pms_property_map WHERE apartment_id = $1`, aptID).Scan(&ownW, &ownR)
	_ = pool.QueryRow(ctx, `SELECT auto_welcome_enabled FROM pms_property_map WHERE apartment_id = $1`, otherAptID).Scan(&othW)
	if !ownW || !ownR || othW {
		t.Fatalf("journey flags own=(%v,%v) other=%v, want (true,true) and false", ownW, ownR, othW)
	}

	// 3. Create, update, and delete workspace-default Guide card (apartment_id IS NULL).
	fCard := url.Values{"_csrf": {"ok"}, "topic": {"wifi"}, "visibility": {"everyone"}, "title": {"All-flats Wi-Fi"}, "steps": {"Connect to UbyHost"}}
	reqC := httptest.NewRequest(http.MethodPost, "/inbox/settings/guide", strings.NewReader(fCard.Encode()))
	reqC.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recC := httptest.NewRecorder()
	mux.ServeHTTP(recC, reqC)
	cards, err := store.ListWorkspaceGuideCards(ctx, ownerID)
	if err != nil || len(cards) != 1 || cards[0].Title != "All-flats Wi-Fi" || cards[0].Visibility != "everyone" {
		t.Fatalf("workspace cards = %+v err=%v", cards, err)
	}

	// Update existing card.
	fCard.Set("card_id", strconv.FormatInt(cards[0].ID, 10))
	fCard.Set("title", "Updated Wi-Fi")
	reqU := httptest.NewRequest(http.MethodPost, "/inbox/settings/guide", strings.NewReader(fCard.Encode()))
	reqU.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recU := httptest.NewRecorder()
	mux.ServeHTTP(recU, reqU)
	cards2, _ := store.ListWorkspaceGuideCards(ctx, ownerID)
	if len(cards2) != 1 || cards2[0].Title != "Updated Wi-Fi" {
		t.Fatalf("updated cards = %+v", cards2)
	}

	// Cross-tenant delete attempt returns 404 and leaves card intact.
	otherDeps := pgUltraDeps(pool, otherID, nil, nil)
	otherMux := http.NewServeMux()
	otherMux.Handle("POST /inbox/settings/guide/{id}/delete", InboxWorkspaceGuideDeleteHandler(otherDeps))
	reqX := httptest.NewRequest(http.MethodPost, "/inbox/settings/guide/"+strconv.FormatInt(cards[0].ID, 10)+"/delete", strings.NewReader(url.Values{"_csrf": {"ok"}}.Encode()))
	reqX.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recX := httptest.NewRecorder()
	otherMux.ServeHTTP(recX, reqX)
	if recX.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant card delete = %d, want 404", recX.Code)
	}

	// Owner delete succeeds.
	reqD := httptest.NewRequest(http.MethodPost, "/inbox/settings/guide/"+strconv.FormatInt(cards[0].ID, 10)+"/delete", strings.NewReader(url.Values{"_csrf": {"ok"}}.Encode()))
	reqD.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recD := httptest.NewRecorder()
	mux.ServeHTTP(recD, reqD)
	cards3, _ := store.ListWorkspaceGuideCards(ctx, ownerID)
	if len(cards3) != 0 {
		t.Fatalf("cards after owner delete = %+v, want empty", cards3)
	}
}

func TestInboxEventsSSEIsolation(t *testing.T) {
	broker := NewBroker()
	st := newFakeStore()
	d := testDeps(st, nil, "ultra")
	d.Broker = broker

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/inbox/events", nil).WithContext(ctx)
	rec := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		InboxEventsHandler(d).ServeHTTP(rec, req)
		close(done)
	}()

	time.Sleep(30 * time.Millisecond)
	broker.Publish(999, Event{Type: "thread_updated", ThreadID: 99, Unread: 5}) // foreign owner: must NOT appear
	broker.Publish(ownerID, Event{Type: "draft_ready", ThreadID: 1, Unread: 2})
	time.Sleep(30 * time.Millisecond)
	cancel()
	<-done

	body := rec.Body.String()
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}
	if !strings.Contains(body, `"type":"connected"`) || !strings.Contains(body, `"type":"draft_ready"`) {
		t.Fatalf("SSE body missing expected events: %s", body)
	}
	if strings.Contains(body, `"thread_id":99`) {
		t.Fatalf("SSE leaked foreign tenant event: %s", body)
	}
}
