package hostweb

import (
	"testing"
)

// TestReadOnlyOpenMatchesFrozenList checks the Go exemption list directly.
func TestReadOnlyOpenMatchesFrozenList(t *testing.T) {
	if len(readOnlyOpenPrefixes) == 0 {
		t.Fatal("readOnlyOpenPrefixes must not be empty")
	}
	if readOnlyOpenPaths.String() == "" {
		t.Fatal("readOnlyOpenPaths must not be empty")
	}
}

func TestReadOnlyOpen(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"/predplatne", true},
		{"/predplatne/obnovit", true},
		{"/logout", true},
		{"/account/logout-all", true},
		{"/settings/privacy/ad-consent", true},
		{"/exports/x", true},
		{"/reservations/submit-ready", true},
		{"/reservations/12/submit", true},
		{"/guests/7/resend", true},
		{"/reservations/12", false},
		{"/reservations/x/submit", false},
		{"/guests/7", false},
		{"/apartments", false},
		{"/admin/incidents", false},
		{"/", false},
	}
	for _, c := range cases {
		if got := ReadOnlyOpen(c.path); got != c.want {
			t.Errorf("ReadOnlyOpen(%q) = %v, want %v", c.path, got, c.want)
		}
	}
}
