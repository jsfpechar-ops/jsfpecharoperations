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
	kinds := []string{
		"lifecycle_no_property",
		"lifecycle_no_calendar",
		"lifecycle_no_guest",
		"lifecycle_no_ubyport",
	}
	for _, lang := range []string{"cs", "en", "vi"} {
		for _, kind := range kinds {
			c, err := cfg.BuildLifecycleLang(kind, "https://ubyhost.com/unsub/abc", lang)
			if err != nil {
				t.Fatalf("%s %s: %v", lang, kind, err)
			}
			if !strings.Contains(c.HTML, `<html lang="`+lang+`">`) {
				t.Errorf("%s %s: wrong html lang", lang, kind)
			}
			if !strings.Contains(c.HTML, `padding:15px 28px;border-radius:10px;`) {
				t.Errorf("%s %s: missing full-area clickable button", lang, kind)
			}
			if strings.Contains(c.Text, "%(") || strings.Contains(c.HTML, "%(") {
				t.Errorf("%s %s: raw placeholder left in output", lang, kind)
			}
			if !strings.Contains(c.Text, "https://ubyhost.com/unsub/abc") {
				t.Errorf("%s %s: text missing unsubscribe URL", lang, kind)
			}
			for _, part := range []string{c.Subject, c.Text, c.HTML} {
				if strings.Contains(part, "\u2014") {
					t.Errorf("%s %s: em dash found in rendered output", lang, kind)
				}
			}
		}
	}
}

func TestBuildLifecycleDeepLinksAndFallbacks(t *testing.T) {
	cfg := Config{
		PublicBaseURL:   "https://ubyhost.com",
		AppBaseURL:      "https://app.ubyhost.com",
		OperatorEmail:   "support@ubyhost.com",
		OperatorName:    "UbyHost s.r.o.",
		OperatorICO:     "12345678",
		OperatorAddress: "Prague",
	}
	for _, tc := range []struct {
		kind         string
		wantDeep     string
		wantFallback string
	}{
		{"lifecycle_no_property", "https://app.ubyhost.com/welcome", "https://app.ubyhost.com/welcome"},
		{"lifecycle_no_calendar", "https://app.ubyhost.com/apartments/42/setup/calendar", "https://app.ubyhost.com/apartments"},
		{"lifecycle_no_guest", "https://app.ubyhost.com/apartments/42/setup/guest_link", "https://app.ubyhost.com/apartments"},
		{"lifecycle_no_ubyport", "https://app.ubyhost.com/apartments/42/setup/police", "https://app.ubyhost.com/apartments"},
	} {
		deep, err := cfg.BuildLifecycleForApartmentLang(tc.kind, "https://ubyhost.com/unsub/abc", "cs", 42)
		if err != nil {
			t.Fatalf("%s deep: %v", tc.kind, err)
		}
		if !strings.Contains(deep.HTML, tc.wantDeep) || !strings.Contains(deep.Text, tc.wantDeep) {
			t.Errorf("%s deep: expected %q in text/html", tc.kind, tc.wantDeep)
		}
		fb, err := cfg.BuildLifecycleLang(tc.kind, "https://ubyhost.com/unsub/abc", "cs")
		if err != nil {
			t.Fatalf("%s fallback: %v", tc.kind, err)
		}
		if !strings.Contains(fb.HTML, tc.wantFallback) || !strings.Contains(fb.Text, tc.wantFallback) {
			t.Errorf("%s fallback: expected %q in text/html", tc.kind, tc.wantFallback)
		}
	}
}

func TestTriggersAndHardCapConfig(t *testing.T) {
	if maxLateDays != 30 || sendHourLocal != 9 || maxTotalTips != 3 || suppressionScope != "onboarding" {
		t.Fatalf("unexpected constants: maxLateDays=%d sendHourLocal=%d maxTotalTips=%d suppressionScope=%q",
			maxLateDays, sendHourLocal, maxTotalTips, suppressionScope)
	}
	wantDays := map[string]int{
		"lifecycle_no_property": 1,
		"lifecycle_no_calendar": 3,
		"lifecycle_no_guest":    7,
		"lifecycle_no_ubyport":  7,
	}
	if len(triggers) != len(wantDays) {
		t.Fatalf("got %d triggers, want %d", len(triggers), len(wantDays))
	}
	for _, tr := range triggers {
		if want, ok := wantDays[tr.kind]; !ok || tr.days != want {
			t.Errorf("trigger %s: days=%d, want %d", tr.kind, tr.days, want)
		}
		if _, ok := rules[tr.kind]; !ok {
			t.Errorf("trigger %s missing from rules", tr.kind)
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
