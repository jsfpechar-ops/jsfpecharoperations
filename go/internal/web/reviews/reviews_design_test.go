package reviews

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestDesignSystemInvariants(t *testing.T) {
	tmpl := readFile(t, "templates/reviews.tmpl")
	css := readFile(t, "../../../../static/pms-reviews.css")
	cat := readFile(t, "i18n.json")
	if !strings.Contains(tmpl, `{{define "reviews.head"}}<link rel="stylesheet" href="/static/pms-reviews.css`) {
		t.Fatal("reviews.head stylesheet slot missing")
	}
	hexRe := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`)
	accRe := regexp.MustCompile(`--acc\b`)
	keyRe := regexp.MustCompile(`\bt "([^"]+)"`)
	var doc map[string]map[string]string
	if err := json.Unmarshal([]byte(cat), &doc); err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{"template": tmpl, "css": css} {
		if hexRe.MatchString(src) || accRe.MatchString(src) {
			t.Fatalf("%s: raw hex colour or undefined --acc token", name)
		}
		if strings.Contains(src, "style=") || strings.Contains(src, "<style") {
			t.Fatalf("%s: inline style", name)
		}
		if strings.ContainsAny(src, "—–") {
			t.Fatalf("%s: em or en dash", name)
		}
		if strings.Contains(src, "ui-sub") {
			t.Fatalf("%s: grey subtitle class", name)
		}
	}
	for _, m := range keyRe.FindAllStringSubmatch(tmpl, -1) {
		if _, ok := doc["cs"][m[1]]; !ok {
			t.Fatalf("template key %q missing from catalogue", m[1])
		}
	}
	if len(doc["cs"]) != len(doc["en"]) {
		t.Fatalf("CS/EN key count differs: %d vs %d", len(doc["cs"]), len(doc["en"]))
	}
	for lang, keys := range doc {
		for k, v := range keys {
			if _, ok := doc[map[string]string{"cs": "en", "en": "cs"}[lang]][k]; !ok {
				t.Fatalf("%s key %q has no counterpart", lang, k)
			}
			if strings.ContainsAny(v, "—–") {
				t.Fatalf("%s key %q contains an em or en dash", lang, k)
			}
		}
	}
}
