package apartmententrycode

import (
	"testing"
	"time"
)

func TestValidUntilOK(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Prague")
	if err != nil {
		loc = time.UTC
	}
	today := time.Date(2026, 6, 3, 23, 30, 0, 0, loc)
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
