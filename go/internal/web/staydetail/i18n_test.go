package staydetail

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var staydetailKeyRE = regexp.MustCompile(`"((?:stay|guest|common|confirm|status|hint|host|nav|reports|invoice|guide|workflows?|archive)\.[a-z0-9_.]+)"`)

func TestEveryKeyTheCodeReadsIsInTheCatalog(t *testing.T) {
	for _, lang := range []string{"en", "cs"} {
		for _, file := range staydetailSourceFiles(t) {
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range staydetailKeyRE.FindAllStringSubmatch(string(raw), -1) {
				key := m[1]
				if strings.HasSuffix(key, ".") {
					continue
				}
				if staydetailDynamicKey(key) {
					continue
				}
				if _, ok := catalog[lang][key]; !ok {
					t.Errorf("%s: %q is not in the %s catalog; add to i18n_keys.txt and regenerate", filepath.Base(file), key, lang)
				}
			}
		}
	}
	if catalog.T("cs", "stays.title", nil) == "stays.title" {
		t.Error("Czech staydetail catalog is empty")
	}
}

func staydetailDynamicKey(key string) bool {
	return strings.HasPrefix(key, "stays.filter.state.") ||
		strings.HasPrefix(key, "guest.doc_type.") ||
		strings.HasPrefix(key, "stay.detail.settings.state.") ||
		strings.HasPrefix(key, "flash.error.") ||
		strings.HasPrefix(key, "send_controls.send_hint_key")
}

func staydetailSourceFiles(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, pattern := range []string{"*.go", "templates/*.tmpl"} {
		files, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			out = append(out, f)
		}
	}
	return out
}

func TestWeekdayLocalized(t *testing.T) {
	// 2026-11-30 is Monday through 2026-12-06 Sunday.
	dates := []string{
		"2026-11-30", "2026-12-01", "2026-12-02", "2026-12-03",
		"2026-12-04", "2026-12-05", "2026-12-06",
	}
	wants := map[string][]string{
		"en":      {"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"},
		"cs":      {"po", "út", "st", "čt", "pá", "so", "ne"},
		"vi":      {"T2", "T3", "T4", "T5", "T6", "T7", "CN"},
		"unknown": {"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"},
	}
	for lang, expected := range wants {
		for i, d := range dates {
			if got := weekday(lang, d); got != expected[i] {
				t.Errorf("weekday(%q, %q) = %q, want %q", lang, d, got, expected[i])
			}
		}
	}
	if got := weekday("cs", "not-a-date"); got != "" {
		t.Errorf("weekday invalid = %q, want empty", got)
	}
}
