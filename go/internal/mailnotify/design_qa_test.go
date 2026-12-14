package mailnotify

import (
	"strings"
	"testing"
)

const primaryButtonMarker = `padding:15px 28px;border-radius:10px;background:` + BrandAction

func assertEmailDesignQA(t *testing.T, name, lang, subject, text, html string, isGuest bool, expectPrimaryCTA bool) {
	t.Helper()
	if strings.TrimSpace(subject) == "" {
		t.Errorf("%s: empty subject", name)
	}
	if strings.TrimSpace(text) == "" {
		t.Errorf("%s: empty plain text", name)
	}
	if strings.TrimSpace(html) == "" {
		t.Errorf("%s: empty html", name)
	}
	wantTag := `<html lang="` + NormaliseHTMLTag(lang) + `">`
	if !strings.Contains(html, wantTag) {
		t.Errorf("%s: html missing %s", name, wantTag)
	}
	if strings.Contains(text, "%(") || strings.Contains(html, "%(") {
		t.Errorf("%s: raw placeholder leaked", name)
	}
	if strings.Contains(subject, "\u2014") || strings.Contains(text, "\u2014") || strings.Contains(html, "\u2014") {
		t.Errorf("%s: em dash found", name)
	}
	primaryCount := strings.Count(html, primaryButtonMarker)
	if expectPrimaryCTA && primaryCount != 1 {
		t.Errorf("%s: want exactly 1 primary terracotta CTA, got %d", name, primaryCount)
	}
	if !expectPrimaryCTA && primaryCount > 1 {
		t.Errorf("%s: want at most 1 primary terracotta CTA, got %d", name, primaryCount)
	}
	if isGuest {
		if strings.Contains(html, LogoPath) {
			t.Errorf("%s: guest email must use property-first header, not UbyHost logo", name)
		}
		if !strings.Contains(html, GuestPoweredByLine(lang)) {
			t.Errorf("%s: guest email missing localized powered-by footer", name)
		}
	} else {
		if !strings.Contains(html, `alt="UbyHost"`) {
			t.Errorf("%s: host email missing UbyHost logo alt", name)
		}
	}
}

func TestGuestEmailsDesignQAAllLanguages(t *testing.T) {
	SetGuestLanguages("en,cs,de,es,fr,uk")
	defer SetGuestLanguages("en,cs")

	host := &Host{Name: "Prague Stays", Email: "host@example.test", Phone: "+420 777 111 222"}
	expected := 2
	fee := &DoorCodeFee{
		Total: 200,
		Rate:  50,
		Lines: []FeeLine{{Days: 4, Amount: 200}},
		VS:    "20260501",
		Ways: []FeeWay{
			{Key: "revolut", Link: "https://revolut.me/praguestays"},
		},
	}

	for _, lang := range []string{"en", "cs", "de", "es", "fr", "uk"} {
		t.Run("claim_"+lang, func(t *testing.T) {
			c := BuildClaim("https://ubyhost.com", ClaimInput{
				Lang:         lang,
				PropertyName: "Old Town Loft",
				Dates:        "05.05.2026 – 08.05.2026",
				Link:         "https://ubyhost.com/l/token123/1/claim",
				Host:         host,
			})
			assertEmailDesignQA(t, "claim/"+lang, lang, c.Subject, c.Text, c.HTML, true, true)
			if !strings.Contains(c.Text, "https://ubyhost.com/l/token123/1/claim") {
				t.Errorf("claim/%s: plain text missing claim link", lang)
			}
		})

		t.Run("reminder_guest_"+lang, func(t *testing.T) {
			c := BuildReminderGuest("https://ubyhost.com", ReminderGuestInput{
				Lang:         lang,
				Stage:        GuestReminderCheckInDay,
				PropertyName: "Old Town Loft",
				StayURL:      "https://ubyhost.com/g/token123",
				Filled:       1,
				Expected:     &expected,
				CheckInHour:  15,
				Host:         host,
			})
			assertEmailDesignQA(t, "reminder_guest/"+lang, lang, c.Subject, c.Text, c.HTML, true, true)
			if !strings.Contains(c.HTML, Esc(GuestStatusPillLabel(lang, "checkin_today"))) {
				t.Errorf("reminder_guest/%s: missing check-in day warning pill", lang)
			}
		})

		t.Run("completion_"+lang, func(t *testing.T) {
			c := BuildCompletion("https://ubyhost.com", CompletionInput{
				Lang:         lang,
				PropertyName: "Old Town Loft",
				Dates:        "05.05.2026 – 08.05.2026",
				Host:         host,
				EntryCodes: []CompletionEntryCode{
					{Position: 1, Label: "Gate", BeforeDoor: true},
				},
				DoorCode: &CompletionDoorCode{Checkin: "15:00", Checkout: "11:00"},
				Guide: &CompletionGuide{
					GuideURL: "https://ubyhost.com/guide/abc",
				},
				Filled:      2,
				Expected:    &expected,
				Checkin:     "05.05.2026 15:00",
				Checkout:    "08.05.2026 11:00",
				HostURL:     "https://app.ubyhost.com/reservations/999",
				Fee:         fee,
				SentDetails: true,
			})
			assertEmailDesignQA(t, "completion/"+lang, lang, c.Subject, c.Text, c.HTML, true, true)
			if strings.Contains(c.HTML, "/reservations/999") || strings.Contains(c.Text, "/reservations/999") {
				t.Errorf("completion/%s: HostURL leaked into guest email", lang)
			}
			if !strings.Contains(c.HTML, Esc(GuestStatusPillLabel(lang, "completed"))) {
				t.Errorf("completion/%s: missing completed status line", lang)
			}
			if !strings.Contains(c.HTML, "font:700 34px/1.15") {
				t.Errorf("completion/%s: missing 34px hero BlockCodeCard", lang)
			}
			codeIdx := strings.Index(c.HTML, "font:700 34px/1.15")
			stayIdx := strings.Index(c.HTML, Esc(completionGuestText(lang, "mail_completion_panel_title", nil)))
			if codeIdx < 0 || stayIdx < 0 || codeIdx > stayIdx {
				t.Errorf("completion/%s: access code card must appear before stay ledger", lang)
			}
		})

		t.Run("door_code_"+lang, func(t *testing.T) {
			c := BuildDoorCode("https://ubyhost.com", DoorCodeInput{
				Lang:         lang,
				PropertyName: "Old Town Loft",
				Checkin:      "15:00",
				Checkout:     "11:00",
				FirstUseBy:   "23:59",
				Host:         host,
			})
			assertEmailDesignQA(t, "door_code/"+lang, lang, c.Subject, c.Text, c.HTML, true, false)
			if !strings.Contains(c.HTML, "font:700 34px/1.15") {
				t.Errorf("door_code/%s: missing 34px hero BlockCodeCard", lang)
			}
		})

		t.Run("fee_update_"+lang, func(t *testing.T) {
			c := BuildFeeUpdate("https://ubyhost.com", FeeUpdateInput{
				Lang:         lang,
				PropertyName: "Old Town Loft",
				Dates:        "05.05.2026 – 08.05.2026",
				OldTotal:     100,
				NewTotal:     200,
				VS:           "20260501",
				Host:         host,
			})
			assertEmailDesignQA(t, "fee_update/"+lang, lang, c.Subject, c.Text, c.HTML, true, false)
		})
	}
}

// PR #1385: claim link belongs in the primary CTA and quiet 11px footer fallback,
// not as a duplicate terracotta URL in the body.
func TestClaimMailQuietFallbackFooter(t *testing.T) {
	link := "https://ubyhost.com/l/token123/1/claim"
	c := BuildClaim("https://ubyhost.com", ClaimInput{
		Lang:         "en",
		PropertyName: "Old Town Loft",
		Dates:        "05.05.2026 – 08.05.2026",
		Link:         link,
		Host:         &Host{Name: "Prague Stays", Email: "host@example.test"},
	})
	marker := `font:400 11px/1.45`
	if !strings.Contains(c.HTML, marker) {
		t.Fatal("claim html missing muted fallback footer block")
	}
	idx := strings.Index(c.HTML, marker)
	if !strings.Contains(c.HTML[idx:], link) {
		t.Fatal("claim html missing fallback URL in footer")
	}
	body := c.HTML[:idx]
	if strings.Count(body, link) != 1 {
		t.Fatalf("claim link in body (before footer) count = %d, want 1 (CTA button only)", strings.Count(body, link))
	}
}

func TestReminderHostDesignQAAllLanguages(t *testing.T) {
	expected := 2
	for _, lang := range []string{"cs", "en", "vi"} {
		t.Run("reminder_host_"+lang, func(t *testing.T) {
			c := BuildReminderHost("https://ubyhost.com", ReminderHostInput{
				Lang:           lang,
				PropertyName:   "Old Town Loft",
				Date:           FormatDateLocale(lang, "2026-05-05"),
				Assigned:       "g***@example.com",
				StayURL:        "https://app.ubyhost.com/reservations/42",
				Claimed:        true,
				Filled:         1,
				Expected:       &expected,
				CheckInStarted: true,
				CheckInHour:    15,
			})
			assertEmailDesignQA(t, "reminder_host/"+lang, lang, c.Subject, c.Text, c.HTML, false, true)
			if lang == "vi" && strings.Contains(c.HTML, "If the button does not work") {
				t.Errorf("reminder_host/vi: leaked English link fallback")
			}
		})
	}
}

func TestReminderHostDigestDesignQAAllLanguages(t *testing.T) {
	expected2 := 2
	for _, lang := range []string{"cs", "en", "vi"} {
		t.Run("reminder_host_digest_"+lang, func(t *testing.T) {
			dateStr := FormatDateLocale(lang, "2026-05-05")
			c := BuildReminderHostDigest("https://ubyhost.com", ReminderHostDigestInput{
				Lang:      lang,
				Date:      dateStr,
				ActionURL: "https://app.ubyhost.com/#needs-action",
				Stays: []ReminderHostDigestItem{
					{PropertyName: "Old Town Loft", Date: dateStr, Filled: 1, Expected: &expected2, Claimed: true},
					{PropertyName: "Riverside Studio", Date: dateStr, Filled: 0, Expected: nil, Claimed: false},
				},
			})
			assertEmailDesignQA(t, "reminder_host_digest/"+lang, lang, c.Subject, c.Text, c.HTML, false, true)
			if !strings.Contains(c.HTML, "Old Town Loft") || !strings.Contains(c.HTML, "Riverside Studio") {
				t.Errorf("reminder_host_digest/%s: missing property names in HTML", lang)
			}
			if !strings.Contains(c.Text, "Old Town Loft") || !strings.Contains(c.Text, "Riverside Studio") {
				t.Errorf("reminder_host_digest/%s: missing property names in text", lang)
			}
			if lang == "vi" && strings.Contains(c.HTML, "If the button does not work") {
				t.Errorf("reminder_host_digest/vi: leaked English link fallback")
			}
		})
	}
}

func TestFormatPhone(t *testing.T) {
	cases := [][2]string{
		{"+420776596478", "+420 776 596 478"},
		{"+421905123456", "+421 905 123 456"},
		{"+420 776 596 478", "+420 776 596 478"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := FormatPhone(tc[0]); got != tc[1] {
			t.Errorf("FormatPhone(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}
}
