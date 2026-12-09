package retention

import (
	"testing"
	"time"
)

func TestAutopriceSnapshotCutoffIs90DaysBack(t *testing.T) {
	today := time.Date(2026, 12, 9, 15, 30, 0, 0, time.UTC)
	want := time.Date(2026, 9, 10, 0, 0, 0, 0, time.UTC)
	if got := autopriceSnapshotCutoff(today); !got.Equal(want) {
		t.Fatalf("cutoff = %s, want %s", got, want)
	}
}
