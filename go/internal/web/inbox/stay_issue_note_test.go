package inbox

import (
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
)

func TestDecryptCleanerIssueNoteOpensOnlyWithKey(t *testing.T) {
	env := func(k string) string {
		if k == "UBYHOST_SECRET_KEY" {
			return "test-secret-key-for-cleaner-issue-note"
		}
		return ""
	}
	now := time.Date(2026, 12, 10, 11, 0, 0, 0, time.UTC)
	keys, err := secure.LoadDataKeys(env)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := keys.EncryptString("  Lamp broken  ")
	if err != nil {
		t.Fatal(err)
	}
	if got := decryptCleanerIssueNote(env, enc, now); got != "Lamp broken" {
		t.Fatalf("decrypted = %q, want %q", got, "Lamp broken")
	}
	if got := decryptCleanerIssueNote(env, "", now); got != "" {
		t.Fatalf("empty token = %q, want empty", got)
	}
	if got := decryptCleanerIssueNote(env, "not-a-token", now); got != "" {
		t.Fatalf("garbage token = %q, want empty", got)
	}
	noKey := func(string) string { return "" }
	if got := decryptCleanerIssueNote(noKey, enc, now); got != "" {
		t.Fatalf("missing key = %q, want empty", got)
	}
}

func TestStayRailCarriesCleanerIssueNote(t *testing.T) {
	rail := stayRailFromDetails(StayDetails{HasStay: true, CleanerIssueNote: "Lamp", CleanerIssueReportedAt: "2026-12-10"})
	if rail == nil || rail.CleanerIssueNote != "Lamp" || rail.CleanerIssueReportedAt != "2026-12-10" {
		t.Fatalf("rail = %+v", rail)
	}
	if stayRailFromDetails(StayDetails{}) != nil {
		t.Fatal("a stay without a reservation must have no rail")
	}
}
