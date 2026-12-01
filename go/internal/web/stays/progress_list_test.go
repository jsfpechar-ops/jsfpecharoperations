package stays

import (
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/validation"
)

const miniSig = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAQAAAAECAAAAACMmsGiAAAAC0lEQVR42mNgwAQAABQAAe5aaQkAAAAASUVORK5CYII="

func completeForeignRow(stayFrom, stayTo string) validation.GuestRow {
	return validation.GuestRow{
		FirstName: "JAN", Surname: "NOVAK", BirthDate: "01011990",
		Nationality: "DEU", DocNumber: "C01X00T47",
		ResStreet: "Hauptstrasse 5", ResCity: "Berlin", ResCountry: "DEU",
		Purpose: "99", StayFrom: stayFrom, StayTo: stayTo,
		SignaturePNG: miniSig,
	}
}

func TestScheduledSendCompact(t *testing.T) {
	hours24 := int64(24)
	ch15 := 15
	ci := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	at := time.Date(2026, 5, 29, 10, 0, 0, 0, time.UTC)

	res := Reservation{
		ID: 1, Status: "active", Source: "manual",
		DateFrom: "2026-06-01", DateTo: "2026-06-04",
		AutomationMode: "scheduled", SubmitAfterHours: &hours24,
	}
	prog := Progress{
		Status: "ready", HasAnchor: true, Anchor: ci,
	}
	sig := JourneySignal{AutomationMode: "scheduled", CheckinHour: &ch15}
	guests := []progGuest{{
		nationality: "DEU", submitState: "pending",
		submittedRef: "2026-05-29T10:00:00Z",
		row:          completeForeignRow("2026-06-01", "2026-06-04"),
	}}

	if got := scheduledSendCompact(res, prog, sig, guests, at); got != "02.06. 15:00" {
		t.Fatalf("scheduled compact = %q, want 02.06. 15:00", got)
	}

	imm := res
	imm.AutomationMode = "immediate"
	if got := scheduledSendCompact(imm, prog, JourneySignal{AutomationMode: "immediate", CheckinHour: &ch15}, guests, at); got != "01.06. 15:00" {
		t.Fatalf("immediate compact = %q, want 01.06. 15:00", got)
	}

	manual := res
	manual.AutomationMode = "manual"
	if got := scheduledSendCompact(manual, prog, JourneySignal{AutomationMode: "manual"}, guests, at); got != "" {
		t.Fatalf("manual mode = %q, want empty", got)
	}
	reported := prog
	reported.Status = "reported"
	if got := scheduledSendCompact(res, reported, sig, guests, at); got != "" {
		t.Fatalf("reported stay = %q, want empty", got)
	}
	cancelled := res
	cancelled.Status = "cancelled"
	if got := scheduledSendCompact(cancelled, prog, sig, guests, at); got != "" {
		t.Fatalf("cancelled stay = %q, want empty", got)
	}
}

func TestListProgressManualFiledAndVerification(t *testing.T) {
	today := time.Date(2026, 6, 8, 0, 0, 0, 0, time.UTC)
	st := listStay{dateFrom: "2026-06-10", dateTo: "2026-06-14", declared: int64Ptr(1)}

	manual := []progGuest{{
		nationality: "DEU", submitState: "sent", manualFiledAt: "2026-06-09T12:00:00Z",
		row: validation.GuestRow{Nationality: "DEU"},
	}}
	p := listProgress(st, manual, today)
	if p.filled != 1 || p.status != "reported" || p.reported != 1 || len(p.reportable) != 1 {
		t.Fatalf("manual filed: %+v, want filled=1 reported status", p)
	}

	verify := []progGuest{{
		nationality: "DEU", submitState: "pending",
		row: completeForeignRow("2026-06-10", "2026-06-14"),
	}}
	p = listProgress(st, verify, today)
	if p.status != "awaiting_verification" || len(p.reportable) != 1 {
		t.Fatalf("awaiting_verification: status=%q reportable=%d", p.status, len(p.reportable))
	}
}

func TestListDeadlineCellFiledLate(t *testing.T) {
	st := listStay{dateFrom: "2026-06-01", dateTo: "2026-06-04"}
	guests := []progGuest{{
		nationality: "DEU", submitState: "sent",
		submittedAt: "2026-06-05T14:00:00Z",
		row:         completeForeignRow("2026-06-01", "2026-06-04"),
	}}
	p := listProg{status: "reported", reported: 1, reportable: guests, filled: 1}
	at := time.Date(2026, 6, 6, 10, 0, 0, 0, time.UTC)

	cell, ok := listDeadlineCell(st, p, guests, at)
	if !ok || cell.State != "filed_late" || cell.LateHours < 1 {
		t.Fatalf("late filing cell = %+v ok=%v, want filed_late", cell, ok)
	}

	onTime := guests
	onTime[0].submittedAt = "2026-06-03T10:00:00Z"
	cell, ok = listDeadlineCell(st, p, onTime, at)
	if !ok || cell.State != "filed_on_time" || cell.Level != "done" {
		t.Fatalf("on-time cell = %+v, want filed_on_time/done", cell)
	}
}

func TestSendControlsImmediateDisablesManualSend(t *testing.T) {
	res := Reservation{DateFrom: "2026-06-01", AutomationMode: "immediate"}
	foreign := progGuest{
		nationality: "DEU", submitState: "pending",
		row: validation.GuestRow{Nationality: "DEU", SignaturePNG: "imported"},
	}
	p := listProg{status: "ready", reportable: []progGuest{foreign}}
	got := sendControls(res, "immediate", p, []progGuest{foreign})
	if got.SendEnabled {
		t.Fatal("immediate automation must not expose manual send on the stays list")
	}
	manual := sendControls(res, "manual", p, []progGuest{foreign})
	if !manual.SendEnabled {
		t.Fatal("manual mode ready stay should allow send when guests are pending")
	}
}

func int64Ptr(v int64) *int64 { return &v }
