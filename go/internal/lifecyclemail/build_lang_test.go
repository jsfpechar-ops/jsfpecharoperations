package lifecyclemail

import (
	"strings"
	"testing"
)

func TestBuildLifecycleLangAllLocales(t *testing.T) {
	cfg := Config{
		PublicBaseURL:   "https://ubyhost.com",
		AppBaseURL:      "https://app.ubyhost.com",
		OperatorEmail:   "support@ubyhost.com",
		OperatorName:    "UbyHost s.r.o.",
		OperatorICO:     "12345678",
		OperatorAddress: "Prague",
	}
	for _, lang := range []string{"cs", "en", "vi"} {
		for _, kind := range []string{"lifecycle_no_property", "lifecycle_no_calendar", "lifecycle_no_guest"} {
			c, err := cfg.BuildLifecycleLang(kind, "https://ubyhost.com/unsub/abc", lang)
			if err != nil {
				t.Fatalf("%s %s: %v", lang, kind, err)
			}
			if !strings.Contains(c.HTML, `<html lang="`+lang+`">`) {
				t.Errorf("%s %s: wrong html lang", lang, kind)
			}
			if !strings.Contains(c.HTML, `padding:14px 24px;border-radius:8px;`) {
				t.Errorf("%s %s: missing full-area clickable button", lang, kind)
			}
			if strings.Contains(c.Text, "%(") || strings.Contains(c.HTML, "%(") {
				t.Errorf("%s %s: raw placeholder left in output", lang, kind)
			}
			if !strings.Contains(c.Text, "https://ubyhost.com/unsub/abc") {
				t.Errorf("%s %s: text missing unsubscribe URL", lang, kind)
			}
			if strings.Contains(c.Subject, "\u2014") || strings.Contains(c.Text, "\u2014") || strings.Contains(c.HTML, "\u2014") {
				t.Errorf("%s %s: em dash found", lang, kind)
			}
		}
	}
}

func TestLifecycleNoGuestTriggerDelayIs7Days(t *testing.T) {
	for _, tr := range triggers {
		if tr.kind == "lifecycle_no_guest" {
			if tr.days != 7 {
				t.Fatalf("lifecycle_no_guest trigger days = %d, want 7", tr.days)
			}
			return
		}
	}
	t.Fatal("lifecycle_no_guest trigger not found")
}

func TestBuildLifecycleLangNoGuestLocalized(t *testing.T) {
	cfg := Config{
		PublicBaseURL:   "https://ubyhost.com",
		AppBaseURL:      "https://app.ubyhost.com",
		OperatorEmail:   "support@ubyhost.com",
		OperatorName:    "UbyHost s.r.o.",
		OperatorICO:     "12345678",
		OperatorAddress: "Prague",
	}
	cases := []struct {
		lang       string
		wantSubj   string
		wantAction string
	}{
		{lang: "cs", wantSubj: copiesByLang["cs"]["lifecycle_no_guest"].subject, wantAction: copiesByLang["cs"]["lifecycle_no_guest"].action},
		{lang: "en", wantSubj: copiesByLang["en"]["lifecycle_no_guest"].subject, wantAction: copiesByLang["en"]["lifecycle_no_guest"].action},
		{lang: "vi", wantSubj: copiesByLang["vi"]["lifecycle_no_guest"].subject, wantAction: copiesByLang["vi"]["lifecycle_no_guest"].action},
	}
	for _, tc := range cases {
		c, err := cfg.BuildLifecycleLang("lifecycle_no_guest", "https://ubyhost.com/unsub/xyz", tc.lang)
		if err != nil {
			t.Fatalf("%s: %v", tc.lang, err)
		}
		if c.Subject != tc.wantSubj {
			t.Errorf("%s subject = %q, want %q", tc.lang, c.Subject, tc.wantSubj)
		}
		if !strings.Contains(c.Text, tc.wantAction) || !strings.Contains(c.HTML, tc.wantAction) {
			t.Errorf("%s missing localized action %q", tc.lang, tc.wantAction)
		}
		if !strings.Contains(c.HTML, "https://app.ubyhost.com/apartments") {
			t.Errorf("%s HTML missing /apartments CTA", tc.lang)
		}
	}
	// Unknown language falls back to Czech default.
	fb, err := cfg.BuildLifecycleLang("lifecycle_no_guest", "https://ubyhost.com/unsub/xyz", "de")
	if err != nil {
		t.Fatalf("fallback: %v", err)
	}
	if fb.Subject != copiesByLang["cs"]["lifecycle_no_guest"].subject {
		t.Errorf("fallback subject = %q, want cs subject", fb.Subject)
	}
}
