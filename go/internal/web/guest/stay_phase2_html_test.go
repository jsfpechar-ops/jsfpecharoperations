package guest

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

)

// TestPhase2StayHTMLWrites emits stay-page HTML for Playwright layout captures (phase 2).
func TestPhase2StayHTMLWrites(t *testing.T) {
	if os.Getenv("UBYHOST_WRITE_STAY_PHASE2_HTML") == "" {
		t.Skip("set UBYHOST_WRITE_STAY_PHASE2_HTML=1")
	}
	dir := os.Getenv("UBYHOST_STAY_PHASE2_HTML_DIR")
	if dir == "" {
		dir = "/cursor/stores/bc-eb896ed6-3d79-4d49-9708-879bf68d29b0/media/phase-2"
	}
	cases := map[string]stayView{
		"stay-door-codes-guide": {
			Page: Page{Lang: "en"},
			AccessBlock: &stayAccessBlock{
				ShowTitle: true,
				Lines: []stayAccessLine{
					{Label: "Gate", Code: "1001"},
					{Label: "Building entrance", Code: "2002"},
					{Label: "Your door code", Door: &doorCodeCard{State: "issued", PIN: "4815", Checkin: "14:00", Checkout: "10:00"}},
				},
			},
			GuideBlock:  &stayGuideBlock{OpenOursURL: "guide", ExternalURL: "https://www.notion.so/page", ExternalHost: "www.notion.so", ShowHostExtra: true},
			StayFrom:    "2026-06-01", StayTo: "2026-06-05",
			Base:        "/l/demo/501",
			HasExpected: true, Expected: 2, Filled: 2, HasRemaining: true, Remaining: 0, Confirmed: true,
		},
		"stay-codes-external-guide": {
			Page: Page{Lang: "en"},
			AccessBlock: &stayAccessBlock{
				ShowTitle: true,
				Lines: []stayAccessLine{
					{Label: "Garage", Code: "9000"},
				},
			},
			GuideBlock:  &stayGuideBlock{ExternalURL: "https://www.notion.so/page", ExternalHost: "www.notion.so"},
			StayFrom:    "2026-06-01", StayTo: "2026-06-05",
			Base:        "/l/demo/501",
			HasExpected: true, Expected: 1, Filled: 1, HasRemaining: true, Remaining: 0, Confirmed: true,
		},
		"stay-outside-window": {
			Page: Page{Lang: "en"},
			AccessBlock: &stayAccessBlock{
				ShowTitle: true,
				Lines: []stayAccessLine{
					{Label: "Your door code", Door: &doorCodeCard{State: "preparing"}},
				},
			},
			StayFrom: "2026-12-01", StayTo: "2026-12-05",
			Base:     "/l/demo/501",
			HasExpected: true, Expected: 1, Filled: 1, HasRemaining: true, Remaining: 0, Confirmed: true,
		},
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, view := range cases {
		var buf bytes.Buffer
		if err := staySet.ExecuteTemplate(&buf, "guest.base", view); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		path := filepath.Join(dir, name+".html")
		if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}