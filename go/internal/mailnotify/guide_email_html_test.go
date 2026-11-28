package mailnotify

import (
	"os"
	"path/filepath"
	"testing"
)

// TestGuestEmailHTMLWrites emits sample guest mail HTML for Playwright captures when
// UBYHOST_GUEST_EMAIL_MEDIA_DIR is set. Nothing is written in normal CI.
func TestGuestEmailHTMLWrites(t *testing.T) {
	dir := os.Getenv("UBYHOST_GUEST_EMAIL_MEDIA_DIR")
	if dir == "" {
		t.Skip("set UBYHOST_GUEST_EMAIL_MEDIA_DIR")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	base := "https://ubyhost.example"
	write := func(name, html string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(html), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	completionBoth := BuildCompletion(base, CompletionInput{
		Lang: "en", PropertyName: "Demo Flat", Dates: "01.06.2026 – 05.06.2026",
		DoorCode: &CompletionDoorCode{Checkin: "14:00", Checkout: "10:00"},
		EntryCodes: []CompletionEntryCode{
			{Position: 1, Label: "Gate", BeforeDoor: true},
		},
		Guide: &GuestGuide{
			GuideURL:    "https://ubyhost.example/l/demo/501/guide",
			ExternalURL: "https://www.notion.so/page", ExternalHost: "www.notion.so",
		},
	}).HTML
	write("completion-ubyhost-and-external.html", completionBoth)

	completionExt := BuildCompletion(base, CompletionInput{
		Lang: "en", PropertyName: "Sea View", Dates: "10.07.2026 – 12.07.2026",
		Guide: &GuestGuide{ExternalURL: "https://www.notion.so/host-guide", ExternalHost: "www.notion.so"},
	}).HTML
	write("completion-external-only.html", completionExt)

	door := BuildDoorCode(base, DoorCodeInput{
		Lang: "en", PropertyName: "Demo Flat", Checkin: "14:00", Checkout: "10:00",
		Guide: &GuestGuide{GuideURL: "https://ubyhost.example/l/demo/501/guide"},
	}).HTML
	write("door-code-with-guide.html", door)

	claim := BuildClaim(base, ClaimInput{
		Lang: "en", PropertyName: "Demo Flat", Dates: "01.06 – 05.06",
		Link:  "https://ubyhost.example/l/demo/501/claim",
		Guide: &GuestGuide{GuideURL: "https://ubyhost.example/l/demo/501/guide"},
	}).HTML
	write("claim-with-guide.html", claim)

	exp := 2
	reminder := BuildReminderGuest(base, ReminderGuestInput{
		Lang: "en", PropertyName: "Demo Flat", StayURL: "https://ubyhost.example/l/demo/501",
		Filled: 1, Expected: &exp, Stage: GuestReminderDayBefore,
		Guide: &GuestGuide{GuideURL: "https://ubyhost.example/l/demo/501/guide"},
	}).HTML
	write("reminder-with-guide.html", reminder)
}
