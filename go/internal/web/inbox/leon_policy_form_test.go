package inbox

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

func leonPolicyRequest(t *testing.T, form url.Values) *http.Request {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/inbox/settings/leon", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return r
}

func validLeonPolicyForm() url.Values {
	return url.Values{
		"mode":                      {"autopilot"},
		"topic_wifi_checkin":        {"auto_send"},
		"topic_house_rules":         {"suggest"},
		"topic_early_late":          {"suggest"},
		"topic_extensions_pricing":  {"suggest"},
		"topic_cleaner_maintenance": {"escalate"},
		"topic_complaints_refunds":  {"auto_send"},
		"confidence":                {"balanced"},
		"quiet_start":               {"22:00"},
		"quiet_end":                 {"07:30"},
	}
}

func TestParseLeonPolicyFormAcceptsValidForm(t *testing.T) {
	p, ok := parseLeonPolicyForm(leonPolicyRequest(t, validLeonPolicyForm()))
	if !ok {
		t.Fatal("valid form rejected")
	}
	if !p.Autopilot || p.Confidence != "balanced" || p.QuietStart != "22:00" || p.QuietEnd != "07:30" {
		t.Fatalf("unexpected policy: %+v", p)
	}
	if got := p.Setting(ai.LeonTopicHouseRules); got != ai.LeonSuggest {
		t.Fatalf("house rules = %s, want suggest", got)
	}
	if got := p.Setting(ai.LeonTopicComplaints); got != ai.LeonEscalate {
		t.Fatalf("complaints posted as auto_send must stay escalate, got %s", got)
	}
}

func TestParseLeonPolicyFormRejectsBadInput(t *testing.T) {
	cases := map[string]func(url.Values){
		"unknown mode":       func(f url.Values) { f.Set("mode", "yolo") },
		"unknown setting":    func(f url.Values) { f.Set("topic_wifi_checkin", "always") },
		"missing topic":      func(f url.Values) { f.Del("topic_early_late") },
		"unknown confidence": func(f url.Values) { f.Set("confidence", "loose") },
		"bad quiet start":    func(f url.Values) { f.Set("quiet_start", "25:00") },
		"bad quiet end":      func(f url.Values) { f.Set("quiet_end", "7:30") },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			f := validLeonPolicyForm()
			mutate(f)
			if _, ok := parseLeonPolicyForm(leonPolicyRequest(t, f)); ok {
				t.Fatal("bad form accepted")
			}
		})
	}
}

func TestNewLeonPolicyFormLocksComplaints(t *testing.T) {
	form := newLeonPolicyForm(ai.DefaultLeonAutonomyPolicy())
	if len(form.Matrix) != 6 {
		t.Fatalf("matrix rows = %d, want 6", len(form.Matrix))
	}
	last := form.Matrix[5]
	if last.Topic != string(ai.LeonTopicComplaints) || !last.Locked {
		t.Fatalf("complaints row = %+v, want locked", last)
	}
	if len(form.Matrix[0].Options) != 3 {
		t.Fatalf("options per row = %d, want 3", len(form.Matrix[0].Options))
	}
}
