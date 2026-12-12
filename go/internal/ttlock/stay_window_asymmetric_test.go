package ttlock

import (
	"errors"
	"testing"
	"time"
)

func TestStayWindowAsymmetricMargins(t *testing.T) {
	cases := []struct {
		name      string
		dateFrom  string
		dateTo    string
		cin       int
		cout      int
		early     int
		late      int
		wantStart time.Time
		wantEnd   time.Time
	}{
		{
			name:      "early 3 late 0",
			dateFrom:  "2026-11-15",
			dateTo:    "2026-11-16",
			cin:       14,
			cout:      10,
			early:     3,
			late:      0,
			wantStart: time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC),
			wantEnd:   time.Date(2026, 11, 16, 9, 0, 0, 0, time.UTC),
		},
		{
			name:      "early 0 late 6",
			dateFrom:  "2026-11-15",
			dateTo:    "2026-11-16",
			cin:       14,
			cout:      10,
			early:     0,
			late:      6,
			wantStart: time.Date(2026, 11, 15, 13, 0, 0, 0, time.UTC),
			wantEnd:   time.Date(2026, 11, 16, 15, 0, 0, 0, time.UTC),
		},
		{
			name:      "spring DST with 6h margins",
			dateFrom:  "2026-03-28",
			dateTo:    "2026-03-29",
			cin:       14,
			cout:      10,
			early:     6,
			late:      6,
			wantStart: time.Date(2026, 3, 28, 7, 0, 0, 0, time.UTC),
			wantEnd:   time.Date(2026, 3, 29, 14, 0, 0, 0, time.UTC),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			startMS, endMS, err := StayWindowAsymmetric(tc.dateFrom, tc.dateTo, tc.cin, tc.cout, tc.early, tc.late)
			if err != nil {
				t.Fatalf("StayWindowAsymmetric: %v", err)
			}
			if startMS != tc.wantStart.UnixMilli() || endMS != tc.wantEnd.UnixMilli() {
				t.Fatalf("got %d..%d, want %d..%d", startMS, endMS, tc.wantStart.UnixMilli(), tc.wantEnd.UnixMilli())
			}
		})
	}
}

func TestStayWindowAsymmetricRejectsNegativeMargins(t *testing.T) {
	if _, _, err := StayWindowAsymmetric("2026-11-15", "2026-11-16", 14, 10, -1, 0); !errors.Is(err, ErrBufferHours) {
		t.Fatalf("negative early: %v", err)
	}
	if _, _, err := StayWindowAsymmetric("2026-11-15", "2026-11-16", 14, 10, 0, -1); !errors.Is(err, ErrBufferHours) {
		t.Fatalf("negative late: %v", err)
	}
}

func TestStayWindowDelegatesToAsymmetric(t *testing.T) {
	for _, buffer := range []int{0, 1, 4} {
		sym1, sym2, err := StayWindow("2026-11-15", "2026-11-16", 14, 10, buffer)
		if err != nil {
			t.Fatal(err)
		}
		asym1, asym2, err := StayWindowAsymmetric("2026-11-15", "2026-11-16", 14, 10, buffer, buffer)
		if err != nil {
			t.Fatal(err)
		}
		if sym1 != asym1 || sym2 != asym2 {
			t.Fatalf("buffer %d: StayWindow %d..%d, asymmetric %d..%d", buffer, sym1, sym2, asym1, asym2)
		}
	}
}
