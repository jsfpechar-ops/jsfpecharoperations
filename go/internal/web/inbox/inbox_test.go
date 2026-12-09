package inbox

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

// probeSender records the message state seen by the provider call.
type probeSender struct {
	fakeSender
	st   *fakeStore
	seen string
}

func (p *probeSender) SendThreadMessage(ctx context.Context, th, body string) error {
	p.seen = p.st.state(draftID)
	return p.fakeSender.SendThreadMessage(ctx, th, body)
}

func serve(d InboxDeps, method, path string, form url.Values) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	mux.Handle("GET /inbox", InboxListHandler(d))
	mux.Handle("GET /inbox/{id}", InboxThreadHandler(d))
	mux.Handle("POST /inbox/{id}/send", InboxSendHandler(d))
	mux.Handle("POST /inbox/{id}/draft", InboxDraftHandler(d))
	mux.Handle("POST /inbox/{id}/teach", InboxTeachHandler(d))
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func sendForm(msgID string) url.Values {
	return url.Values{"_csrf": {"ok"}, "message_id": {msgID}}
}

func TestNonUltraGets404(t *testing.T) {
	for _, plan := range []string{"standard", "max"} {
		sender := &fakeSender{}
		d := testDeps(fixtureStore(), sender, plan)
		if rec := serve(d, http.MethodGet, "/inbox", nil); rec.Code != http.StatusNotFound {
			t.Fatalf("%s GET /inbox = %d, want 404", plan, rec.Code)
		}
		if rec := serve(d, http.MethodPost, "/inbox/1/send", sendForm("2")); rec.Code != http.StatusNotFound || sender.count() != 0 {
			t.Fatalf("%s POST send = %d sends=%d, want 404 and 0", plan, rec.Code, sender.count())
		}
	}
}

func TestCrossTenantGets404(t *testing.T) {
	st := fixtureStore()
	sender := &fakeSender{}
	d := testDeps(st, sender, "ultra")
	cases := []struct {
		method, path string
		form         url.Values
	}{
		{http.MethodGet, "/inbox/2", nil},
		{http.MethodGet, "/inbox/abc", nil},
		{http.MethodPost, "/inbox/2/send", sendForm("4")},
		{http.MethodPost, "/inbox/2/draft", url.Values{"_csrf": {"ok"}}},
		{http.MethodPost, "/inbox/2/teach", url.Values{"_csrf": {"ok"}, "scope": {"all_flats"}}},
	}
	for _, c := range cases {
		if rec := serve(d, c.method, c.path, c.form); rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s = %d, want 404", c.method, c.path, rec.Code)
		}
	}
	if sender.count() != 0 || st.state(4) != "draft" || len(st.guides) != 0 {
		t.Fatalf("foreign write leaked: sends=%d state=%s guides=%d", sender.count(), st.state(4), len(st.guides))
	}
}

func TestCSRFRejectsPOST(t *testing.T) {
	sender := &fakeSender{}
	d := testDeps(fixtureStore(), sender, "ultra")
	rec := serve(d, http.MethodPost, "/inbox/1/send", url.Values{"message_id": {"2"}})
	if rec.Code != http.StatusForbidden || sender.count() != 0 {
		t.Fatalf("send without csrf = %d sends=%d, want 403 and 0", rec.Code, sender.count())
	}
}

// The provider runs after the draft is claimed as "sending" and the message ends
// "sent". A second submit finds it claimed and never reaches the provider.
func TestSendCallsProviderAfterClaimOnce(t *testing.T) {
	st := fixtureStore()
	// Clear the fixture's pre-existing in-flight message 3 so the unresolved-send
	// lock is not active when testing normal draft claim & send.
	_, _ = st.TransitionMessageState(context.Background(), ownerID, 3, "sending", "sent", "2026-12-08T19:00:00Z")
	sender := &probeSender{st: st}
	d := testDeps(st, sender, "ultra")
	rec := serve(d, http.MethodPost, "/inbox/1/send", sendForm("2"))
	if rec.Header().Get("Location") != "/inbox/1?notice=sent" || sender.seen != "sending" || st.state(draftID) != "sent" {
		t.Fatalf("first send location=%q seen=%q state=%s", rec.Header().Get("Location"), sender.seen, st.state(draftID))
	}
	rec = serve(d, http.MethodPost, "/inbox/1/send", sendForm("2"))
	if rec.Header().Get("Location") != "/inbox/1?notice=conflict" || sender.count() != 1 {
		t.Fatalf("second send location=%q calls=%d, want conflict and 1 call", rec.Header().Get("Location"), sender.count())
	}
}

// Message 3 is the "sending" message and message 1 is the guest message in state "sent".
func TestSendRefusesSendingAndSentMessages(t *testing.T) {
	st := fixtureStore()
	sender := &fakeSender{}
	d := testDeps(st, sender, "ultra")
	for _, id := range []string{"3", "1"} {
		if rec := serve(d, http.MethodPost, "/inbox/1/send", sendForm(id)); rec.Header().Get("Location") != "/inbox/1?notice=conflict" {
			t.Fatalf("message %s location=%q, want conflict", id, rec.Header().Get("Location"))
		}
	}
	if sender.count() != 0 || st.state(3) != "sending" || st.state(1) != "sent" {
		t.Fatalf("sends=%d states=%s/%s, want 0 and untouched", sender.count(), st.state(3), st.state(1))
	}
}

func TestLinkThreadToBookingOwnershipAndOnce(t *testing.T) {
	st := fixtureStore()
	ctx := context.Background()
	if ok, _ := st.LinkThreadToBooking(ctx, ownerID, 1, 900, "t"); ok {
		t.Fatal("linking to another owner's reservation must be refused")
	}
	if ok, _ := st.LinkThreadToBooking(ctx, ownerID, 1, 555, "t"); !ok {
		t.Fatal("first link should succeed for an unlinked inquiry")
	}
	if ok, _ := st.LinkThreadToBooking(ctx, ownerID, 1, 555, "t"); ok {
		t.Fatal("second link should be refused once linked")
	}
	if ok, _ := st.LinkThreadToBooking(ctx, ownerID, 2, 555, "t"); ok {
		t.Fatal("linking a foreign thread should be refused")
	}
	for _, want := range []string{"reservation_id IS NULL", "owner_user_id = $1", "a.owner_user_id = $1"} {
		if !strings.Contains(sqlLinkThread, want) {
			t.Fatalf("link query lacks %q", want)
		}
	}
}

func TestSaveGuideCardScopes(t *testing.T) {
	st := fixtureStore()
	d := testDeps(st, &fakeSender{}, "ultra")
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
}

func checkNoDashes(t *testing.T, where, s string) {
	t.Helper()
	if strings.ContainsAny(s, "\u2014\u2013") {
		t.Errorf("em or en dash in %s", where)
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

var hexColor = regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`)

func TestTemplateAndCSSRules(t *testing.T) {
	for _, name := range []string{"templates/inbox.tmpl", "templates/inbox_empty.tmpl", "templates/inbox_settings.tmpl"} {
		tmpl, err := inboxTemplateFS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		src := string(tmpl)
		if strings.Contains(src, "<style") || strings.Contains(src, " style=") || hexColor.MatchString(src) {
			t.Errorf("%s has an inline style or a raw hex color", name)
		}
		checkNoDashes(t, name, src)
		if n := strings.Count(src, "ui-btn-primary"); n > 1 {
			t.Errorf("%s has %d ui-btn-primary, want at most 1", name, n)
		}
	}
	css, err := os.ReadFile("../../../../static/pms-inbox.css")
	if err != nil {
		t.Fatal(err)
	}
	s := string(css)
	if hexColor.MatchString(s) || strings.Contains(s, "rgb(") || strings.Contains(s, "hsl(") || strings.Contains(s, "@media (prefers-color-scheme") {
		t.Error("css has a raw color or a dark-mode query")
	}
	checkNoDashes(t, "css", s)
}

func TestDesignSystemInvariants(t *testing.T) {
	tmpl, err := inboxTemplateFS.ReadFile("templates/inbox.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	src := string(tmpl)
	if !strings.Contains(src, `{{define "inbox.head"}}<link rel="stylesheet" href="/static/pms-inbox.css`) {
		t.Error("inbox.head stylesheet slot missing")
	}
	if n := strings.Count(src, "ui-btn-primary"); n > 1 {
		t.Errorf("inbox has %d ui-btn-primary, want at most 1", n)
	}
	files, err := filepath.Glob("../../../../static/pms-*.css")
	if err != nil || len(files) == 0 {
		t.Fatalf("no static/pms-*.css found: %v", err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if s := string(raw); strings.Contains(s, "var(--acc)") || hexColor.MatchString(s) {
			t.Errorf("%s has var(--acc) or a raw hex colour", f)
		}
	}
}
