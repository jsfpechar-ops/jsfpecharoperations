package calendar

import (
	"testing"
	"time"
)

func TestStayDismissedKey(t *testing.T) {
	if got := StayDismissedKey(42); got != "stay_dismissed:42" {
		t.Fatalf("StayDismissedKey(42) = %q, want stay_dismissed:42", got)
	}
}

func TestPragueDateFromStored(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"", ""},
		{"   ", ""},
		// 23:30 UTC in summer (CEST = UTC+2) is the next calendar day in Prague.
		{"2026-06-15T23:30:00+00:00", "2026-06-16"},
		{"2026-06-15T23:30:00Z", "2026-06-16"},
		{"2026-06-15 10:00:00", "2026-06-15"},
		{"2026-01-10", "2026-01-10"},
		{"not-a-date", ""},
	}
	for _, c := range cases {
		if got := pragueDateFromStored(c.raw); got != c.want {
			t.Errorf("pragueDateFromStored(%q) = %q, want %q", c.raw, got, c.want)
		}
	}
}

func TestShouldSuppressEmptyStay(t *testing.T) {
	today := time.Date(2026, 6, 20, 0, 0, 0, 0, time.UTC)
	liveMeta := AptActivityMeta{EarliestFeedDate: "2026-06-01", HasActivity: true}
	preLiveMeta := AptActivityMeta{EarliestFeedDate: "2026-06-01", HasActivity: false}

	cases := []struct {
		name       string
		in         EmptyStayPolicyInput
		wantSup    bool
		wantReason string
	}{
		{
			name: "Rule 1: filled>0 NEVER suppressed even when dismissed, pre-live, backfill, and >7d old",
			in: EmptyStayPolicyInput{
				Filled:    1,
				Source:    "ical",
				DateFrom:  "2026-05-01",
				DateTo:    "2026-05-05",
				Today:     today,
				Meta:      preLiveMeta,
				Dismissed: true,
			},
			wantSup:    false,
			wantReason: "",
		},
		{
			name: "dismissed empty stay suppressed",
			in: EmptyStayPolicyInput{
				Filled:    0,
				Source:    "ical",
				DateFrom:  "2026-06-19",
				DateTo:    "2026-06-22",
				Today:     today,
				Meta:      liveMeta,
				Dismissed: true,
			},
			wantSup:    true,
			wantReason: "user_dismissed",
		},
		{
			name: "pre-live property suppresses empty stay even if manual",
			in: EmptyStayPolicyInput{
				Filled:    0,
				Source:    "manual",
				DateFrom:  "2026-06-19",
				DateTo:    "2026-06-22",
				Today:     today,
				Meta:      preLiveMeta,
				Dismissed: false,
			},
			wantSup:    true,
			wantReason: "property_not_live",
		},
		{
			name: "ical backfill before earliest feed date suppressed",
			in: EmptyStayPolicyInput{
				Filled:    0,
				Source:    "ical",
				DateFrom:  "2026-05-31",
				DateTo:    "2026-06-18",
				Today:     today,
				Meta:      liveMeta,
				Dismissed: false,
			},
			wantSup:    true,
			wantReason: "ical_backfill",
		},
		{
			name: "ical stay on exact earliest feed date is NOT backfill",
			in: EmptyStayPolicyInput{
				Filled:    0,
				Source:    "ical",
				DateFrom:  "2026-06-01",
				DateTo:    "2026-06-18",
				Today:     today,
				Meta:      liveMeta,
				Dismissed: false,
			},
			wantSup:    false,
			wantReason: "",
		},
		{
			name: "manual stay before earliest feed date is NOT backfill",
			in: EmptyStayPolicyInput{
				Filled:    0,
				Source:    "manual",
				DateFrom:  "2026-05-20",
				DateTo:    "2026-06-18",
				Today:     today,
				Meta:      liveMeta,
				Dismissed: false,
			},
			wantSup:    false,
			wantReason: "",
		},
		{
			name: "demo stay before earliest feed date is NOT backfill",
			in: EmptyStayPolicyInput{
				Filled:    0,
				Source:    "demo",
				DateFrom:  "2026-05-20",
				DateTo:    "2026-06-18",
				Today:     today,
				Meta:      liveMeta,
				Dismissed: false,
			},
			wantSup:    false,
			wantReason: "",
		},
		{
			name: "empty earliest feed date does not trigger backfill",
			in: EmptyStayPolicyInput{
				Filled:    0,
				Source:    "ical",
				DateFrom:  "2026-06-15",
				DateTo:    "2026-06-18",
				Today:     today,
				Meta:      AptActivityMeta{EarliestFeedDate: "", HasActivity: true},
				Dismissed: false,
			},
			wantSup:    false,
			wantReason: "",
		},
		{
			name: "past unfilled stay strictly older than 7 days suppressed",
			in: EmptyStayPolicyInput{
				Filled:    0,
				Source:    "ical",
				DateFrom:  "2026-06-10",
				DateTo:    "2026-06-12", // cutoff is 2026-06-13
				Today:     today,
				Meta:      liveMeta,
				Dismissed: false,
			},
			wantSup:    true,
			wantReason: "past_unfilled_7d",
		},
		{
			name: "past unfilled stay on exact 7-day boundary NOT suppressed",
			in: EmptyStayPolicyInput{
				Filled:    0,
				Source:    "ical",
				DateFrom:  "2026-06-10",
				DateTo:    "2026-06-13", // equal to today - 7d
				Today:     today,
				Meta:      liveMeta,
				Dismissed: false,
			},
			wantSup:    false,
			wantReason: "",
		},
		{
			name: "active live property current empty stay NOT suppressed",
			in: EmptyStayPolicyInput{
				Filled:    0,
				Source:    "ical",
				DateFrom:  "2026-06-20",
				DateTo:    "2026-06-23",
				Today:     today,
				Meta:      liveMeta,
				Dismissed: false,
			},
			wantSup:    false,
			wantReason: "",
		},
		{
			name: "dismissed takes precedence over property_not_live",
			in: EmptyStayPolicyInput{
				Filled:    0,
				Source:    "ical",
				DateFrom:  "2026-06-20",
				DateTo:    "2026-06-23",
				Today:     today,
				Meta:      preLiveMeta,
				Dismissed: true,
			},
			wantSup:    true,
			wantReason: "user_dismissed",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sup, reason := ShouldSuppressEmptyStay(c.in)
			if sup != c.wantSup || reason != c.wantReason {
				t.Errorf("ShouldSuppressEmptyStay() = (%v, %q), want (%v, %q)", sup, reason, c.wantSup, c.wantReason)
			}
		})
	}
}
