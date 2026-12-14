package mail

import (
	"strings"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
)

const primaryCTAMarker = `padding:15px 28px;border-radius:10px;background:` + mailnotify.BrandAction

func assertHostMailQA(t *testing.T, name, lang, subject, text, html string, expectCTA bool) {
	t.Helper()
	if strings.TrimSpace(subject) == "" || strings.TrimSpace(text) == "" || strings.TrimSpace(html) == "" {
		t.Fatalf("%s: empty subject/text/html", name)
	}
	wantTag := `<html lang="` + mailnotify.NormaliseHTMLTag(lang) + `">`
	if !strings.Contains(html, wantTag) {
		t.Errorf("%s: html missing %s", name, wantTag)
	}
	if !strings.Contains(html, `alt="UbyHost"`) {
		t.Errorf("%s: host html missing UbyHost logo alt", name)
	}
	if strings.Contains(text, "%(") || strings.Contains(html, "%(") {
		t.Errorf("%s: raw placeholder leaked", name)
	}
	if strings.Contains(subject, "\u2014") || strings.Contains(text, "\u2014") || strings.Contains(html, "\u2014") {
		t.Errorf("%s: em dash found", name)
	}
	ctaCount := strings.Count(html, primaryCTAMarker)
	if expectCTA && ctaCount != 1 {
		t.Errorf("%s: want 1 primary CTA, got %d", name, ctaCount)
	}
	if lang == "vi" && strings.Contains(html, "If the button does not work") {
		t.Errorf("%s: Vietnamese host email leaked English link fallback", name)
	}
}

func TestHostAndBillingEmailsDesignQAAllLanguages(t *testing.T) {
	pub := "https://ubyhost.com"
	app := "https://app.ubyhost.com"
	sup := "support@ubyhost.com"

	for _, lang := range []string{"cs", "en", "vi"} {
		t.Run("billing_invoice_"+lang, func(t *testing.T) {
			c := BuildBillingInvoiceLang(app, pub, sup, lang, "20260042", "20260042", 1490, "15.05.2026", "01.05.2026 – 31.05.2026")
			assertHostMailQA(t, "billing_invoice/"+lang, lang, c.Subject, c.Text, c.HTML, true)
			if !strings.Contains(c.HTML, "20260042") {
				t.Errorf("billing_invoice/%s: missing invoice number", lang)
			}
		})

		t.Run("billing_credit_note_"+lang, func(t *testing.T) {
			c := BuildBillingInvoiceLang(app, pub, sup, lang, "20260043", "20260043", -655, "15.05.2026", "01.05.2026 – 31.05.2026")
			assertHostMailQA(t, "billing_credit_note/"+lang, lang, c.Subject, c.Text, c.HTML, true)
			if strings.Contains(c.Text, "na -655") || strings.Contains(c.Text, "for -655") {
				t.Errorf("billing_credit_note/%s: negative sign leaked into prose: %s", lang, c.Text)
			}
		})

		for _, stage := range []string{"reminder", "second", "paused"} {
			t.Run("billing_overdue_"+stage+"_"+lang, func(t *testing.T) {
				c := BuildBillingOverdueLang(app, pub, sup, lang, stage, "20260042", 1490, "15.05.2026", "29.05.2026")
				assertHostMailQA(t, "billing_overdue/"+stage+"/"+lang, lang, c.Subject, c.Text, c.HTML, true)
			})
		}

		t.Run("billing_paid_"+lang, func(t *testing.T) {
			c := BuildBillingPaidLang(app, pub, sup, lang, "20260042", 1490, "10.05.2026")
			assertHostMailQA(t, "billing_paid/"+lang, lang, c.Subject, c.Text, c.HTML, true)
		})

		for _, days := range []int{7, 3, 0} {
			t.Run("billing_trial_"+lang, func(t *testing.T) {
				c := BuildBillingTrialLang(app, pub, sup, lang, days, "31.05.2026")
				assertHostMailQA(t, "billing_trial/"+lang, lang, c.Subject, c.Text, c.HTML, true)
			})
		}

		t.Run("cancelled_with_guests_"+lang, func(t *testing.T) {
			c, err := BuildCancelledWithGuests(app, pub, lang, "Old Town Loft", "2026-05-05", "cancelled", 42)
			if err != nil {
				t.Fatal(err)
			}
			assertHostMailQA(t, "cancelled_with_guests/"+lang, lang, c.Subject, c.Text, c.HTML, true)
		})

		t.Run("double_booking_"+lang, func(t *testing.T) {
			c := BuildDoubleBookingLang(app, pub, lang, "Old Town Loft",
				StaySpan{From: "2026-05-05", To: "2026-05-08", Source: "airbnb"},
				StaySpan{From: "2026-05-07", To: "2026-05-10", Source: "booking"}, 42)
			assertHostMailQA(t, "double_booking/"+lang, lang, c.Subject, c.Text, c.HTML, true)
		})

		t.Run("filing_stalled_"+lang, func(t *testing.T) {
			c, err := BuildFilingStalled(pub, lang, "Old Town Loft", 4, "auth", app+"/apartments/7", "")
			if err != nil {
				t.Fatal(err)
			}
			assertHostMailQA(t, "filing_stalled/"+lang, lang, c.Subject, c.Text, c.HTML, true)
		})

		t.Run("deadline_at_risk_"+lang, func(t *testing.T) {
			c, err := BuildDeadlineAtRiskLang(pub, lang, "Old Town Loft", "05.05.2026", "08.05.2026 23:59", 2, app+"/reservations/42", false)
			if err != nil {
				t.Fatal(err)
			}
			assertHostMailQA(t, "deadline_at_risk/"+lang, lang, c.Subject, c.Text, c.HTML, true)
		})

		t.Run("guest_question_host_"+lang, func(t *testing.T) {
			c := BuildGuestQuestionHostMailLang(pub, lang, "Old Town Loft", app+"/apartments/7?view=questions")
			assertHostMailQA(t, "guest_question_host/"+lang, lang, c.Subject, c.Text, c.HTML, true)
		})

		t.Run("signup_verify_"+lang, func(t *testing.T) {
			c := BuildSignupVerify(pub, sup, lang, "Prague Stays", "host-ab12", pub+"/signup/verify?t=abc")
			assertHostMailQA(t, "signup_verify/"+lang, lang, c.Subject, c.Text, c.HTML, true)
		})

		t.Run("auth_login_link_"+lang, func(t *testing.T) {
			c, err := BuildLinkMail(pub, sup, "login_link", app+"/login/token", 15, lang)
			if err != nil {
				t.Fatal(err)
			}
			assertHostMailQA(t, "auth_login_link/"+lang, lang, c.Subject, c.Text, c.HTML, true)
		})
	}

	t.Run("ai_budget_operator", func(t *testing.T) {
		c := BuildAIBudget(pub, app, sup, "guest_guide", "2026-05", 45.0, 50.0)
		assertHostMailQA(t, "ai_budget", "en", c.Subject, c.Text, c.HTML, true)
	})
}
