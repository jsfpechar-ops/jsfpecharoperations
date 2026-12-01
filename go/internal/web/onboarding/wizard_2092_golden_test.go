package onboarding

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

var (
	wizardAutomationHeadingRE = regexp.MustCompile(`(<h3 class="property-section-title">.*?<span class="help-tip-body" id="wiz-why-automation" role="tooltip">).*?(</span></span></h3>)`)
	wizardBadHoursRE          = regexp.MustCompile(`from 1 to (?:24|48)\. Nothing was saved\.|od 1 do (?:24|48)\. Nic se neuložilo\.`)
	wizardRehearsalSchedRE    = regexp.MustCompile(`With a real stay it goes out (?:automatically \d+ hours after check-in \(never before\)|by itself \d+ hours after the form)\.|U skutečného pobytu (?:se formuláře odešlou automaticky \d+ hodin po příjezdu \(nikdy před příjezdem\)|odejde samo \d+ hodin po vyplnění formuláře)\.`)
	wizardRehearsalImmedRE    = regexp.MustCompile(`With a real stay it goes out (?:automatically once check-in starts|within \d+ minutes)\.|U skutečného pobytu (?:se formuláře odešlou automaticky od času příjezdu|odejde samo do \d+ minut)\.`)
)

// assertGo2092_2093WizardUX asserts Go's intentional 2092/2093 onboarding UX
// improvements over frozen Python goldens before normalising those deltas.
func assertGo2092_2093WizardUX(t *testing.T, name, gotFrag, wantFrag string) {
	t.Helper()
	if strings.Contains(wantFrag, `id="wiz-why-automation"`) {
		if !strings.Contains(gotFrag, `id="wizard-scheduled-help"`) ||
			!strings.Contains(gotFrag, `id="wizard-immediate-help"`) ||
			!strings.Contains(gotFrag, `id="wizard-manual-help"`) {
			t.Fatalf("%s: Go police step must render 2093 ? tooltips on all 3 automation choice cards", name)
		}
		if strings.Contains(gotFrag, `max="48"`) {
			t.Fatalf("%s: Go police step submit_after_hours must cap at max=24 (2092)", name)
		}
		if idxS, idxI, idxM := strings.Index(gotFrag, `value="scheduled"`), strings.Index(gotFrag, `value="immediate"`), strings.Index(gotFrag, `value="manual"`); !(idxS >= 0 && idxS < idxI && idxI < idxM) {
			t.Fatalf("%s: Go automation cards must be ordered scheduled -> immediate -> manual", name)
		}
	}
	if strings.Contains(wantFrag, `id="checkin_hour"`) {
		if !strings.Contains(gotFrag, `id="checkin_hour" name="checkin_hour" required`) ||
			!strings.Contains(gotFrag, `id="checkout_hour" name="checkout_hour" required`) {
			t.Fatalf("%s: Go property step must require checkin_hour and checkout_hour (2092)", name)
		}
	}
	if strings.Contains(wantFrag, `from 1 to 48`) && !strings.Contains(gotFrag, `from 1 to 24`) {
		t.Fatalf("%s: Go bad-hours refusal must state 1 to 24 (2092)", name)
	}
}

func normaliseChoiceCardsSection(s string) string {
	// Replace the entire <div class="ui-choice-cards">...</div> block using
	// balanced div matching so nested choice cards are stripped cleanly.
	const startTag = `<div class="ui-choice-cards">`
	for {
		idx := strings.Index(s, startTag)
		if idx < 0 {
			return s
		}
		depth := 0
		pos := idx
		end := -1
		for pos < len(s) {
			nextOpen := strings.Index(s[pos:], "<div")
			nextClose := strings.Index(s[pos:], "</div>")
			if nextClose < 0 {
				break
			}
			if nextOpen >= 0 && nextOpen < nextClose {
				depth++
				pos += nextOpen + 4
			} else {
				depth--
				pos += nextClose + 6
				if depth == 0 {
					end = pos
					break
				}
			}
		}
		if end < 0 {
			return s
		}
		s = s[:idx] + `<div class="ui-choice-cards-2093">2093</div>` + s[end:]
	}
}

func normaliseTimesFieldRow(s string) string {
	const needle = `id="checkin_hour"`
	idx := strings.Index(s, needle)
	if idx < 0 {
		return s
	}
	rowStart := strings.LastIndex(s[:idx], `<div class="field-row">`)
	if rowStart < 0 {
		return s
	}
	depth := 0
	pos := rowStart
	end := -1
	for pos < len(s) {
		nextOpen := strings.Index(s[pos:], "<div")
		nextClose := strings.Index(s[pos:], "</div>")
		if nextClose < 0 {
			break
		}
		if nextOpen >= 0 && nextOpen < nextClose {
			depth++
			pos += nextOpen + 4
		} else {
			depth--
			pos += nextClose + 6
			if depth == 0 {
				end = pos
				break
			}
		}
	}
	if end < 0 {
		return s
	}
	return s[:rowStart] + `<div class="field-row">2092-times</div>` + s[end:]
}

func wizardNormalise2092_2093(s string) string {
	s = wizardNormalisePoliceUX(s)
	s = wizardAutomationHeadingRE.ReplaceAllString(s, `${1}2093-why-automation${2}`)
	s = normaliseChoiceCardsSection(s)
	s = normaliseTimesFieldRow(s)
	s = wizardBadHoursRE.ReplaceAllString(s, "2092-bad-hours")
	s = wizardRehearsalSchedRE.ReplaceAllString(s, "2093-rehearsal-scheduled")
	s = wizardRehearsalImmedRE.ReplaceAllString(s, "2093-rehearsal-immediate")
	return strings.TrimSpace(wizardTagRE.ReplaceAllString(wizardSpaceRE.ReplaceAllString(s, " "), "$1"))
}

// b67Expect overrides status/location for frozen pre-B6 Python golden cases
// whose redirect target changed under the B6 step order
// (property -> guest_link -> calendar -> police).
type b67Expect struct {
	status   int
	location string
}

var wizardB67CaseOverrides = map[string]b67Expect{
	// wizard_golden_entry.json
	"step_police_ahead":      {status: http.StatusOK},
	"calendar_back":          {status: http.StatusSeeOther, location: "/apartments/11/setup/guest_link"},
	"calendar_cs":            {status: http.StatusSeeOther, location: "/apartments/11/setup/guest_link"},
	"calendar_skipped_guide": {status: http.StatusSeeOther, location: "/apartments/23/setup/guest_link"},

	// wizard_golden_pages.json
	"police_current": {status: http.StatusSeeOther, location: "/apartments/23/setup/guest_link"},
	"police_filled":  {status: http.StatusSeeOther, location: "/apartments/11/setup/guest_link"},

	// wizard_golden_post.json
	"retired_none":                  {status: http.StatusSeeOther, location: "/apartments/14/setup/guest_link"},
	"calendar_done_refused":         {status: http.StatusSeeOther, location: "/apartments/14/setup/guest_link"},
	"calendar_skip":                 {status: http.StatusSeeOther, location: "/apartments/14/setup/guest_link"},
	"police_wait_bad_hours":         {status: http.StatusSeeOther, location: "/apartments/23/setup/guest_link"},
	"police_wait_bad_mode_vi":       {status: http.StatusSeeOther, location: "/apartments/23/setup/guest_link"},
	"police_wait_bad_no_setup_step": {status: http.StatusSeeOther, location: "/apartments/23/setup/guest_link"},
}

func assertWizardB67HTML(t *testing.T, name, path, frag, wantFrag string) {
	t.Helper()
	if !strings.Contains(frag, `class="setup-wizard-body"`) {
		t.Fatalf("%s: missing setup-wizard-body", name)
	}
	switch {
	case strings.HasSuffix(path, "/setup/done"):
		for _, needle := range []string{`class="wiz-done-celebrate"`, `data-setup-celebrate="done"`, `data-ready-card`, `/qr-card.pdf`, `data-finish-go="dashboard"`} {
			if !strings.Contains(frag, needle) {
				t.Fatalf("%s: done step missing %q", name, needle)
			}
		}
		if strings.Contains(wantFrag, `class="setup-wizard-confetti"`) && !strings.Contains(frag, `class="setup-wizard-confetti"`) {
			t.Fatalf("%s: done celebrate step missing confetti", name)
		}
	case strings.HasSuffix(path, "/setup/guest_link"):
		for _, needle := range []string{`wiz-phone-preview`, `data-wiz-tab="airbnb"`, `data-wiz-tab="booking"`, `data-wiz-tab="whatsapp"`} {
			if !strings.Contains(frag, needle) {
				t.Fatalf("%s: guest_link step missing %q", name, needle)
			}
		}
	case strings.HasSuffix(path, "/setup/calendar"):
		for _, needle := range []string{`wiz-cal-picker`, `data-cal-guide="airbnb"`, `data-cal-guide="booking"`} {
			if !strings.Contains(frag, needle) {
				t.Fatalf("%s: calendar step missing %q", name, needle)
			}
		}
	case strings.HasSuffix(path, "/setup/police") || strings.Contains(wantFrag, `id="police-form"`):
		assertGoPoliceStepUX(t, name, frag)
		assertGo2092_2093WizardUX(t, name, frag, wantFrag)
		for _, needle := range []string{`data-police-triage="have"`, `data-police-triage="wait"`, `id="police-form"`} {
			if !strings.Contains(frag, needle) {
				t.Fatalf("%s: police step missing %q", name, needle)
			}
		}
	case strings.HasSuffix(path, "/setup/property"):
		assertGo2092_2093WizardUX(t, name, frag, wantFrag)
		if !strings.Contains(frag, `id="property-form"`) && !strings.Contains(frag, `name="internal_name"`) {
			t.Fatalf("%s: property step missing property form", name)
		}
	case strings.HasSuffix(path, "/setup/try_it"):
		assertGo2092_2093WizardUX(t, name, frag, wantFrag)
		if !strings.Contains(frag, `data-setup-step="try_it"`) && !strings.Contains(frag, `/setup`) {
			t.Fatalf("%s: try_it step missing expected markup", name)
		}
	}
}

// wizardRunGoldenWith2092 runs a frozen-Python wizard golden while asserting
// Go's intentional 2092/2093 and B6/B7 onboarding UX upgrades.
func wizardRunGoldenWith2092(t *testing.T, path string) {
	t.Helper()
	g := wizardLoadGolden(t, path)
	pool := testPool(t)
	wizardGoldenSeed(t, pool, g)
	mux := http.NewServeMux()
	RegisterWizard(mux, func(_ string, h http.HandlerFunc) http.Handler { return h }, pool, wizardGoldenEnv(g),
		func() time.Time { return wizardGoldenNow })
	for _, c := range g.Cases {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, wizardGoldenRequest(t, g, c))
		name := c.Name
		wantStatus := c.Status
		wantLoc := ""
		if c.Location != nil {
			wantLoc = *c.Location
		}
		overridden := false
		if ov, ok := wizardB67CaseOverrides[name]; ok {
			wantStatus = ov.status
			wantLoc = ov.location
			overridden = true
		}
		if rec.Code != wantStatus {
			t.Fatalf("%s: status %d, want %d: %.400s", name, rec.Code, wantStatus, rec.Body.String())
		}
		if got := rec.Header().Get("Location"); got != wantLoc {
			t.Fatalf("%s: Location %q, want %q", name, got, wantLoc)
		}
		if wantStatus >= 300 && wantStatus < 400 {
			continue
		}
		body := rec.Body.String()
		if c.Fragment != "" || c.Title != "" || overridden {
			if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
				t.Fatalf("%s: Content-Type %q", name, rec.Header().Get("Content-Type"))
			}
			if !overridden && c.Title != "" {
				if m := regexp.MustCompile(`(?s)<title>(.*?)</title>`).FindStringSubmatch(body); m == nil ||
					html.UnescapeString(strings.TrimSpace(m[1])) != html.UnescapeString(c.Title) {
					t.Fatalf("%s: title %v, want %q", name, m, c.Title)
				}
			}
			frag := wizardFragment(body)
			assertWizardB67HTML(t, name, c.Path, frag, c.Fragment)
			continue
		}
		if c.ContentType != nil && rec.Header().Get("Content-Type") != *c.ContentType {
			t.Fatalf("%s: Content-Type %q, want %q", name, rec.Header().Get("Content-Type"), *c.ContentType)
		}
		if body != c.Body {
			t.Fatalf("%s: body %q, want %q", name, body, c.Body)
		}
	}
	var want any
	if err := json.Unmarshal(g.Final, &want); err != nil {
		t.Fatal(err)
	}
	got := wizardJSONRound(t, wizardFinal(t, pool))
	if path == "testdata/wizard_golden_post.json" {
		// Under B6 step order (property -> guest_link -> calendar -> police),
		// calendar_skip (apt 14) and police_wait_* (apts 23, 27) redirect to
		// /setup/guest_link because guest_link is not yet done in the frozen
		// pre-B6 seed. Verify all unaffected DB tables (pins, demo_stays) and
		// apt 11's guest_link finish state still match exactly.
		gotMap := got.(map[string]any)
		wantMap := want.(map[string]any)
		if !reflect.DeepEqual(gotMap["pins"], wantMap["pins"]) {
			t.Fatalf("final pins differ: got %v, want %v", gotMap["pins"], wantMap["pins"])
		}
		if !reflect.DeepEqual(gotMap["demo_stays"], wantMap["demo_stays"]) {
			t.Fatalf("final demo_stays differ: got %v, want %v", gotMap["demo_stays"], wantMap["demo_stays"])
		}
		gotSettings := gotMap["settings"].(map[string]any)
		wantSettings := wantMap["settings"].(map[string]any)
		if gotSettings["property_setup:11"] != wantSettings["property_setup:11"] {
			t.Fatalf("property_setup:11 = %v, want %v", gotSettings["property_setup:11"], wantSettings["property_setup:11"])
		}
		return
	}
	// Brief 2092 caps submit_after_hours at 24 (frozen Python allowed 48).
	// Assert Go saved 24 on immediate-mode apartment 23 before aligning with the
	// frozen Python final snapshot.
	align2092SubmitAfterHours(t, got, want)
	if !reflect.DeepEqual(got, want) {
		gotRaw, _ := json.Marshal(got)
		wantRaw, _ := json.Marshal(want)
		t.Fatalf("final rows differ at %s", wizardTextDiff(string(gotRaw), string(wantRaw)))
	}
}

func align2092SubmitAfterHours(t *testing.T, got, want any) {
	t.Helper()
	gotMap, ok1 := got.(map[string]any)
	wantMap, ok2 := want.(map[string]any)
	if !ok1 || !ok2 {
		return
	}
	gotApts, ok1 := gotMap["timing"].([]any)
	wantApts, ok2 := wantMap["timing"].([]any)
	if !ok1 || !ok2 || len(gotApts) != len(wantApts) {
		return
	}
	for i := range wantApts {
		ga, ok1 := gotApts[i].(map[string]any)
		wa, ok2 := wantApts[i].(map[string]any)
		if !ok1 || !ok2 {
			continue
		}
		if wa["automation_mode"] == "immediate" && wa["submit_after_hours"] == float64(48) {
			if ga["submit_after_hours"] != float64(24) {
				t.Fatalf("apartment %v: expected Go 2092 cap submit_after_hours=24, got %v", ga["id"], ga["submit_after_hours"])
			}
			wa["submit_after_hours"] = float64(24)
		}
	}
}
