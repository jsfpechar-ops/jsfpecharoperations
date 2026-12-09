package pmscal

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

func TestPricingDesignSystemAndI18n(t *testing.T) {
	src := readFile(t, "templates/pricing.tmpl")
	if !strings.Contains(src, `{{define "pricing.head"}}<link rel="stylesheet" href="/static/pms-calendar.css`) {
		t.Error("pricing.head stylesheet slot missing")
	}
	if n := strings.Count(src, "ui-btn-primary"); n != 1 {
		t.Errorf("pricing has %d ui-btn-primary, want exactly 1", n)
	}
	checkNoRawStyling(t, "templates/pricing.tmpl")

	var cat map[string]map[string]string
	if err := json.Unmarshal(calendarI18nJSON, &cat); err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`\{\{t "([^"]+)"`).FindAllStringSubmatch(src, -1) {
		if _, ok := cat["cs"][m[1]]; !ok {
			t.Errorf("pricing template key %q missing in cs", m[1])
		}
		if _, ok := cat["en"][m[1]]; !ok {
			t.Errorf("pricing template key %q missing in en", m[1])
		}
	}
	for k := range cat["cs"] {
		if _, ok := cat["en"][k]; !ok {
			t.Errorf("key %q missing in en", k)
		}
	}
}
