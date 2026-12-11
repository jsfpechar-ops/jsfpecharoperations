package inbox

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

// guideImportFake adds the listing import reads and the promote write to the
// Guide settings fake. Apartment 5 holds one draft (parking), one reviewed
// check-in card and a done house-rules card.
type guideImportFake struct {
	*guideSettingsFake
	upserted []WorkspaceGuideCard
}

func (f *guideImportFake) ListGuideApartments(context.Context, int64) ([]GuideApartmentOption, error) {
	return []GuideApartmentOption{{ID: 5, Name: "Loft Vinohrady"}, {ID: 6, Name: "Studio Karlín"}}, nil
}

func (f *guideImportFake) ListApartmentGuideItems(_ context.Context, _, apt int64) ([]ApartmentGuideItem, error) {
	if apt != 5 {
		return nil, nil
	}
	return []ApartmentGuideItem{
		{ID: 41, ApartmentID: 5, Kind: "parking", Topic: "arrival", State: "check", Source: "booking", Location: "Ulice", Steps: "Modrá zóna"},
		{ID: 42, ApartmentID: 5, Kind: "checkin", Topic: "arrival", State: "check", Source: "airbnb", Steps: "Od 15:00"},
		{ID: 43, ApartmentID: 5, Kind: "house_rules", Topic: "rules", State: "done", Source: "host", Steps: "Klid od 22:00"},
		{ID: 44, ApartmentID: 5, Kind: "wifi", Topic: "wifi", State: "missing", Source: "host"},
	}, nil
}

func (f *guideImportFake) GetApartmentGuideItem(_ context.Context, _, itemID int64) (ApartmentGuideItem, bool, error) {
	if itemID == 41 {
		return ApartmentGuideItem{ID: 41, ApartmentID: 5, Kind: "parking", Topic: "arrival", State: "check", Source: "booking", Location: "Ulice", Steps: "Modrá zóna", WatchOut: "Platba v aplikaci"}, true, nil
	}
	if itemID == 45 {
		return ApartmentGuideItem{ID: 45, ApartmentID: 5, Kind: "custom", Topic: "rooms", Title: "Sušička na balkoně", Steps: "Na balkoně, zapojena v zásuvce.", State: "check", Source: "ai"}, true, nil
	}
	return ApartmentGuideItem{}, false, nil
}

func (f *guideImportFake) UpsertWorkspaceGuideCard(_ context.Context, _ int64, card WorkspaceGuideCard, _ string) (int64, error) {
	f.upserted = append(f.upserted, card)
	return 99, nil
}

func (f *guideImportFake) ListWorkspaceGuideCards(context.Context, int64) ([]WorkspaceGuideCard, error) {
	return f.cards, nil
}

type fakeGuideImporter struct {
	mode  ai.ListingImportMode
	err   error
	calls []string
}

func (f *fakeGuideImporter) Mode() ai.ListingImportMode { return f.mode }

func (f *fakeGuideImporter) Request(_ context.Context, owner, apt int64, raw string, _ time.Time) (ai.ListingImportMode, error) {
	f.calls = append(f.calls, raw)
	if owner != ownerID || apt != 5 {
		return f.mode, errors.New("unexpected owner or apartment")
	}
	return f.mode, f.err
}

func guideImportMux(d InboxDeps) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("POST /inbox/settings/guide/import", InboxGuideImportPostHandler(d))
	mux.Handle("POST /inbox/settings/guide/{id}/promote", InboxGuidePromoteHandler(d))
	return mux
}

func postForm(mux *http.ServeMux, path string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func redirectOf(t *testing.T, rec *httptest.ResponseRecorder) *url.URL {
	t.Helper()
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status %d, want 303; body %q", rec.Code, rec.Body.String())
	}
	u, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("location: %v", err)
	}
	return u
}

func importForm(apt, link string) url.Values {
	return url.Values{"_csrf": {"ok"}, "apartment_id": {apt}, "url": {link}}
}

func TestGuideImportPostNoticesByOutcome(t *testing.T) {
	cases := []struct {
		name   string
		mode   ai.ListingImportMode
		err    error
		notice string
	}{
		{"apify queued", ai.ListingImportApify, nil, "guide_import_queued"},
		{"mock seeded", ai.ListingImportMock, nil, "guide_import_mock"},
		{"off", ai.ListingImportOff, ai.ErrListingImportOff, "guide_import_off"},
		{"bad link", ai.ListingImportApify, ai.ErrListingImportLink, "guide_import_link"},
		{"busy", ai.ListingImportApify, ai.ErrListingImportBusy, "guide_import_busy"},
		{"plan", ai.ListingImportApify, ai.ErrListingImportPlan, "guide_import_plan"},
		{"refused", ai.ListingImportApify, ai.ErrListingImportRefused, "guide_import_refused"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := fixtureStore()
			d := testDeps(base, &fakeSender{}, "ultra")
			imp := &fakeGuideImporter{mode: tc.mode, err: tc.err}
			d.GuideImport = imp
			rec := postForm(guideImportMux(d), "/inbox/settings/guide/import", importForm("5", "https://www.airbnb.com/rooms/12345"))
			u := redirectOf(t, rec)
			if got := u.Query().Get("notice"); got != tc.notice {
				t.Errorf("notice = %q, want %q", got, tc.notice)
			}
			if u.Query().Get("tab") != "guide" || u.Query().Get("apt_id") != "5" {
				t.Errorf("redirect %s must keep tab=guide and apt_id=5", u)
			}
			if len(imp.calls) != 1 || imp.calls[0] != "https://www.airbnb.com/rooms/12345" {
				t.Errorf("importer calls = %v", imp.calls)
			}
		})
	}
}

func TestGuideImportPostWithoutImporterIsOff(t *testing.T) {
	d := testDeps(fixtureStore(), &fakeSender{}, "ultra")
	rec := postForm(guideImportMux(d), "/inbox/settings/guide/import", importForm("5", "https://www.booking.com/hotel/cz/x.html"))
	if got := redirectOf(t, rec).Query().Get("notice"); got != "guide_import_off" {
		t.Fatalf("notice = %q, want guide_import_off", got)
	}
}

func TestGuideImportPostRejectsBadApartmentIDWithoutCallingImporter(t *testing.T) {
	d := testDeps(fixtureStore(), &fakeSender{}, "ultra")
	imp := &fakeGuideImporter{mode: ai.ListingImportApify}
	d.GuideImport = imp
	for _, apt := range []string{"", "0", "-3", "abc"} {
		rec := postForm(guideImportMux(d), "/inbox/settings/guide/import", importForm(apt, "https://www.airbnb.com/rooms/1"))
		if got := redirectOf(t, rec).Query().Get("notice"); got != "invalid" {
			t.Errorf("apartment %q: notice = %q, want invalid", apt, got)
		}
	}
	if len(imp.calls) != 0 {
		t.Fatalf("importer was called for an invalid apartment: %v", imp.calls)
	}
}

func TestGuideImportPostNeedsCSRF(t *testing.T) {
	d := testDeps(fixtureStore(), &fakeSender{}, "ultra")
	imp := &fakeGuideImporter{mode: ai.ListingImportApify}
	d.GuideImport = imp
	form := importForm("5", "https://www.airbnb.com/rooms/1")
	form.Set("_csrf", "stale")
	rec := postForm(guideImportMux(d), "/inbox/settings/guide/import", form)
	if rec.Code == http.StatusSeeOther {
		t.Fatalf("POST without a valid CSRF token was accepted: %s", rec.Header().Get("Location"))
	}
	if len(imp.calls) != 0 {
		t.Fatalf("importer ran without CSRF: %v", imp.calls)
	}
}

func guideImportTabData(t *testing.T, target string, cards []WorkspaceGuideCard) settingsPageData {
	t.Helper()
	base := fixtureStore()
	d := testDeps(base, &fakeSender{}, "ultra")
	d.Store = &guideImportFake{guideSettingsFake: &guideSettingsFake{fakeStore: base, cards: cards}}
	d.GuideImport = &fakeGuideImporter{mode: ai.ListingImportMock}
	var got settingsPageData
	d.RenderSettings = func(w http.ResponseWriter, _ *http.Request, _ *session.Host, data settingsPageData) error {
		got = data
		w.WriteHeader(http.StatusOK)
		return nil
	}
	rec := httptest.NewRecorder()
	InboxSettingsPageHandler(d).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("%s: status %d", target, rec.Code)
	}
	return got
}

func TestGuideImportPanelPicksApartmentAndBuildsChecklist(t *testing.T) {
	data := guideImportTabData(t, "/inbox/settings?tab=guide&apt_id=5&lang=cs", nil)
	p := data.GuideImport
	if p.Mode != "mock" {
		t.Errorf("mode = %q, want mock", p.Mode)
	}
	if len(p.Apartments) != 2 || p.ApartmentID != 5 {
		t.Fatalf("apartments = %d, selected = %d", len(p.Apartments), p.ApartmentID)
	}
	want := map[string]string{
		"inbox.settings.guide.must_have.wifi":               "missing",
		"inbox.settings.guide.must_have.keys":               "missing",
		"inbox.settings.guide.must_have.parking":            "review",
		"inbox.settings.guide.must_have.checkin":            "review",
		"inbox.settings.guide.must_have.kitchen_appliances": "missing",
		"inbox.settings.guide.must_have.house_rules":        "done",
	}
	if len(p.MustHave) != len(want) {
		t.Fatalf("checklist rows = %d, want %d", len(p.MustHave), len(want))
	}
	for _, row := range p.MustHave {
		if want[row.LabelKey] != row.State {
			t.Errorf("%s state = %q, want %q", row.LabelKey, row.State, want[row.LabelKey])
		}
		if !strings.HasPrefix(row.Href, "/apartments/5/guide") {
			t.Errorf("%s href = %q", row.LabelKey, row.Href)
		}
	}
	if len(p.Drafts) != 2 {
		t.Fatalf("drafts = %d, want 2 (parking and checkin in check state)", len(p.Drafts))
	}
	if p.Drafts[0].Title != "Parkování" || p.Drafts[0].Promoted {
		t.Errorf("first draft = %+v", p.Drafts[0])
	}
}

func TestGuideImportPanelMarksDraftsAlreadyInWorkspace(t *testing.T) {
	cards := []WorkspaceGuideCard{{ID: 7, Topic: "arrival", Title: "  parkování ", Steps: "x", Visibility: "booked"}}
	data := guideImportTabData(t, "/inbox/settings?tab=guide&apt_id=5&lang=cs", cards)
	for _, d := range data.GuideImport.Drafts {
		if d.Title == "Parkování" && !d.Promoted {
			t.Errorf("parking draft should be marked promoted when a workspace card has the same title")
		}
		if d.Title != "Parkování" && d.Promoted {
			t.Errorf("draft %q wrongly marked promoted", d.Title)
		}
	}
}

func TestGuideImportPanelFallsBackToFirstApartment(t *testing.T) {
	data := guideImportTabData(t, "/inbox/settings?tab=guide&apt_id=999", nil)
	if data.GuideImport.ApartmentID != 5 {
		t.Fatalf("unknown apt_id should fall back to the first apartment, got %d", data.GuideImport.ApartmentID)
	}
}

func TestGuideImportPanelWithoutStoreStillRenders(t *testing.T) {
	data := guideTabData(t, nil, "/inbox/settings?tab=guide")
	if data.GuideImport.Mode != "off" {
		t.Errorf("mode without importer = %q, want off", data.GuideImport.Mode)
	}
	if len(data.GuideImport.Apartments) != 0 || len(data.GuideImport.Drafts) != 0 {
		t.Errorf("store without GuideImportStore should show no apartments or drafts")
	}
}

func TestGuidePromoteCopiesDraftToWorkspace(t *testing.T) {
	base := fixtureStore()
	d := testDeps(base, &fakeSender{}, "ultra")
	store := &guideImportFake{guideSettingsFake: &guideSettingsFake{fakeStore: base}}
	d.Store = store
	rec := postForm(guideImportMux(d), "/inbox/settings/guide/41/promote?lang=cs", url.Values{"_csrf": {"ok"}})
	u := redirectOf(t, rec)
	if got := u.Query().Get("notice"); got != "guide_promoted" {
		t.Fatalf("notice = %q, want guide_promoted", got)
	}
	if u.Query().Get("apt_id") != "5" {
		t.Errorf("redirect should keep the apartment, got %s", u)
	}
	if len(store.upserted) != 1 {
		t.Fatalf("upserts = %d, want 1", len(store.upserted))
	}
	got := store.upserted[0]
	if got.Title != "Parkování" || got.Topic != "arrival" || got.Steps != "Modrá zóna" || got.WatchOut != "Platba v aplikaci" || got.Visibility != "booked" {
		t.Errorf("promoted card = %+v", got)
	}
}

func TestGuidePromoteUsesCustomTitleAsIs(t *testing.T) {
	base := fixtureStore()
	d := testDeps(base, &fakeSender{}, "ultra")
	store := &guideImportFake{guideSettingsFake: &guideSettingsFake{fakeStore: base}}
	d.Store = store
	rec := postForm(guideImportMux(d), "/inbox/settings/guide/45/promote?lang=cs", url.Values{"_csrf": {"ok"}})
	if got := redirectOf(t, rec).Query().Get("notice"); got != "guide_promoted" {
		t.Fatalf("notice = %q", got)
	}
	if len(store.upserted) != 1 || store.upserted[0].Title != "Sušička na balkoně" {
		t.Fatalf("custom card not promoted with its own title: %+v", store.upserted)
	}
}

func TestGuidePromoteRefusesDuplicateTitle(t *testing.T) {
	base := fixtureStore()
	d := testDeps(base, &fakeSender{}, "ultra")
	store := &guideImportFake{guideSettingsFake: &guideSettingsFake{fakeStore: base, cards: []WorkspaceGuideCard{{ID: 1, Topic: "arrival", Title: "Parkování", Steps: "x"}}}}
	d.Store = store
	rec := postForm(guideImportMux(d), "/inbox/settings/guide/41/promote?lang=cs", url.Values{"_csrf": {"ok"}})
	if got := redirectOf(t, rec).Query().Get("notice"); got != "guide_promote_exists" {
		t.Fatalf("notice = %q, want guide_promote_exists", got)
	}
	if len(store.upserted) != 0 {
		t.Fatalf("duplicate card was written: %+v", store.upserted)
	}
}

func TestGuidePromoteUnknownItemIsNotFound(t *testing.T) {
	base := fixtureStore()
	d := testDeps(base, &fakeSender{}, "ultra")
	d.Store = &guideImportFake{guideSettingsFake: &guideSettingsFake{fakeStore: base}}
	rec := postForm(guideImportMux(d), "/inbox/settings/guide/404/promote?lang=cs", url.Values{"_csrf": {"ok"}})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404", rec.Code)
	}
}

func TestGuideImportTabTemplateKeepsManualFormCollapsed(t *testing.T) {
	tmpl, err := inboxTemplateFS.ReadFile("templates/inbox_settings.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	s := string(tmpl)
	for _, want := range []string{
		`action="/inbox/settings/guide/import"`,
		`name="apartment_id"`,
		`action="/inbox/settings/guide/{{.ID}}/promote"`,
		`<details class="inbox-guide-more"`,
		`{{t "inbox.settings.guide.manual.more"}}`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("guide tab template lacks %s", want)
		}
	}
	if strings.Contains(s, "style=") {
		t.Error("guide tab template must not use inline style attributes")
	}
	if i, j := strings.Index(s, `<details class="inbox-guide-more"`), strings.Index(s, `name="topic"`); i < 0 || j < i {
		t.Error("the manual form must sit inside the collapsed details block")
	}
}

func TestGuideImportCSSUsesTokensOnly(t *testing.T) {
	css, err := os.ReadFile("../../../../static/pms-inbox.css")
	if err != nil {
		t.Fatal(err)
	}
	s := string(css)
	start := strings.Index(s, ".inbox-guide-pick")
	if start < 0 {
		t.Fatal("guide import CSS block missing")
	}
	end := strings.Index(s[start:], "/* Mobile first")
	if end < 0 {
		t.Fatal("end of the guide CSS block not found")
	}
	block := s[start : start+end]
	if hexColor.MatchString(block) {
		t.Error("guide import CSS uses a raw hex colour")
	}
}
