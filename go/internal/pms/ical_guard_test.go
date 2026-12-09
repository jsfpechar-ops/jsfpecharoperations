package pms

import (
	"context"
	"errors"
	"testing"
	"time"
)

func day(s string) time.Time {
	d, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return d
}

func TestStaysOverlap(t *testing.T) {
	cases := []struct {
		name       string
		aFrom, aTo string
		bFrom, bTo string
		want       bool
	}{
		{"same nights", "2027-01-10", "2027-01-12", "2027-01-10", "2027-01-12", true},
		{"partial overlap", "2027-01-10", "2027-01-14", "2027-01-12", "2027-01-16", true},
		{"contained", "2027-01-10", "2027-01-20", "2027-01-12", "2027-01-14", true},
		{"checkout equals checkin", "2027-01-10", "2027-01-12", "2027-01-12", "2027-01-14", false},
		{"disjoint", "2027-01-10", "2027-01-12", "2027-02-01", "2027-02-03", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := StaysOverlap(day(tc.aFrom), day(tc.aTo), day(tc.bFrom), day(tc.bTo))
			if got != tc.want {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}

func TestDisableLegacyICalFeedsRequiresConfirmation(t *testing.T) {
	s := &PGStore{}
	n, err := s.DisableLegacyICalFeeds(context.Background(), 7, false)
	if !errors.Is(err, ErrLiveSyncNotConfirmed) {
		t.Fatalf("err=%v want ErrLiveSyncNotConfirmed", err)
	}
	if n != 0 {
		t.Fatalf("rows=%d want 0", n)
	}
}
