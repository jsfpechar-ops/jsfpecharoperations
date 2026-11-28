package apartmententrycode

import (
	"testing"
	"time"
)

func TestValidUntilOK(t *testing.T) {
	today := time.Date(2026, 6, 3, 12, 0, 0, 0, time.UTC)
	if !ValidUntilOK("", today) {
		t.Fatal("empty until")
	}
	if !ValidUntilOK("2026-06-03", today) {
		t.Fatal("same day")
	}
	if ValidUntilOK("2026-06-02", today) {
		t.Fatal("past")
	}
	if !ValidUntilOK("2026-06-10", today) {
		t.Fatal("future")
	}
}
