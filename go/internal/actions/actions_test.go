package actions

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestValidateActor(t *testing.T) {
	valid := []Actor{
		{Type: ActorHost, OwnerUserID: 1, ActorUsername: "host1"},
		{Type: ActorHavel, OwnerUserID: 2, ActorUsername: "host2"},
		{Type: ActorMCP, OwnerUserID: 3, GrantID: "uby_mcp_abc"},
		{Type: ActorSystem, OwnerUserID: 4},
	}
	for _, a := range valid {
		if err := ValidateActor(a); err != nil {
			t.Errorf("ValidateActor(%+v) unexpected error: %v", a, err)
		}
	}

	invalid := []struct {
		actor Actor
		code  string
	}{
		{Actor{Type: ActorHost, OwnerUserID: 0}, ErrForbidden},
		{Actor{Type: ActorHost, OwnerUserID: -5}, ErrForbidden},
		{Actor{Type: "unknown", OwnerUserID: 1}, ErrForbidden},
		{Actor{Type: "", OwnerUserID: 1}, ErrForbidden},
	}
	for _, tc := range invalid {
		err := ValidateActor(tc.actor)
		ae, ok := AsActionError(err)
		if !ok || ae.Code != tc.code {
			t.Errorf("ValidateActor(%+v) = %v, want ActionError(%s)", tc.actor, err, tc.code)
		}
	}
}

func TestClampDaysAhead(t *testing.T) {
	cases := map[int]int{
		-10: 7,
		0:   7,
		1:   1,
		7:   7,
		14:  14,
		30:  30,
		31:  30,
		999: 30,
	}
	for in, want := range cases {
		if got := ClampDaysAhead(in); got != want {
			t.Errorf("ClampDaysAhead(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestValidateCreateStayInput(t *testing.T) {
	okIn := CreateStayInput{
		ApartmentID: 42,
		DateFrom:    "2026-07-10",
		DateTo:      "2026-07-13",
		GuestEmail:  "guest@example.com",
		GuestCount:  2,
		Note:        "Late arrival",
	}
	clean, nights, err := ValidateCreateStayInput(okIn)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if nights != 3 || clean.GuestCount != 2 || clean.GuestEmail != "guest@example.com" {
		t.Fatalf("got clean=%+v nights=%d", clean, nights)
	}

	// Default guest count when omitted (0 -> 1).
	defIn := CreateStayInput{ApartmentID: 1, DateFrom: "2026-07-10", DateTo: "2026-07-11"}
	cleanDef, nightsDef, err := ValidateCreateStayInput(defIn)
	if err != nil || cleanDef.GuestCount != 1 || nightsDef != 1 {
		t.Fatalf("default guest count failed: clean=%+v nights=%d err=%v", cleanDef, nightsDef, err)
	}

	badCases := []struct {
		name  string
		in    CreateStayInput
		field string
	}{
		{"missing apartment", CreateStayInput{DateFrom: "2026-07-10", DateTo: "2026-07-12"}, "apartment_id"},
		{"bad date_from", CreateStayInput{ApartmentID: 1, DateFrom: "10.07.2026", DateTo: "2026-07-12"}, "date_from"},
		{"bad date_to", CreateStayInput{ApartmentID: 1, DateFrom: "2026-07-10", DateTo: "invalid"}, "date_to"},
		{"same day", CreateStayInput{ApartmentID: 1, DateFrom: "2026-07-10", DateTo: "2026-07-10"}, "date_to"},
		{"reversed dates", CreateStayInput{ApartmentID: 1, DateFrom: "2026-07-12", DateTo: "2026-07-10"}, "date_to"},
		{"negative guests", CreateStayInput{ApartmentID: 1, DateFrom: "2026-07-10", DateTo: "2026-07-12", GuestCount: -1}, "guest_count"},
		{"too many guests", CreateStayInput{ApartmentID: 1, DateFrom: "2026-07-10", DateTo: "2026-07-12", GuestCount: 21}, "guest_count"},
		{"bad email", CreateStayInput{ApartmentID: 1, DateFrom: "2026-07-10", DateTo: "2026-07-12", GuestEmail: "not-an-email"}, "guest_email"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := ValidateCreateStayInput(tc.in)
			ae, ok := AsActionError(err)
			if !ok {
				t.Fatalf("expected ActionError, got %v", err)
			}
			if ae.Code != ErrInvalidInput || ae.Field != tc.field {
				t.Errorf("got code=%q field=%q, want code=%q field=%q", ae.Code, ae.Field, ErrInvalidInput, tc.field)
			}
			if strings.Contains(ae.MessageCS, "—") || strings.Contains(ae.MessageEN, "—") {
				t.Errorf("error message contains forbidden em dash: %+v", ae)
			}
		})
	}
}

func TestBuildCreateStayPreviewDryRun(t *testing.T) {
	in := CreateStayInput{
		ApartmentID: 7,
		DateFrom:    "2026-08-01",
		DateTo:      "2026-08-05",
		GuestCount:  3,
		GuestEmail:  "a@example.com",
	}
	res := BuildCreateStayPreview("Studio Vinohrady", in, 4, true)
	if !res.DryRun {
		t.Fatal("expected DryRun=true")
	}
	if res.AuditWritten {
		t.Fatal("dry-run must never mark AuditWritten=true")
	}
	if res.Data.ReservationID != 0 {
		t.Fatalf("dry-run must not assign ReservationID, got %d", res.Data.ReservationID)
	}
	if res.Data.ApartmentName != "Studio Vinohrady" || res.Data.Nights != 4 || !res.Data.Overlap {
		t.Fatalf("unexpected preview data: %+v", res.Data)
	}
	if strings.Contains(res.Summary, "—") {
		t.Errorf("summary contains em dash: %q", res.Summary)
	}
}

func TestFormatDraftGuestMessage(t *testing.T) {
	langCS, msgCS := FormatDraftGuestMessage("Byt Karlín", "https://ubyhost.cz/l/abc", "4821", "cs")
	if langCS != "cs" || !strings.Contains(msgCS, "Byt Karlín") || !strings.Contains(msgCS, "https://ubyhost.cz/l/abc") || !strings.Contains(msgCS, "4821") {
		t.Fatalf("bad CS draft: lang=%q msg=%q", langCS, msgCS)
	}
	if strings.Contains(msgCS, "—") {
		t.Errorf("CS message contains em dash")
	}

	langEN, msgEN := FormatDraftGuestMessage("Karlin Flat", "https://ubyhost.cz/l/abc", "", "en")
	if langEN != "en" || !strings.Contains(msgEN, "Karlin Flat") || !strings.Contains(msgEN, "https://ubyhost.cz/l/abc") || strings.Contains(msgEN, "PIN:") {
		t.Fatalf("bad EN draft: lang=%q msg=%q", langEN, msgEN)
	}
	if strings.Contains(msgEN, "—") {
		t.Errorf("EN message contains em dash")
	}
}

func TestMonthOverlapNights(t *testing.T) {
	start := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	next := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		from, to string
		want     int
	}{
		{"2026-07-05", "2026-07-10", 5},
		{"2026-06-28", "2026-07-03", 2},
		{"2026-07-29", "2026-08-03", 3},
		{"2026-06-25", "2026-08-05", 31},
		{"2026-06-01", "2026-07-01", 0},
		{"2026-08-01", "2026-08-05", 0},
	}
	for _, tc := range cases {
		if got := monthOverlapNights(tc.from, tc.to, start, next); got != tc.want {
			t.Errorf("monthOverlapNights(%s, %s) = %d, want %d", tc.from, tc.to, got, tc.want)
		}
	}
}

func TestSQLOwnerScoping(t *testing.T) {
	queries := map[string]string{
		"sqlListArrivals":          sqlListArrivals,
		"sqlActivePropertyCount":   sqlActivePropertyCount,
		"sqlFilingStatus":          sqlFilingStatus,
		"sqlStayFeeApartments":     sqlStayFeeApartments,
		"sqlStayFeeReservations":   sqlStayFeeReservations,
		"sqlOwnerApartmentLink":    sqlOwnerApartmentLink,
		"sqlOwnerApartmentBasic":   sqlOwnerApartmentBasic,
		"sqlStayOverlapCheck":      sqlStayOverlapCheck,
		"sqlStayIdempotencyLookup": sqlStayIdempotencyLookup,
		"sqlInsertManualStay":      sqlInsertManualStay,
		"sqlInsertAudit":           sqlInsertAudit,
	}
	for name, q := range queries {
		if !strings.Contains(q, "owner_user_id") {
			t.Errorf("query %s is missing owner_user_id scoping", name)
		}
	}
	// Ensure GetFilingStatus never selects raw document numbers.
	for _, forbidden := range []string{"doc_number", "visa_number", "signature_png", "birth_date"} {
		if strings.Contains(sqlFilingStatus, forbidden) {
			t.Errorf("sqlFilingStatus must not reference %q", forbidden)
		}
	}
}

func TestActionErrorsOnInvalidInputsWithoutDB(t *testing.T) {
	ctx := context.Background()
	actor := Actor{Type: ActorMCP, OwnerUserID: 10, GrantID: "uby_mcp_test"}

	if _, err := GetStayFeeSummary(ctx, nil, actor, 1999, 5); err == nil {
		t.Fatal("expected error for invalid year")
	}
	if _, err := GetStayFeeSummary(ctx, nil, actor, 2026, 13); err == nil {
		t.Fatal("expected error for invalid month")
	}
	if _, err := GetGuestLink(ctx, nil, nil, actor, 0); err == nil {
		t.Fatal("expected error for apartmentID=0")
	}
	if _, err := CreateStay(ctx, nil, actor, CreateStayInput{ApartmentID: 1, DateFrom: "2026-07-10", DateTo: "2026-07-09"}, true); err == nil {
		t.Fatal("expected error for reversed dates")
	}
}
