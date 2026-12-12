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
			{Position: 1, Label: "Gate", BeforeDoor: true},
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
	if !strings.Contains(out.HTML, `href="https://www.notion.so/x"`) {
		t.Fatal("external guide must be clickable link when both guides exist")
	}
	if !strings.Contains(out.HTML, BrandAction) {
		t.Fatal("UbyHost guide must use primary terracotta button")
	}
	if strings.Contains(out.HTML, "1111") {
		t.Fatal("plaintext code in html")
	}
}

func TestBuildCompletionEntryCodeInstructions(t *testing.T) {
	hint := "Dial 9 for the building"
	out := BuildCompletion("https://example.com", CompletionInput{
		Lang:         "en",
		PropertyName: "Flat",
		Dates:        "01.06.2026 – 05.06.2026",
		EntryCodes: []CompletionEntryCode{
			{Position: 1, Label: "Gate", Instructions: hint, BeforeDoor: true},
		},
	})
	if !strings.Contains(out.Text, hint) {
		t.Fatalf("instructions missing from text: %s", out.Text)
	}
	if !strings.Contains(out.HTML, hint) {
		t.Fatalf("instructions missing from html")
	}
}

func TestBuildCompletionD5ArrivalOrder(t *testing.T) {
	out := BuildCompletion("https://example.com", CompletionInput{
		Lang:         "en",
		PropertyName: "Flat",
		Dates:        "01.06.2026 – 05.06.2026",
		DoorCode:     &CompletionDoorCode{Checkin: "14:00", Checkout: "10:00"},
		EntryCodes: []CompletionEntryCode{
			{Position: 1, Label: "Gate", BeforeDoor: true},
			{Position: 2, Label: "Building entrance", BeforeDoor: true},
			{Position: 2, Label: "Garage"},
			{Position: 3, Label: "Bike room"},
		},
	})
	for _, body := range []string{out.Text, out.HTML} {
		gate := strings.Index(body, "Gate")
		building := strings.Index(body, "Building entrance")
		door := strings.Index(body, "Your door code")
		garage := strings.Index(body, "Garage")
		bike := strings.Index(body, "Bike room")
		if gate < 0 || building < 0 || door < 0 || garage < 0 || bike < 0 {
			t.Fatalf("missing section in output")
		}
		if !(gate < building && building < door && door < garage && garage < bike) {
			t.Fatalf("D5 order wrong in output: gate=%d building=%d door=%d garage=%d bike=%d\n%s",
				gate, building, door, garage, bike, body)
		}
	}
}
