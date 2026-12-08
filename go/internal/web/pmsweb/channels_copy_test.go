package pmsweb

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestChannexOriginIsSchemeAndHostOnly(t *testing.T) {
	cases := map[string]string{
		"https://staging.channex.io":     "https://staging.channex.io",
		"https://app.channex.io/x/y?z=1": "https://app.channex.io",
		"":                               channelsDefaultBaseURL,
		"not a url":                      channelsDefaultBaseURL,
	}
	for in, want := range cases {
		if got := channexOrigin(in); got != want {
			t.Fatalf("channexOrigin(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestChannelsI18nParityAndCopy(t *testing.T) {
	raw, err := os.ReadFile("i18n.json")
	if err != nil {
		t.Fatal(err)
	}
	var cat map[string]map[string]string
	if err := json.Unmarshal(raw, &cat); err != nil {
		t.Fatal(err)
	}
	cs, en := cat["cs"], cat["en"]
	if len(cs) == 0 || len(cs) != len(en) {
		t.Fatalf("catalog sizes cs=%d en=%d", len(cs), len(en))
	}
	for k := range cs {
		if _, ok := en[k]; !ok {
			t.Fatalf("key %q missing in en", k)
		}
	}
	for lang, m := range cat {
		for k, v := range m {
			if strings.Contains(v, "\u2014") {
				t.Fatalf("%s %q contains an em dash", lang, k)
			}
		}
	}
}

func TestChannelsTemplateNoInlineStyleAndKeysExist(t *testing.T) {
	raw, err := os.ReadFile("templates/channels.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, bad := range []string{"<style", "style=", "\u2014"} {
		if strings.Contains(s, bad) {
			t.Fatalf("template contains %q", bad)
		}
	}
	if hex := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`).FindString(s); hex != "" {
		t.Fatalf("template contains raw hex colour %q", hex)
	}
	var cat map[string]map[string]string
	if err := json.Unmarshal(channelsI18nJSON, &cat); err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`\{\{t "([^"]+)"`).FindAllStringSubmatch(s, -1) {
		if _, ok := cat["cs"][m[1]]; !ok {
			t.Fatalf("template key %q missing in cs", m[1])
		}
		if _, ok := cat["en"][m[1]]; !ok {
			t.Fatalf("template key %q missing in en", m[1])
		}
	}
}

func TestChannelsDesignSystemInvariants(t *testing.T) {
	raw, err := os.ReadFile("templates/channels.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if !strings.Contains(s, `{{define "channels.head"}}<link rel="stylesheet" href="/static/pms-channels.css`) {
		t.Error("channels.head stylesheet slot missing")
	}
	if n := strings.Count(s, "ui-btn-primary"); n > 1 {
		t.Errorf("channels has %d ui-btn-primary, want at most 1", n)
	}
	files, err := filepath.Glob("../../../../static/pms-*.css")
	if err != nil || len(files) == 0 {
		t.Fatalf("no static/pms-*.css found: %v", err)
	}
	hex := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`)
	for _, f := range files {
		css, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if c := string(css); strings.Contains(c, "var(--acc)") || hex.MatchString(c) {
			t.Errorf("%s has var(--acc) or a raw hex colour", f)
		}
	}
}
