package exceptions

import "testing"

func TestExceptionStateMachinePinned(t *testing.T) {
	states := []string{StateOpen, StateSnoozed, StateResolved, StateExpired}
	allowed := map[[2]string]bool{
		{StateOpen, StateSnoozed}:     true,
		{StateOpen, StateResolved}:    true,
		{StateOpen, StateExpired}:     true,
		{StateSnoozed, StateOpen}:     true,
		{StateSnoozed, StateResolved}: true,
		{StateSnoozed, StateExpired}:  true,
	}
	for _, from := range states {
		for _, to := range states {
			want := allowed[[2]string{from, to}]
			if got := CanTransition(from, to); got != want {
				t.Errorf("CanTransition(%q, %q) = %v, want %v", from, to, got, want)
			}
		}
	}
}

func TestCatalogueCompleteAndAlertMapping(t *testing.T) {
	if len(Catalogue) != 12 {
		t.Fatalf("expected 12 canonical exception codes, got %d", len(Catalogue))
	}
	for code, def := range Catalogue {
		if def.Code != code || def.TitleCS == "" || def.TitleEN == "" || def.Fixer == "" || len(def.OneTapActions) == 0 {
			t.Errorf("incomplete catalogue entry %q: %+v", code, def)
		}
	}
	cases := map[string]string{
		"ical_sync_failed":         CodeFeedBroken,
		"double_booking":           CodeDatesOverlap,
		"guest_incomplete_checkin": CodeGuestDataMissing,
		"submission_rejected":      CodeFilingRejected,
		"filing_stalled":           CodeFilingUnanswered,
		"ubyport_auth_failed":      CodePoliceSetupIncomplete,
		"door_code_failed":         CodeLockCodeFailed,
		"leon_question":            CodeLeonQuestionEscalated,
	}
	for alertKind, want := range cases {
		if got := MapAlertKindToCode(alertKind); got != want {
			t.Errorf("MapAlertKindToCode(%q) = %q, want %q", alertKind, got, want)
		}
	}
}

func TestSortByUrgency(t *testing.T) {
	items := []Exception{
		{Code: CodeFeeRateMissing, Severity: SeverityInfo, CreatedAt: "2026-12-01T12:00:00Z"},
		{Code: CodeFilingRejected, Severity: SeverityCritical, CreatedAt: "2026-12-01T08:00:00Z"},
		{Code: CodeLockCodeFailed, Severity: SeverityWarning, CreatedAt: "2026-12-01T10:00:00Z"},
	}
	SortByUrgency(items)
	if items[0].Severity != SeverityCritical || items[1].Severity != SeverityWarning || items[2].Severity != SeverityInfo {
		t.Fatalf("unexpected sort order: %+v", items)
	}
}
