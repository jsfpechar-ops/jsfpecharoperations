package signup

import (
	"bytes"
	"testing"
)

func TestWriteConversionsCSVMatchesString(t *testing.T) {
	rows := []ExportRow{
		{ID: 1, Gclid: "gclid-1", EmailVerifiedAt: "2026-11-10T12:00:00Z"},
		{ID: 2, Gclid: "gclid-2", EmailVerifiedAt: "2026-11-11 08:30:00"},
	}
	getenv := func(k string) string {
		if k == "UBYHOST_GOOGLE_ADS_CONVERSION_NAME" {
			return "SignUp"
		}
		return ""
	}
	want, err := ConversionsCSV(getenv, rows)
	if err != nil {
		t.Fatalf("ConversionsCSV: %v", err)
	}
	var buf bytes.Buffer
	if err := WriteConversionsCSV(getenv, rows, &buf); err != nil {
		t.Fatalf("WriteConversionsCSV: %v", err)
	}
	if buf.String() != want {
		t.Errorf("streamed CSV mismatch:\ngot:  %q\nwant: %q", buf.String(), want)
	}
}
