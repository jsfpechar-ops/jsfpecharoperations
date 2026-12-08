package inbox

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/statemachine"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

const ownerID int64 = 7

var fixedNow = time.Date(2026, 12, 8, 19, 0, 0, 0, time.UTC)

type guideCall struct {
	owner int64
	apt   *int64
	card  ai.DistillGuideProposal
}

// fakeStore mirrors the PGStore owner scoping and state-machine rules in memory.
type fakeStore struct {
	mu      sync.Mutex
	threads map[int64]Thread
	owners  map[int64]int64
	msgs    map[int64][]Message
	apts    map[int64]int64
	guides  []guideCall
	nextID  int64
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		threads: map[int64]Thread{}, owners: map[int64]int64{}, msgs: map[int64][]Message{},
		apts: map[int64]int64{5: ownerID, 9: 99},
	}
}

func (f *fakeStore) ListThreads(_ context.Context, owner int64, filter string) ([]Thread, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Thread
	for id, t := range f.threads {
		if f.owners[id] != owner || (filter == "inquiries" && !t.IsInquiry) || (filter == "needs_me" && !t.NeedsHost) {
			continue
		}
		out = append(out, t)
	}
	return out, nil
}

func (f *fakeStore) GetThread(_ context.Context, owner, id int64) (Thread, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.threads[id]
	if !ok || f.owners[id] != owner {
		return Thread{}, ErrThreadNotFound
	}
	return t, nil
}

func (f *fakeStore) ListMessages(_ context.Context, owner, id int64) ([]Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.owners[id] != owner {
		return nil, nil
	}
	return append([]Message(nil), f.msgs[id]...), nil
}

func (f *fakeStore) LinkThreadToBooking(_ context.Context, owner, id, reservationID int64, _ string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.threads[id]
	if !ok || f.owners[id] != owner || t.ReservationID != nil {
		return false, nil
	}
	t.ReservationID = &reservationID
	t.IsInquiry = false
	f.threads[id] = t
	return true, nil
}

func (f *fakeStore) TransitionMessageState(_ context.Context, owner, msgID int64, from, to, _ string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for tid, list := range f.msgs {
		for i := range list {
			if list[i].ID != msgID || f.owners[tid] != owner {
				continue
			}
			if list[i].State != from || !statemachine.Allowed("inbox_message.state", from, to) {
				return false, nil
			}
			list[i].State = to
			f.msgs[tid] = list
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeStore) InsertDraft(_ context.Context, owner, threadID int64, body, kind, sources, _ string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.owners[threadID] != owner {
		return 0, ErrThreadNotFound
	}
	f.nextID++
	f.msgs[threadID] = append(f.msgs[threadID], Message{ID: f.nextID, ThreadID: threadID, Sender: "leon",
		Body: body, State: "draft", LeonKind: kind, SourcesJSON: sources})
	return f.nextID, nil
}

func (f *fakeStore) SaveGuideCard(_ context.Context, owner int64, apt *int64, card ai.DistillGuideProposal, _ string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if apt != nil && f.apts[*apt] != owner {
		return 0, ErrThreadNotFound
	}
	f.guides = append(f.guides, guideCall{owner: owner, apt: apt, card: card})
	return int64(len(f.guides)), nil
}

func (f *fakeStore) addThread(t Thread, owner int64) {
	f.threads[t.ID] = t
	f.owners[t.ID] = owner
}

func (f *fakeStore) addMessage(threadID int64, m Message) {
	f.nextID++
	m.ID = f.nextID
	m.ThreadID = threadID
	f.msgs[threadID] = append(f.msgs[threadID], m)
}

func (f *fakeStore) state(msgID int64) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, list := range f.msgs {
		for _, m := range list {
			if m.ID == msgID {
				return m.State
			}
		}
	}
	return ""
}

type fakeSender struct {
	mu    sync.Mutex
	calls int
	err   error
}

func (s *fakeSender) SendThreadMessage(_ context.Context, _, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	return s.err
}

func (s *fakeSender) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

type fakeDrafter struct{ d Draft }

func (f fakeDrafter) Draft(context.Context, int64, Thread, []Message) (Draft, error) {
	return f.d, nil
}

func fixtureStore() *fakeStore {
	st := newFakeStore()
	apt := int64(5)
	st.addThread(Thread{ID: 1, ApartmentID: &apt, Guest: "Eva", Channel: "ABB", IsInquiry: true, NeedsHost: true}, ownerID)
	st.addThread(Thread{ID: 2, Guest: "Other", Channel: "BDC"}, 99)
	st.addThread(Thread{ID: 3, Guest: "Nobody", Channel: "BDC"}, ownerID)
	st.addMessage(1, Message{Sender: "guest", Body: "Hi", State: "sent"})
	st.addMessage(1, Message{Sender: "leon", Body: "Draft text", State: "draft", SourcesJSON: `["c12","javascript:x"]`})
	st.addMessage(1, Message{Sender: "leon", Body: "Sending now", State: "sending"})
	st.addMessage(2, Message{Sender: "leon", Body: "Foreign", State: "draft"})
	return st
}

// draftID is the leon draft message of thread 1 in fixtureStore.
const draftID int64 = 2

func host(plan string) *session.Host {
	return &session.Host{
		Account:          session.Account{ID: 1, Username: "host@example.com"},
		Workspace:        session.Account{ID: ownerID, Username: "ws@example.com"},
		WorkspaceBilling: &session.BillingInfo{Loaded: true, Plan: plan, Status: "active"},
	}
}

func testDeps(st *fakeStore, sender ThreadSender, plan string, got *pageData) InboxDeps {
	return InboxDeps{
		Getenv: func(k string) string {
			if k == "UBYHOST_PMS_ENABLED" {
				return "1"
			}
			return ""
		},
		Now:    func() time.Time { return fixedNow },
		Login:  func(http.ResponseWriter, *http.Request, time.Time) (*session.Host, error) { return host(plan), nil },
		CSRF: func(w http.ResponseWriter, r *http.Request, _ time.Time) bool {
			if r.PostFormValue("_csrf") != "ok" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return false
			}
			return true
		},
		Store:  st,
		Sender: sender,
		Render: func(w http.ResponseWriter, _ *http.Request, _ *session.Host, data pageData) error {
			if got != nil {
				*got = data
			}
			w.WriteHeader(http.StatusOK)
			return nil
		},
	}
}

func serve(d InboxDeps, method, path string, form url.Values) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	mux.Handle("GET /inbox", InboxListHandler(d))
	mux.Handle("GET /inbox/{id}", InboxThreadHandler(d))
	mux.Handle("POST /inbox/{id}/send", InboxSendHandler(d))
	mux.Handle("POST /inbox/{id}/draft", InboxDraftHandler(d))
	mux.Handle("POST /inbox/{id}/teach", InboxTeachHandler(d))
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, path, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func sendForm(msgID string) url.Values {
	return url.Values{"_csrf": {"ok"}, "message_id": {msgID}}
}

func TestNonUltraGets404(t *testing.T) {
	for _, plan := range []string{"standard", "max"} {
		st := fixtureStore()
		sender := &fakeSender{}
		d := testDeps(st, sender, plan, nil)
		if rec := serve(d, http.MethodGet, "/inbox", nil); rec.Code != http.StatusNotFound {
			t.Fatalf("%s GET /inbox = %d, want 404", plan, rec.Code)
		}
		if rec := serve(d, http.MethodPost, "/inbox/1/send", sendForm("2")); rec.Code != http.StatusNotFound {
			t.Fatalf("%s POST send = %d, want 404", plan, rec.Code)
		}
		if sender.count() != 0 {
			t.Fatalf("%s sent %d messages, want 0", plan, sender.count())
		}
	}
}

func TestCrossTenantGets404(t *testing.T) {
	st := fixtureStore()
	sender := &fakeSender{}
	d := testDeps(st, sender, "ultra", nil)
	d.Drafter = fakeDrafter{d: Draft{Body: "x"}}
	if rec := serve(d, http.MethodGet, "/inbox/2", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("GET foreign thread = %d, want 404", rec.Code)
	}
	if rec := serve(d, http.MethodPost, "/inbox/2/send", sendForm("4")); rec.Code != http.StatusNotFound {
		t.Fatalf("POST foreign send = %d, want 404", rec.Code)
	}
	if rec := serve(d, http.MethodPost, "/inbox/2/draft", url.Values{"_csrf": {"ok"}}); rec.Code != http.StatusNotFound {
		t.Fatalf("POST foreign draft = %d, want 404", rec.Code)
	}
	if rec := serve(d, http.MethodPost, "/inbox/2/teach", url.Values{"_csrf": {"ok"}, "scope": {"all_flats"}}); rec.Code != http.StatusNotFound {
		t.Fatalf("POST foreign teach = %d, want 404", rec.Code)
	}
	if sender.count() != 0 || st.state(4) != "draft" || len(st.guides) != 0 {
		t.Fatalf("foreign write leaked: sends=%d state=%s guides=%d", sender.count(), st.state(4), len(st.guides))
	}
	if rec := serve(d, http.MethodGet, "/inbox/abc", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("GET malformed id = %d, want 404", rec.Code)
	}
}

func TestCSRFRejectsPOST(t *testing.T) {
	st := fixtureStore()
	sender := &fakeSender{}
	d := testDeps(st, sender, "ultra", nil)
	rec := serve(d, http.MethodPost, "/inbox/1/send", url.Values{"message_id": {"2"}})
	if rec.Code != http.StatusForbidden || sender.count() != 0 {
		t.Fatalf("send without csrf = %d sends=%d, want 403 and 0", rec.Code, sender.count())
	}
}

func TestSendOnceNoDoubleSend(t *testing.T) {
	st := fixtureStore()
	sender := &fakeSender{}
	d := testDeps(st, sender, "ultra", nil)
	rec := serve(d, http.MethodPost, "/inbox/1/send", sendForm("2"))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/inbox/1?notice=sent" {
		t.Fatalf("first send = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = serve(d, http.MethodPost, "/inbox/1/send", sendForm("2"))
	if rec.Header().Get("Location") != "/inbox/1?notice=conflict" {
		t.Fatalf("second send location = %q, want conflict", rec.Header().Get("Location"))
	}
	if sender.count() != 1 || st.state(draftID) != "sent" {
		t.Fatalf("sends=%d state=%s, want 1 and sent", sender.count(), st.state(draftID))
	}
}

func TestConcurrentSendsCallProviderOnce(t *testing.T) {
	st := fixtureStore()
	sender := &fakeSender{}
	d := testDeps(st, sender, "ultra", nil)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			serve(d, http.MethodPost, "/inbox/1/send", sendForm("2"))
		}()
	}
	wg.Wait()
	if sender.count() != 1 {
		t.Fatalf("provider calls = %d, want 1", sender.count())
	}
}

func TestSendRefusesSendingMessage(t *testing.T) {
	st := fixtureStore()
	sender := &fakeSender{}
	d := testDeps(st, sender, "ultra", nil)
	rec := serve(d, http.MethodPost, "/inbox/1/send", sendForm("4"))
	if rec.Header().Get("Location") != "/inbox/1?notice=conflict" || sender.count() != 0 {
		t.Fatalf("sending message: location=%q sends=%d", rec.Header().Get("Location"), sender.count())
	}
}

func TestSendProviderErrorMarksFailed(t *testing.T) {
	st := fixtureStore()
	sender := &fakeSender{err: errors.New("channex down")}
	d := testDeps(st, sender, "ultra", nil)
	rec := serve(d, http.MethodPost, "/inbox/1/send", sendForm("2"))
	if rec.Header().Get("Location") != "/inbox/1?notice=failed" || st.state(draftID) != "failed" {
		t.Fatalf("location=%q state=%s, want failed", rec.Header().Get("Location"), st.state(draftID))
	}
}

func TestLinkThreadToBookingOnce(t *testing.T) {
	st := fixtureStore()
	ctx := context.Background()
	if ok, _ := st.LinkThreadToBooking(ctx, ownerID, 1, 555, "t"); !ok {
		t.Fatal("first link should succeed for an unlinked inquiry")
	}
	if ok, _ := st.LinkThreadToBooking(ctx, ownerID, 1, 556, "t"); ok {
		t.Fatal("second link should be refused once linked")
	}
	if ok, _ := st.LinkThreadToBooking(ctx, ownerID, 2, 557, "t"); ok {
		t.Fatal("linking a foreign thread should be refused")
	}
	if !strings.Contains(sqlLinkThread, "reservation_id IS NULL") || !strings.Contains(sqlLinkThread, "owner_user_id = $1") {
		t.Fatal("link query must guard reservation_id IS NULL and owner")
	}
}

func TestSaveGuideCardScopes(t *testing.T) {
	st := fixtureStore()
	d := testDeps(st, &fakeSender{}, "ultra", nil)
	topic := ai.GuideTopics()[0]
	form := url.Values{"_csrf": {"ok"}, "topic": {topic}, "title": {"Parking"}, "steps": {"Park in the yard"}, "scope": {"this_flat"}}
	if rec := serve(d, http.MethodPost, "/inbox/1/teach", form); rec.Header().Get("Location") != "/inbox/1?notice=saved" {
		t.Fatalf("this_flat save location = %q", rec.Header().Get("Location"))
	}
	form.Set("scope", "all_flats")
	serve(d, http.MethodPost, "/inbox/1/teach", form)
	if len(st.guides) != 2 || st.guides[0].apt == nil || *st.guides[0].apt != 5 || st.guides[1].apt != nil {
		t.Fatalf("guide scopes wrong: %+v", st.guides)
	}
	form.Set("topic", "not-a-topic")
	if rec := serve(d, http.MethodPost, "/inbox/1/teach", form); rec.Header().Get("Location") != "/inbox/1?notice=invalid" {
		t.Fatalf("invalid topic location = %q", rec.Header().Get("Location"))
	}
	form.Set("topic", topic)
	form.Set("scope", "this_flat")
	if rec := serve(d, http.MethodPost, "/inbox/3/teach", form); rec.Header().Get("Location") != "/inbox/3?notice=no_apartment" {
		t.Fatalf("no-apartment location = %q", rec.Header().Get("Location"))
	}
	if len(st.guides) != 2 {
		t.Fatalf("guides = %d, want 2", len(st.guides))
	}
}

func TestDraftStoresSourcesAndThreadShowsChips(t *testing.T) {
	st := fixtureStore()
	var got pageData
	d := testDeps(st, &fakeSender{}, "ultra", &got)
	d.Drafter = fakeDrafter{d: Draft{Body: "Check-in at 15:00", Kind: "checkin", Sources: []string{"c12"}}}
	if rec := serve(d, http.MethodPost, "/inbox/1/draft", url.Values{"_csrf": {"ok"}}); rec.Header().Get("Location") != "/inbox/1?notice=drafted" {
		t.Fatalf("draft location = %q", rec.Header().Get("Location"))
	}
	serve(d, http.MethodGet, "/inbox/1", nil)
	if got.Active == nil || got.Active.Draft == nil {
		t.Fatal("thread page has no Leon draft")
	}
	if n := len(got.Active.Draft.Sources); n != 1 || got.Active.Draft.Sources[0].Href != "/guide#c12" {
		t.Fatalf("chips = %+v, want only c12", got.Active.Draft.Sources)
	}
	if got.Active.Draft.SendPath != "/inbox/1/send" {
		t.Fatalf("send path = %q", got.Active.Draft.SendPath)
	}
}

func TestListFilterNormalizes(t *testing.T) {
	st := fixtureStore()
	var got pageData
	d := testDeps(st, &fakeSender{}, "ultra", &got)
	serve(d, http.MethodGet, "/inbox?filter=bogus", nil)
	if got.Filter != "needs_me" {
		t.Fatalf("bogus filter = %q, want needs_me", got.Filter)
	}
	serve(d, http.MethodGet, "/inbox?filter=inquiries", nil)
	if got.Filter != "inquiries" || len(got.Threads) != 1 || got.Threads[0].Href != "/inbox/1" {
		t.Fatalf("inquiries page = %q %+v", got.Filter, got.Threads)
	}
}

func TestI18nParityAndNoDashes(t *testing.T) {
	var cat map[string]map[string]string
	if err := json.Unmarshal(inboxI18nJSON, &cat); err != nil {
		t.Fatalf("i18n json: %v", err)
	}
	cs, en := cat["cs"], cat["en"]
	if len(cs) == 0 || len(cs) != len(en) {
		t.Fatalf("parity: cs=%d en=%d", len(cs), len(en))
	}
	for k, v := range cs {
		if _, ok := en[k]; !ok {
			t.Errorf("key %q missing in en", k)
		}
		checkNoDashes(t, "cs "+k, v)
	}
	for k, v := range en {
		if _, ok := cs[k]; !ok {
			t.Errorf("key %q missing in cs", k)
		}
		checkNoDashes(t, "en "+k, v)
	}
}

func checkNoDashes(t *testing.T, where, s string) {
	t.Helper()
	if strings.ContainsAny(s, "\u2014\u2013") {
		t.Errorf("em or en dash in %s", where)
	}
}

var hexColor = regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`)

func TestTemplateAndCSSRules(t *testing.T) {
	tmpl, err := inboxTemplateFS.ReadFile("templates/inbox.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	src := string(tmpl)
	if strings.Contains(src, "<style") || strings.Contains(src, " style=") {
		t.Error("template has an inline style")
	}
	checkNoDashes(t, "template", src)
	css, err := os.ReadFile("../../../../static/pms-inbox.css")
	if err != nil {
		t.Fatal(err)
	}
	if hexColor.Match(css) || strings.Contains(string(css), "rgb(") || strings.Contains(string(css), "hsl(") {
		t.Error("css has a raw color")
	}
	if strings.Contains(string(css), "@media (prefers-color-scheme") {
		t.Error("css must be light mode only")
	}
	checkNoDashes(t, "css", string(css))
}

func TestQueriesAreOwnerScoped(t *testing.T) {
	queries := map[string]string{
		"listThreads": sqlListThreadsPrefix, "getThread": sqlGetThread, "listMessages": sqlListMessages,
		"link": sqlLinkThread, "transition": sqlTransition, "insertDraft": sqlInsertDraft, "saveGuide": sqlSaveGuideCard,
	}
	for name, q := range queries {
		if !strings.Contains(q, "owner_user_id = $") || !strings.Contains(q, "$1") {
			t.Errorf("query %s is not owner scoped", name)
		}
	}
}
