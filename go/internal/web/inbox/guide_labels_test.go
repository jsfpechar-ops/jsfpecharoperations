package inbox

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

// guideSettingsFake adds the workspace settings and policy reads to the
// in-memory store, so the Guide tab handler can render with seeded cards.
type guideSettingsFake struct {
	*fakeStore
	cards []WorkspaceGuideCard
}

func (f *guideSettingsFake) GetLeonSettings(context.Context, int64) (ai.WorkspaceLeonTone, error) {
	return ai.WorkspaceLeonTone{}, nil
}

func (f *guideSettingsFake) SaveLeonSettings(context.Context, int64, ai.WorkspaceLeonTone, string) error {
	return nil
}

func (f *guideSettingsFake) ListWorkspaceGuideCards(context.Context, int64) ([]WorkspaceGuideCard, error) {
	return f.cards, nil
}

func (f *guideSettingsFake) UpsertWorkspaceGuideCard(context.Context, int64, WorkspaceGuideCard, string) (int64, error) {
	return 0, nil
}

func (f *guideSettingsFake) DeleteWorkspaceGuideCard(context.Context, int64, int64) (bool, error) {
	return false, nil
}

func (f *guideSettingsFake) ListPropertyJourneySettings(context.Context, int64) ([]PropertyJourneySetting, error) {
	return nil, nil
}

func (f *guideSettingsFake) SavePropertyJourneySettings(context.Context, int64, []PropertyJourneySetting, string) error {
	return nil
}

func (f *guideSettingsFake) GetLeonPolicy(context.Context, int64, *int64) (ai.LeonAutonomyPolicy, error) {
	return ai.LeonAutonomyPolicy{}, nil
}

func (f *guideSettingsFake) SaveLeonPolicy(context.Context, int64, *int64, ai.LeonAutonomyPolicy, string) error {
	return nil
}

func (f *guideSettingsFake) LogLeonCorrection(context.Context, int64, *int64, ai.LeonTopic, string, string) error {
	return nil
}

func guideTabData(t *testing.T, cards []WorkspaceGuideCard, target string) settingsPageData {
	t.Helper()
	base := fixtureStore()
	d := testDeps(base, &fakeSender{}, "ultra")
	d.Store = &guideSettingsFake{fakeStore: base, cards: cards}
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

func assertNoRawGuideEnum(t *testing.T, where, label string) {
	t.Helper()
	if label == "" || strings.Contains(label, "guest_guide.") || strings.Contains(label, "inbox.") {
		t.Errorf("%s: label %q is empty or a raw i18n key", where, label)
	}
	for _, raw := range []string{"arrival", "booked", "everyone", "host"} {
		if label == raw {
			t.Errorf("%s: label is the raw enum %q", where, label)
		}
	}
}

func TestGuideTabLocalizesTopicAndVisibility(t *testing.T) {
	cards := []WorkspaceGuideCard{
		{ID: 1, Topic: "arrival", Title: "Parking", Steps: "Park in the yard", Visibility: "booked"},
		{ID: 2, Topic: "wifi", Title: "Router", Steps: "Under the TV", Visibility: "everyone"},
	}
	want := map[string]struct{ arrival, booked, everyone string }{
		"cs": {arrival: "Příjezd a cesta", booked: "Jen potvrzené pobyty", everyone: "Všichni včetně dotazů"},
		"en": {arrival: "Arrival and getting here", booked: "Booked stays only", everyone: "Everyone including inquiries"},
	}
	for _, lang := range []string{"cs", "en"} {
		data := guideTabData(t, cards, "/inbox/settings?tab=guide&lang="+lang)
		if len(data.GuideCards) != 2 {
			t.Fatalf("%s: guide cards = %d, want 2", lang, len(data.GuideCards))
		}
		w := want[lang]
		if got := data.GuideCards[0].TopicLabel; got != w.arrival {
			t.Errorf("%s: arrival topic label = %q, want %q", lang, got, w.arrival)
		}
		if got := data.GuideCards[0].VisibilityLabel; got != w.booked {
			t.Errorf("%s: booked label = %q, want %q", lang, got, w.booked)
		}
		if got := data.GuideCards[1].VisibilityLabel; got != w.everyone {
			t.Errorf("%s: everyone label = %q, want %q", lang, got, w.everyone)
		}
		for _, c := range data.GuideCards {
			assertNoRawGuideEnum(t, lang+" card topic", c.TopicLabel)
			assertNoRawGuideEnum(t, lang+" card visibility", c.VisibilityLabel)
		}
		if len(data.TopicOptions) != len(ai.GuideTopics()) {
			t.Fatalf("%s: topic options = %d, want %d", lang, len(data.TopicOptions), len(ai.GuideTopics()))
		}
		for _, opt := range data.TopicOptions {
			assertNoRawGuideEnum(t, lang+" topic option "+opt.Value, opt.Label)
		}
	}
}

func TestSaveToGuideTopicOptionsLocalized(t *testing.T) {
	base := fixtureStore()
	d := testDeps(base, &fakeSender{}, "ultra")
	var got pageData
	d.Render = func(w http.ResponseWriter, _ *http.Request, _ *session.Host, data pageData) error {
		got = data
		w.WriteHeader(http.StatusOK)
		return nil
	}
	if rec := serve(d, http.MethodGet, "/inbox/1?lang=cs", nil); rec.Code != http.StatusOK {
		t.Fatalf("thread status %d", rec.Code)
	}
	if len(got.TopicOptions) != len(ai.GuideTopics()) {
		t.Fatalf("topic options = %d, want %d", len(got.TopicOptions), len(ai.GuideTopics()))
	}
	for _, opt := range got.TopicOptions {
		assertNoRawGuideEnum(t, "cs save-to-guide "+opt.Value, opt.Label)
		if opt.Value == "arrival" && opt.Label != "Příjezd a cesta" {
			t.Errorf("arrival label = %q, want Příjezd a cesta", opt.Label)
		}
	}
	d.Render = func(w http.ResponseWriter, _ *http.Request, _ *session.Host, data pageData) error {
		got = data
		w.WriteHeader(http.StatusOK)
		return nil
	}
	serve(d, http.MethodGet, "/inbox/1?lang=en", nil)
	for _, opt := range got.TopicOptions {
		assertNoRawGuideEnum(t, "en save-to-guide "+opt.Value, opt.Label)
		if opt.Value == "arrival" && opt.Label != "Arrival and getting here" {
			t.Errorf("en arrival label = %q, want Arrival and getting here", opt.Label)
		}
	}
}

func TestGuideVisibilityLabelFallsBackToBooked(t *testing.T) {
	for _, lang := range []string{"cs", "en"} {
		booked := guideVisibilityLabel("booked", lang)
		if got := guideVisibilityLabel("", lang); got != booked {
			t.Errorf("%s: empty visibility = %q, want booked label %q", lang, got, booked)
		}
		if got := guideVisibilityLabel("host", lang); got == "host" || got == "" || strings.Contains(got, "inbox.") {
			t.Errorf("%s: host visibility label = %q", lang, got)
		}
	}
	if got := guideVisibilityLabel("everyone", "cs"); got != "Všichni včetně dotazů" {
		t.Errorf("cs everyone = %q", got)
	}
}

func TestGuideFormPairsAreSingleColumnOnPhone(t *testing.T) {
	tmpl, err := inboxTemplateFS.ReadFile("templates/inbox_settings.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(tmpl), `<div class="inbox-field-pair">`); n != 2 {
		t.Fatalf("guide form field pairs = %d, want 2 (Téma+Viditelnost, Název+Kde)", n)
	}
	css, err := os.ReadFile("../../../../static/pms-inbox.css")
	if err != nil {
		t.Fatal(err)
	}
	s := string(css)
	mobile := ".inbox-field-pair { display: grid; grid-template-columns: minmax(0, 1fr);"
	desktop := "@media (min-width: 768px) {\n  .inbox-field-pair { grid-template-columns: repeat(2, minmax(0, 1fr)); }"
	if !strings.Contains(s, mobile) || !strings.Contains(s, desktop) {
		t.Error("inbox-field-pair must be one column on phone and two columns from 768 px")
	}
}
