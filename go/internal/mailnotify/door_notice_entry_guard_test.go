package mailnotify

import (
	"strings"
	"testing"
)

func TestDoorCodeNoticeNeverMentionsEntryCodes(t *testing.T) {
	env := DoorCodeMailEnv{PublicBaseURL: "https://example.com", AppBaseURL: "https://example.com"}
	out := BuildDoorCodeNotice(env, DoorCodeNoticeIn{
		DoorCodeID:    1,
		ReservationID: 2,
		Variant:       "failed",
		PropertyName:  "Flat",
		DateFrom:      "2026-06-01",
		HasPin:        true,
		Pin:           "9999",
	})
	body := out.Text + out.HTML
	for _, bad := range []string{"{{entry_code", "entry_code_enc", "Gate:", "Garage:"} {
		if strings.Contains(body, bad) {
			t.Fatalf("notice contains %q", bad)
		}
	}
}
