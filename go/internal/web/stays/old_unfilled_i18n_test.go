package stays

import (
	"strings"
	"testing"
)

func TestOldUnfilledI18nFormatsCount(t *testing.T) {
	keys := []string{
		"stays.old_unfilled.label",
		"stays.old_unfilled.confirm",
		"stays.old_unfilled.archived",
	}
	for _, lang := range []string{"cs", "en", "vi"} {
		for _, key := range keys {
			got := catalog.T(lang, key, map[string]any{"count": 12})
			if strings.Contains(got, "{count}") || strings.Contains(got, "%(count)s") {
				t.Errorf("%s %s left unformatted placeholder: %q", lang, key, got)
			}
			if !strings.Contains(got, "12") {
				t.Errorf("%s %s missing formatted count 12: %q", lang, key, got)
			}
		}
	}
}
