package mail

import (
	"strings"
	"testing"
)

func TestBuildBillingTrialWithStatsLang(t *testing.T) {
	const (
		app = "https://app.example.test"
		pub = "https://www.example.test"
		sup = "support@example.test"
	)

	cases := []struct {
		lang       string
		daysLeft   int
		ends       string
		reassure   string
		wantGuests string
		wantFiled  string
		wantPlan   string
	}{
		{
			lang:       "cs",
			daysLeft:   7,
			ends:       "31.05.2026",
			reassure:   "Nic automaticky nestrháváme.",
			wantGuests: "Odbavení hosté",
			wantFiled:  "Hlášení do UbyPortu",
			wantPlan:   "Max (ročně)",
		},
		{
			lang:       "en",
			daysLeft:   3,
			ends:       "31 May 2026",
			reassure:   "We never charge automatically.",
			wantGuests: "Guests checked in",
			wantFiled:  "UbyPort reports filed",
			wantPlan:   "Max (yearly)",
		},
		{
			lang:       "vi",
			daysLeft:   0,
			ends:       "31/05/2026",
			reassure:   "Chúng tôi không bao giờ tự động trừ tiền.",
			wantGuests: "Khách đã đăng ký",
			wantFiled:  "Khai báo UbyPort đã gửi",
			wantPlan:   "Max (hàng năm)",
		},
	}

	stats := TrialStats{
		Guests:           12,
		Filed:            9,
		SelectedPlan:     "max",
		SelectedInterval: "year",
	}

	for _, tc := range cases {
		c := BuildBillingTrialWithStatsLang(app, pub, sup, tc.lang, tc.daysLeft, tc.ends, stats)
		if !strings.Contains(c.HTML, `<html lang="`+tc.lang+`">`) {
			t.Errorf("%s: missing html lang", tc.lang)
		}
		if !strings.Contains(c.HTML, `padding:15px 28px;border-radius:10px;`) {
			t.Errorf("%s: missing full-area CTA button", tc.lang)
		}
		if !strings.Contains(c.HTML, `border-bottom:1px solid #e6e1d7;`) {
			t.Errorf("%s: missing ruled ledger BlockActionPanel", tc.lang)
		}
		for _, want := range []string{tc.reassure, tc.wantGuests, tc.wantFiled, tc.wantPlan, "12", "9"} {
			if !strings.Contains(c.HTML, want) {
				t.Errorf("%s: HTML missing %q", tc.lang, want)
			}
			if !strings.Contains(c.Text, want) {
				t.Errorf("%s: Text missing %q", tc.lang, want)
			}
		}
		for _, part := range []string{c.Subject, c.Text, c.HTML} {
			if strings.Contains(part, "—") {
				t.Errorf("%s: em dash found in rendered output", tc.lang)
			}
			if strings.Contains(part, "%(") {
				t.Errorf("%s: raw placeholder left in output", tc.lang)
			}
		}
	}
}

func TestBuildBillingTrialPartialAndEmptyStats(t *testing.T) {
	const (
		app = "https://app.example.test"
		pub = "https://www.example.test"
		sup = "support@example.test"
	)

	empty := BuildBillingTrialLang(app, pub, sup, "cs", 3, "16.11.2026")
	zeroStats := BuildBillingTrialWithStatsLang(app, pub, sup, "cs", 3, "16.11.2026", TrialStats{})
	if empty != zeroStats {
		t.Error("BuildBillingTrialLang must match BuildBillingTrialWithStatsLang with zero TrialStats")
	}
	if strings.Contains(empty.HTML, "Odbavení hosté") || strings.Contains(empty.HTML, "Vybraný plán") {
		t.Error("zero stats must not render proof rows")
	}

	planOnly := BuildBillingTrialWithStatsLang(app, pub, sup, "cs", 7, "16.11.2026", TrialStats{
		SelectedPlan: "standard",
	})
	if !strings.Contains(planOnly.HTML, "Vybraný plán") || !strings.Contains(planOnly.HTML, "Standard") {
		t.Errorf("plan-only stats missing plan row: %s", planOnly.Text)
	}
	if strings.Contains(planOnly.HTML, "Odbavení hosté") || strings.Contains(planOnly.HTML, "Hlášení do UbyPortu") {
		t.Error("plan-only stats must not render zero guest/filed rows")
	}
	if strings.Contains(planOnly.Text, "()") {
		t.Errorf("empty interval must not render empty parentheses: %s", planOnly.Text)
	}
}
