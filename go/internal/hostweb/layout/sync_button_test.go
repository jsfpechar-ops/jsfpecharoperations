package layout

import (
	"os"
	"strings"
	"testing"
)

func TestSyncCalendarsLabelResolvesInEveryLanguage(t *testing.T) {
	want := map[string]string{
		"cs": "Aktualizovat kalendáře",
		"en": "Update calendars",
		"vi": "Cập nhật lịch",
	}
	for lang, label := range want {
		got := Strings.T(lang, "dashboard.sync_calendars", map[string]any{})
		if got != label {
			t.Errorf("%s: got %q, want %q", lang, got, label)
		}
		if got == "dashboard.sync_calendars" {
			t.Errorf("%s: raw key rendered", lang)
		}
	}
}

func TestSyncCalendarsButtonRendersCSRFActionAndLabel(t *testing.T) {
	c := &reqCtx{lang: "cs", layout: Strings, csrf: "tok-123"}
	h, err := c.syncCalendarsButton("/?cal_view=auto")
	if err != nil {
		t.Fatal(err)
	}
	out := string(h)
	for _, want := range []string{
		`<form method="post" action="/sync" class="sync-cta-form" data-no-skeleton>`,
		`<input type="hidden" name="return_to" value="/?cal_view=auto">`,
		`<input type="hidden" name="_csrf" value="tok-123">`,
		`class="ui-btn ui-btn-secondary sync-btn"`,
		"Aktualizovat kalendáře",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("sync button missing %q in %s", want, out)
		}
	}
	if strings.Contains(out, "dashboard.sync_calendars") {
		t.Errorf("raw label key rendered: %s", out)
	}
}

func TestSyncCalendarsButtonEscapesCSRFToken(t *testing.T) {
	c := &reqCtx{lang: "en", layout: Strings, csrf: `"><script>alert(1)</script>`}
	h, err := c.syncCalendarsButton("/")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(h), "<script>") {
		t.Fatalf("csrf token not escaped: %s", h)
	}
}

func TestI18nKeysListResolvesInCsAndEn(t *testing.T) {
	raw, err := os.ReadFile("i18n_keys.txt")
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, line := range strings.Split(string(raw), "\n") {
		key := strings.TrimSpace(line)
		if key == "" || strings.HasPrefix(key, "#") || strings.HasSuffix(key, "*") {
			continue
		}
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		t.Fatal("i18n_keys.txt has no keys")
	}
	for _, key := range keys {
		for _, lang := range []string{"cs", "en"} {
			if Strings.T(lang, key, map[string]any{}) == key {
				t.Errorf("key %q has no %s translation", key, lang)
			}
		}
	}
}
