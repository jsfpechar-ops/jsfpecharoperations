package ai

import (
	"strings"
	"testing"
)

func TestEvaluateCheckInStatus(t *testing.T) {
	tests := []struct {
		name       string
		registered int
		expected   int
		want       CheckInStatusResult
	}{
		{"none registered", 0, 2, CheckInStatusResult{CheckInPending, 0, 2}},
		{"negative registered", -1, 2, CheckInStatusResult{CheckInPending, 0, 2}},
		{"none registered nothing expected", 0, 0, CheckInStatusResult{CheckInPending, 0, 0}},
		{"partial", 1, 3, CheckInStatusResult{CheckInPartial, 1, 3}},
		{"complete", 3, 3, CheckInStatusResult{CheckInComplete, 3, 3}},
		{"over registered", 4, 3, CheckInStatusResult{CheckInComplete, 4, 3}},
		{"registered with nothing expected", 1, 0, CheckInStatusResult{CheckInComplete, 1, 0}},
		{"negative expected", 2, -5, CheckInStatusResult{CheckInComplete, 2, 0}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := EvaluateCheckInStatus(tc.registered, tc.expected)
			if got != tc.want {
				t.Fatalf("EvaluateCheckInStatus(%d, %d) = %+v, want %+v", tc.registered, tc.expected, got, tc.want)
			}
		})
	}
}

func TestEvaluateEarlyCheckIn(t *testing.T) {
	tests := []struct {
		name         string
		sameDayOut   bool
		cleanerState string
		hostAllows   bool
		wantAllowed  bool
		wantReason   DecisionReason
	}{
		{"host disabled", false, "", false, false, ReasonDisabled},
		{"host disabled with cleaner issue", false, CleanerStateIssueReported, false, false, ReasonDisabled},
		{"cleaner issue without turnover", false, CleanerStateIssueReported, true, false, ReasonCleanerIssue},
		{"cleaner issue with turnover", true, CleanerStateIssueReported, true, false, ReasonCleanerIssue},
		{"no turnover, cleaner unknown", false, "", true, true, ""},
		{"no turnover, cleaner in progress", false, "in_progress", true, true, ""},
		{"turnover, cleaner ready", true, CleanerStateCleanReady, true, true, ""},
		{"turnover, cleaner state none", true, "none", true, false, ReasonSameDayTurnover},
		{"turnover, cleaner state empty", true, "", true, false, ReasonSameDayTurnover},
		{"turnover, cleaner in progress", true, "in_progress", true, false, ReasonNotReady},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := EvaluateEarlyCheckIn(tc.sameDayOut, tc.cleanerState, tc.hostAllows)
			if got.Allowed != tc.wantAllowed || got.Reason != tc.wantReason {
				t.Fatalf("EvaluateEarlyCheckIn(%v, %q, %v) = %+v, want allowed=%v reason=%q",
					tc.sameDayOut, tc.cleanerState, tc.hostAllows, got, tc.wantAllowed, tc.wantReason)
			}
		})
	}
}

func TestEvaluateLateCheckout(t *testing.T) {
	tests := []struct {
		name        string
		sameDayIn   bool
		hostAllows  bool
		wantAllowed bool
		wantReason  DecisionReason
	}{
		{"host disabled, no turnover", false, false, false, ReasonDisabled},
		{"host disabled with same day checkin", true, false, false, ReasonDisabled},
		{"same day checkin", true, true, false, ReasonSameDayCheckin},
		{"allowed", false, true, true, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := EvaluateLateCheckout(tc.sameDayIn, tc.hostAllows)
			if got.Allowed != tc.wantAllowed || got.Reason != tc.wantReason {
				t.Fatalf("EvaluateLateCheckout(%v, %v) = %+v, want allowed=%v reason=%q",
					tc.sameDayIn, tc.hostAllows, got, tc.wantAllowed, tc.wantReason)
			}
		})
	}
}

func TestEvaluateOrphanExtension(t *testing.T) {
	tests := []struct {
		name         string
		freeNights   int
		maxGap       int
		wantEligible bool
		wantReason   DecisionReason
	}{
		{"no free night", 0, 2, false, ReasonNoFreeNight},
		{"negative free nights", -1, 2, false, ReasonNoFreeNight},
		{"one free night", 1, 2, true, ""},
		{"free nights at max gap", 2, 2, true, ""},
		{"free nights over max gap", 3, 2, false, ReasonGapTooLong},
		{"zero max gap uses default of two", 2, 0, true, ""},
		{"zero max gap uses default, too long", 3, 0, false, ReasonGapTooLong},
		{"negative max gap uses default, too long", 3, -1, false, ReasonGapTooLong},
		{"max gap of one", 2, 1, false, ReasonGapTooLong},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := EvaluateOrphanExtension(tc.freeNights, tc.maxGap)
			if got.Eligible != tc.wantEligible || got.Reason != tc.wantReason {
				t.Fatalf("EvaluateOrphanExtension(%d, %d) = %+v, want eligible=%v reason=%q",
					tc.freeNights, tc.maxGap, got, tc.wantEligible, tc.wantReason)
			}
		})
	}
}

func TestBuildUpsellSPDPayload(t *testing.T) {
	const iban = "CZ65 0800 0000 1920 0014 5399"
	tests := []struct {
		name    string
		iban    string
		amount  int
		ref     string
		msg     string
		want    string
		wantErr bool
	}{
		{
			name:   "full payload",
			iban:   iban,
			amount: 1250,
			ref:    "2026110201",
			msg:    "UbyHost payment request",
			want:   "SPD*1.0*ACC:CZ6508000000192000145399*AM:1250.00*CC:CZK*X-VS:2026110201*MSG:UBYHOST PAYMENT REQUEST",
		},
		{
			name:   "lowercase iban is normalised",
			iban:   "cz6508000000192000145399",
			amount: 500,
			want:   "SPD*1.0*ACC:CZ6508000000192000145399*AM:500.00*CC:CZK",
		},
		{
			name:   "empty reference and message are omitted",
			iban:   iban,
			amount: 500,
			want:   "SPD*1.0*ACC:CZ6508000000192000145399*AM:500.00*CC:CZK",
		},
		{
			name:   "reference whitespace is stripped",
			iban:   iban,
			amount: 75,
			ref:    " 2026 110201 ",
			want:   "SPD*1.0*ACC:CZ6508000000192000145399*AM:75.00*CC:CZK*X-VS:2026110201",
		},
		{
			name:   "czech diacritics are folded to ascii",
			iban:   iban,
			amount: 60,
			msg:    "Příspěvek 5",
			want:   "SPD*1.0*ACC:CZ6508000000192000145399*AM:60.00*CC:CZK*MSG:PRISPEVEK 5",
		},
		{
			name:   "message at the 60 character limit is kept",
			iban:   iban,
			amount: 60,
			msg:    strings.Repeat("A", 60),
			want:   "SPD*1.0*ACC:CZ6508000000192000145399*AM:60.00*CC:CZK*MSG:" + strings.Repeat("A", 60),
		},
		{name: "zero amount", iban: iban, amount: 0, wantErr: true},
		{name: "negative amount", iban: iban, amount: -10, wantErr: true},
		{name: "empty iban", iban: "", amount: 100, wantErr: true},
		{name: "too short iban", iban: "CZ65 0800", amount: 100, wantErr: true},
		{name: "iban with invalid characters", iban: "CZ65 0800 0000 1920 0014 539!", amount: 100, wantErr: true},
		{name: "reference with letters", iban: iban, amount: 100, ref: "12AB", wantErr: true},
		{name: "reference longer than ten digits", iban: iban, amount: 100, ref: "12345678901", wantErr: true},
		{name: "message with asterisk", iban: iban, amount: 100, msg: "A*B", wantErr: true},
		{name: "message with only asterisks", iban: iban, amount: 100, msg: "***", wantErr: true},
		{name: "message over 60 characters", iban: iban, amount: 100, msg: strings.Repeat("A", 61), wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := BuildUpsellSPDPayload(tc.iban, tc.amount, tc.ref, tc.msg)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("BuildUpsellSPDPayload(%q, %d, %q, %q) = %q, want error", tc.iban, tc.amount, tc.ref, tc.msg, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("BuildUpsellSPDPayload returned error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("BuildUpsellSPDPayload = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEvaluateEarlyCheckInAcceptsTurnoverReadyToken(t *testing.T) {
	got := EvaluateEarlyCheckIn(true, CleanerStateReady, true)
	if !got.Allowed {
		t.Fatalf("EvaluateEarlyCheckIn(sameDay=true, cleaner=%q, allow=true) = %+v, want Allowed=true", CleanerStateReady, got)
	}
}
