package exceptions

import (
	"context"
	"testing"
	"time"
)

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

func TestSortByUrgencyDeadlineWithinSeverity(t *testing.T) {
	items := []Exception{
		{Title: "warn-no-deadline", Severity: SeverityWarning, CreatedAt: "2026-12-04T10:00:00Z"},
		{Title: "crit-no-deadline-new", Severity: SeverityCritical, CreatedAt: "2026-12-04T09:00:00Z"},
		{Title: "crit-deadline-late", Severity: SeverityCritical, DeadlineAt: "2026-12-10T00:00:00Z", CreatedAt: "2026-12-01T00:00:00Z"},
		{Title: "crit-deadline-early", Severity: SeverityCritical, DeadlineAt: "2026-12-06T00:00:00Z", CreatedAt: "2026-12-02T00:00:00Z"},
		{Title: "crit-no-deadline-old", Severity: SeverityCritical, CreatedAt: "2026-12-01T09:00:00Z"},
		{Title: "warn-deadline", Severity: SeverityWarning, DeadlineAt: "2026-12-20T00:00:00Z", CreatedAt: "2026-11-01T00:00:00Z"},
		{Title: "info-deadline", Severity: SeverityInfo, DeadlineAt: "2026-12-01T00:00:00Z", CreatedAt: "2026-11-01T00:00:00Z"},
	}
	SortByUrgency(items)
	want := []string{
		"crit-deadline-early",
		"crit-deadline-late",
		"crit-no-deadline-new",
		"crit-no-deadline-old",
		"warn-deadline",
		"warn-no-deadline",
		"info-deadline",
	}
	for i, w := range want {
		if items[i].Title != w {
			t.Fatalf("position %d: got %q, want %q (full: %+v)", i, items[i].Title, w, items)
		}
	}
}

func TestListOpenAgentExceptionsNilPool(t *testing.T) {
	got, err := ListOpenAgentExceptions(context.Background(), nil, 7, "cs", 10)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("want empty non-nil slice, got %#v", got)
	}
}

func TestRaiseAndTransitionRejectNilPoolWithoutPanic(t *testing.T) {
	if _, err := Raise(context.Background(), nil, RaiseInput{OwnerUserID: 1, Code: CodeFeedBroken}, time.Now()); err != ErrTableNotReady {
		t.Fatalf("Raise with nil pool: want ErrTableNotReady, got %v", err)
	}
	if err := Transition(context.Background(), nil, 1, 1, StateResolved, "host", "", time.Now()); err != ErrTableNotReady {
		t.Fatalf("Transition with nil pool: want ErrTableNotReady, got %v", err)
	}
}
