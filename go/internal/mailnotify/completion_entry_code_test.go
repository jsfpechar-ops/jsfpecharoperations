package mailnotify

import (
	"strings"
	"testing"
)

func TestBuildCompletionEntryCodeMarkers(t *testing.T) {
	out := BuildCompletion("https://example.com", CompletionInput{
		Lang:         "en",
		PropertyName: "Flat",
		Dates:        "01.06.2026 – 05.06.2026",
		EntryCodes: []CompletionEntryCode{
			{Position: 1, Label: "Gate"},
			{Position: 2, Label: "Garage"},
		},
		Guide: &CompletionGuide{
			GuideURL:     "https://example.com/l/t/1/guide",
			ExternalURL:  "https://www.notion.so/x",
			ExternalHost: "www.notion.so",
		},
	})
	if !strings.Contains(out.Text, "{{entry_code_1}}") || !strings.Contains(out.Text, "{{entry_code_2}}") {
		t.Fatalf("markers in text: %s", out.Text)
	}
	if strings.Contains(out.Text, "{{entry_code_3}}") {
		t.Fatal("unexpected third marker")
	}
	if !strings.Contains(out.Text, "Codes can change") {
		t.Fatal("change note")
	}
	if !strings.Contains(out.Text, "www.notion.so") {
		t.Fatal("guide external")
	}
	if strings.Contains(out.HTML, "1111") {
		t.Fatal("plaintext code in html")
	}
}
