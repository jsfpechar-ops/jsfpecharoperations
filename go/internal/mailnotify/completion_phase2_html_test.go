package mailnotify

import (
	"os"
	"path/filepath"
	"testing"
)

// TestPhase2ReceiptHTMLWrites emits completion receipt HTML for Playwright captures (phase 2).
func TestPhase2ReceiptHTMLWrites(t *testing.T) {
	dir := os.Getenv("UBYHOST_PHASE2_MEDIA_DIR")
	if dir == "" {
		t.Skip("set UBYHOST_PHASE2_MEDIA_DIR to write receipt HTML")
	}
	out := BuildCompletion("https://ubyhost.example", CompletionInput{
		Lang:         "en",
		PropertyName: "Demo Flat",
		Dates:        "01.06.2026 – 05.06.2026",
		DoorCode:     &CompletionDoorCode{Checkin: "14:00", Checkout: "10:00"},
		EntryCodes: []CompletionEntryCode{
			{Position: 1, Label: "Gate", BeforeDoor: true},
			{Position: 2, Label: "Building entrance", BeforeDoor: true},
			{Position: 3, Label: "Garage"},
		},
		Guide: &CompletionGuide{
			GuideURL:     "https://ubyhost.example/l/demo/501/guide",
			ExternalURL:  "https://www.notion.so/page",
			ExternalHost: "www.notion.so",
		},
		SentDetails: false,
	})
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "receipt-door-codes-guide.html")
	if err := os.WriteFile(path, []byte(out.HTML), 0o644); err != nil {
		t.Fatal(err)
	}
}
