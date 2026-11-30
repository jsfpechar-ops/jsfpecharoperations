package exports

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestRegistrationFormV2EliminatesNoneAndUsesPragueTime(t *testing.T) {
	g := row{
		"uby_name":     "Chata U Lesa",
		"uby_idub":     "123456",
		"surname":      "Müller",
		"first_name":   "Hans",
		"birth_date":   "1985-05-12",
		"nationality":  "DEU",
		"doc_number":   "C01X00T47",
		"visa_number":  nil,
		"note":         nil,
		"res_street":   "Hauptstrasse 1",
		"res_city":     "Berlin",
		"res_country":  "DEU",
		"purpose":      "10",
		"stay_from":    "2026-08-15",
		"stay_to":      "2026-08-18",
	}
	// 23:30 UTC on Aug 15 is 01:30 CEST on Aug 16 in Europe/Prague.
	at := time.Date(2026, 8, 15, 23, 30, 0, 0, time.UTC)
	rec := sigRecord{
		Kind: "signed_for",
		Text: "Signed by Hans Müller for Kid Müller, as None, None, wording None",
	}
	doc := drawRegistrationFormV2(g, rec, at)

	var all strings.Builder
	hasCoralRule := false
	for _, op := range doc.Ops() {
		if op.Kind == "text" {
			if strings.Contains(op.S, "None") {
				t.Errorf("rendered text contains literal None: %q", op.S)
			}
			all.WriteString(op.S + "\n")
		}
		if op.Kind == "rect" && op.Fill != nil && *op.Fill == pdfCoral() {
			hasCoralRule = true
		}
	}
	if !hasCoralRule {
		t.Error("expected UbyHost coral top rule")
	}
	if !strings.Contains(all.String(), "16.08.2026 01:30 CEST") {
		t.Errorf("expected Prague CEST timestamp (16.08.2026 01:30 CEST), got:\n%s", all.String())
	}
	if !strings.Contains(all.String(), "Signed by Hans Müller for Kid Müller") {
		t.Errorf("missing cleaned signed-for text:\n%s", all.String())
	}
	b1, err := doc.Bytes()
	if err != nil || !bytes.HasPrefix(b1, []byte("%PDF-")) {
		t.Fatalf("invalid PDF bytes: %v", err)
	}
	b2, _ := doc.Bytes()
	if !bytes.Equal(b1, b2) {
		t.Fatal("registration form v2 PDF must be deterministic")
	}
}

func pdfCoral() [3]float64 {
	return [3]float64{float64(0xD3) / 255, float64(0x54) / 255, float64(0x45) / 255}
}
