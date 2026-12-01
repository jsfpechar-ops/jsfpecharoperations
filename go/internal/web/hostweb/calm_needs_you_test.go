package hostweb

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/calendar"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/stays"
)

func TestCalmNeedsYouBackfillAndPastCutoff(t *testing.T) {
	today := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	overdueCell := layout.DeadlineCell{Level: "overdue", State: "overdue"}

	rows := []stays.Row{
		// 1. iCal stay before feed connected (2026-11-20), 0 guests -> suppressed.
		{
			Reservation: stays.Reservation{ID: 1, ApartmentID: 10, DateFrom: "2026-11-18", DateTo: "2026-11-21", Source: "airbnb", InternalName: "Flat A"},
			Progress:    stays.Progress{Status: "awaiting_guest", Filled: 0, Cell: overdueCell},
		},
		// 2. Manual stay before feed connected, >7d old checkout, 0 guests -> suppressed by 7d cutoff.
		{
			Reservation: stays.Reservation{ID: 2, ApartmentID: 10, DateFrom: "2026-11-10", DateTo: "2026-11-12", Source: "manual", InternalName: "Flat A"},
			Progress:    stays.Progress{Status: "awaiting_guest", Filled: 0, Cell: overdueCell},
		},
		// 3. Past stay WITH submitted guest + failed UbyPort filing -> MUST stay visible (Rule 1).
		{
			Reservation: stays.Reservation{ID: 3, ApartmentID: 10, DateFrom: "2026-11-01", DateTo: "2026-11-03", Source: "airbnb", InternalName: "Flat A"},
			Progress:    stays.Progress{Status: "failed", Filled: 1, Cell: overdueCell},
		},
	}

	files := map[int64]bool{1: true, 2: true, 3: true}
	meta := map[int64]calendar.AptActivityMeta{10: {EarliestFeedDate: "2026-11-20", HasActivity: true}}
	lines, n := calmNeedsYouLines(rows, today, "en", false, files, meta, nil, false)
	if n != 1 || lines[0].StayID != 3 || lines[0].Tone != "red" || lines[0].Archivable {
		t.Fatalf("want only Rule-1 stay #3 red and non-archivable, got %+v", lines)
	}
}

func TestCalmNeedsYouZeroClaimsCollapseAndSnooze(t *testing.T) {
	today := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	overdueCell := layout.DeadlineCell{Level: "overdue", State: "overdue"}

	rows := []stays.Row{
		{
			Reservation: stays.Reservation{ID: 11, ApartmentID: 20, DateFrom: "2026-11-24", DateTo: "2026-11-27", Source: "booking", InternalName: "Flat B"},
			Progress:    stays.Progress{Status: "awaiting_guest", Filled: 0, Cell: overdueCell},
		},
		{
			Reservation: stays.Reservation{ID: 12, ApartmentID: 20, DateFrom: "2026-11-26", DateTo: "2026-11-29", Source: "booking", InternalName: "Flat B"},
			Progress:    stays.Progress{Status: "awaiting_guest", Filled: 0},
		},
		{
			Reservation: stays.Reservation{ID: 13, ApartmentID: 21, DateFrom: "2026-11-25", DateTo: "2026-11-28", Source: "airbnb", InternalName: "Flat C"},
			Progress:    stays.Progress{Status: "awaiting_guest", Filled: 0},
		},
		{
			Reservation: stays.Reservation{ID: 14, ApartmentID: 21, DateFrom: "2026-11-26", DateTo: "2026-11-30", Source: "airbnb", InternalName: "Flat C"},
			Progress:    stays.Progress{Status: "awaiting_guest", Filled: 0},
		},
	}

	files := map[int64]bool{11: true, 12: true, 13: true, 14: true}
	meta := map[int64]calendar.AptActivityMeta{
		20: {EarliestFeedDate: "2026-11-20", HasActivity: false},
		21: {EarliestFeedDate: "2026-11-20", HasActivity: false},
	}

	lines, n := calmNeedsYouLines(rows, today, "en", false, files, meta, nil, false)
	if n != 1 || lines[0].Kind != guestLinkNudgeKind || lines[0].Tone != "amber" {
		t.Fatalf("want 1 collapsed guest_link_nudge card, got %+v", lines)
	}
	if lines[0].Href != propertyGuestsURL(20) {
		t.Fatalf("unexpected href %q", lines[0].Href)
	}
	if strings.Contains(lines[0].Subject, "{count}") || !strings.Contains(lines[0].Subject, "4") {
		t.Fatalf("expected formatted count 4 in subject, got %q", lines[0].Subject)
	}

	// Snoozed hides the collapsed nudge card.
	snoozedLines, sn := calmNeedsYouLines(rows, today, "en", false, files, meta, nil, true)
	if sn != 0 {
		t.Fatalf("snoozed: want 0 lines, got %+v", snoozedLines)
	}
}

func TestCalmNeedsYouArchiveAndRule1(t *testing.T) {
	today := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	overdueCell := layout.DeadlineCell{Level: "overdue", State: "overdue"}

	rows := []stays.Row{
		// Empty overdue stay on active property -> amber + Archivable, suppressed once dismissed.
		{
			Reservation: stays.Reservation{ID: 101, ApartmentID: 30, DateFrom: "2026-11-22", DateTo: "2026-11-25", Source: "airbnb", InternalName: "Active Loft"},
			Progress:    stays.Progress{Status: "awaiting_guest", Filled: 0, Cell: overdueCell},
		},
		// Overdue stay WITH submitted guest -> red + non-Archivable, NEVER suppressed even if dismissed.
		{
			Reservation: stays.Reservation{ID: 102, ApartmentID: 30, DateFrom: "2026-11-22", DateTo: "2026-11-25", Source: "airbnb", InternalName: "Active Loft"},
			Progress:    stays.Progress{Status: "ready", Filled: 1, Cell: overdueCell},
		},
	}
	files := map[int64]bool{101: true, 102: true}
	meta := map[int64]calendar.AptActivityMeta{30: {EarliestFeedDate: "2026-11-01", HasActivity: true}}

	// Before dismiss: stay 102 is red/non-archivable, stay 101 is amber/archivable.
	lines, n := calmNeedsYouLines(rows, today, "en", false, files, meta, nil, false)
	if n != 2 {
		t.Fatalf("before dismiss: want 2 lines, got %+v", lines)
	}
	if lines[0].StayID != 102 || lines[0].Tone != "red" || lines[0].Archivable {
		t.Fatalf("stay 102 must be red and non-archivable, got %+v", lines[0])
	}
	if lines[1].StayID != 101 || lines[1].Tone != "amber" || !lines[1].Archivable {
		t.Fatalf("stay 101 must be amber and archivable, got %+v", lines[1])
	}
	if lines[1].Text == "Police overdue" {
		t.Fatalf("empty stay must not say Police overdue, got %q", lines[1].Text)
	}

	// After dismissing both keys: empty stay 101 is hidden, Rule-1 stay 102 stays visible!
	dismissed := map[string]bool{
		calendar.StayDismissedKey(101): true,
		calendar.StayDismissedKey(102): true,
	}
	linesAfter, nAfter := calmNeedsYouLines(rows, today, "en", false, files, meta, dismissed, false)
	if nAfter != 1 || linesAfter[0].StayID != 102 || linesAfter[0].Tone != "red" {
		t.Fatalf("after dismiss: want only Rule-1 stay 102 red, got %+v", linesAfter)
	}
}

func TestCalmNeedsYouPreLive19EmptyStaysCollapseToOneCalmCard(t *testing.T) {
	today := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	overdueCell := layout.DeadlineCell{Level: "overdue", State: "overdue"}

	rows := make([]stays.Row, 0, 19)
	files := map[int64]bool{}
	for i := int64(1); i <= 19; i++ {
		rows = append(rows, stays.Row{
			Reservation: stays.Reservation{
				ID:           200 + i,
				ApartmentID:  40,
				DateFrom:     "2026-11-24",
				DateTo:       "2026-11-27",
				Source:       "airbnb",
				InternalName: fmt.Sprintf("Pre-live Flat #%d", i),
			},
			Progress: stays.Progress{Status: "awaiting_guest", Filled: 0, Cell: overdueCell},
		})
		files[200+i] = true
	}
	meta := map[int64]calendar.AptActivityMeta{40: {EarliestFeedDate: "2026-11-20", HasActivity: false}}
	lines, n := calmNeedsYouLines(rows, today, "en", false, files, meta, nil, false)
	if n != 1 || lines[0].Kind != guestLinkNudgeKind || lines[0].Tone != "amber" {
		t.Fatalf("want 1 calm amber guest_link_nudge card, got %+v", lines)
	}
	if !strings.Contains(lines[0].Subject, "19") {
		t.Fatalf("expected 19 in subject, got %q", lines[0].Subject)
	}
}

func TestOverviewComfyI18nNoLiteralCount(t *testing.T) {
	for _, lang := range []string{"cs", "en", "vi"} {
		for _, key := range []string{"dashboard.rail.all_properties", "needs_you.guest_link_nudge.body"} {
			got := dashStrings.T(lang, key, map[string]any{"count": 5})
			if strings.Contains(got, "{count}") || strings.Contains(got, "%(count)s") {
				t.Errorf("%s %s left unformatted placeholder: %q", lang, key, got)
			}
			if !strings.Contains(got, "5") {
				t.Errorf("%s %s did not include count 5: %q", lang, key, got)
			}
		}
	}
}

func TestIsNudgeSnoozed(t *testing.T) {
	today := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	if !isNudgeSnoozed("2026-11-20T10:00:00Z", today) {
		t.Fatal("6 days ago should be snoozed")
	}
	if isNudgeSnoozed("2026-11-01T10:00:00Z", today) {
		t.Fatal("25 days ago should not be snoozed")
	}
}
