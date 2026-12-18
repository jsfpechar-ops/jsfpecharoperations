package briefing

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/exceptions"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
)

func TestOptInSettingKey(t *testing.T) {
	if got := OptInSettingKey(42); got != "morning_brief_enabled_42" {
		t.Fatalf("OptInSettingKey(42) = %q", got)
	}
}

func TestEnabledFromEnv(t *testing.T) {
	cases := map[string]bool{
		"1": true, "true": true, "yes": true, "on": true, " ON ": true,
		"": false, "0": false, "false": false, "no": false,
	}
	for raw, want := range cases {
		getenv := func(string) string { return raw }
		if got := EnabledFromEnv(getenv); got != want {
			t.Errorf("EnabledFromEnv(%q) = %v, want %v", raw, got, want)
		}
	}
}

func sampleBrief() DailyBriefing {
	return DailyBriefing{
		HeadlineCS:         "Žádné kritické problémy. 1 položka ke kontrole.",
		HeadlineEN:         "No critical issues. 1 item(s) to review.",
		ArrivalsNext48h:    []ArrivalItem{{PropertyName: "Byt Vinohrady", DateFrom: "2026-12-05", DateTo: "2026-12-07"}},
		OpenExceptionCount: 1,
		Exceptions: []exceptions.Exception{{
			Title:        "Hlášení odmítnuto <b>x</b>",
			Severity:     exceptions.SeverityCritical,
			PropertyName: "Byt Vinohrady",
		}},
		ZeroTouchRatePct: 87.4,
		TotalStays30d:    8,
	}
}

func TestFormatEmailCS(t *testing.T) {
	subject, text, html := FormatEmail(sampleBrief(), "cs", "https://app.example.test/")
	if subject == "" {
		t.Fatal("empty subject")
	}
	for _, want := range []string{
		"Žádné kritické problémy", "Byt Vinohrady", "2026-12-05", "Hlášení odmítnuto",
		"kritické", "87 %", "https://app.example.test/",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("cs text missing %q:\n%s", want, text)
		}
	}
	assertNoPII(t, text)
	assertNoPII(t, html)
	if strings.Contains(html, "<b>x</b>") {
		t.Error("cs html did not escape exception title")
	}
}

func TestFormatEmailEmptyBriefUsesRenderShell(t *testing.T) {
	empty := DailyBriefing{
		HeadlineCS:         "Vše v pořádku.",
		HeadlineEN:         "All clear.",
		ZeroTouchRatePct:   100,
		TotalStays30d:      3,
		ArrivalsNext48h:    nil,
		OpenExceptionCount: 0,
		Exceptions:         nil,
	}
	subject, text, html := FormatEmail(empty, "cs", "https://app.example.test/")
	for _, want := range []string{"Žádné příjezdy.", "Žádné otevřené položky.", "100 %"} {
		if !strings.Contains(text, want) {
			t.Errorf("cs empty text missing %q:\n%s", want, text)
		}
	}
	if strings.TrimSpace(subject) == "" {
		t.Fatal("empty brief must still have a subject")
	}
	for _, want := range []string{`alt="UbyHost"`, mailnotify.Canvas, "Žádné příjezdy.", "Žádné otevřené položky."} {
		if !strings.Contains(html, want) {
			t.Errorf("cs empty html missing %q", want)
		}
	}
	assertNoPII(t, text)
	assertNoPII(t, html)

	_, enText, enHTML := FormatEmail(empty, "en", "https://app.example.test")
	for _, want := range []string{"No arrivals.", "No open items."} {
		if !strings.Contains(enText, want) {
			t.Errorf("en empty text missing %q:\n%s", want, enText)
		}
	}
	if !strings.Contains(enHTML, `alt="UbyHost"`) || !strings.Contains(enHTML, mailnotify.Canvas) {
		t.Errorf("en empty html missing warm stationery shell")
	}
}

func TestFormatEmailEN(t *testing.T) {
	subject, text, html := FormatEmail(sampleBrief(), "en", "https://app.example.test")
	if !strings.Contains(subject, "morning brief") {
		t.Fatalf("en subject = %q", subject)
	}
	for _, want := range []string{
		"No critical issues", "Byt Vinohrady", "2026-12-07", "Hlášení odmítnuto",
		"critical", "87 %", "Open your dashboard",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("en text missing %q:\n%s", want, text)
		}
	}
	assertNoPII(t, text)
	assertNoPII(t, html)
}

func assertNoPII(t *testing.T, body string) {
	t.Helper()
	if strings.Contains(body, "@") {
		t.Errorf("body contains an email-like address:\n%s", body)
	}
}

func TestSettingsHandlersRequireLoginAndCSRF(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	deps := SettingsDeps{
		Getenv: func(key string) string {
			if key == "UBYHOST_SECRET_KEY" {
				return "briefing-test-secret-key-0123456789abcdef"
			}
			return ""
		},
		Now: func() time.Time { return at },
	}

	get := httptest.NewRecorder()
	SettingsPageHandler(deps).ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/settings/morning-brief", nil))
	if get.Code != http.StatusSeeOther || !strings.HasPrefix(get.Header().Get("Location"), "/login") {
		t.Fatalf("GET without session: code=%d location=%q", get.Code, get.Header().Get("Location"))
	}

	post := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/settings/morning-brief", strings.NewReader("enabled=1"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	SettingsActionHandler(deps).ServeHTTP(post, req)
	if post.Code == http.StatusOK || post.Header().Get("Location") == "/settings/morning-brief?saved=1" {
		t.Fatalf("POST without CSRF or session was accepted: code=%d location=%q", post.Code, post.Header().Get("Location"))
	}
}
