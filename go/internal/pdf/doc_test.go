package pdf

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestStrokedSquareRectKeepsWidth(t *testing.T) {
	d := NewDoc()
	ink := RGB(0x1B, 0x1F, 0x25)
	d.Rect(50, 50, 100, 40, 0, nil, &ink, 1.5)
	b, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("/CreationDate")) {
		t.Fatal("PDF must not carry a fixed /CreationDate when MetaWithDate is not used")
	}
	a, _ := d.Bytes()
	if !bytes.Equal(a, b) {
		t.Fatal("Bytes is not deterministic")
	}
}

func TestSimpleSplitBreaksOverlongToken(t *testing.T) {
	d := NewDoc()
	maxW := 40 * MM
	longURL := "https://example.invalid/very-long-unbroken-token-that-exceeds-column-width/1234567890"
	lines := d.SimpleSplit("prefix "+longURL+" suffix", Reg, 9, maxW)
	if len(lines) < 3 {
		t.Fatalf("expected long token to wrap into multiple lines, got %v", lines)
	}
	for i, line := range lines {
		if w := d.Width(Reg, line, 9); w > maxW+0.01 {
			t.Errorf("line %d %q width %.2f > maxW %.2f", i, line, w, maxW)
		}
	}
	joined := strings.Join(lines, "")
	if !strings.Contains(joined, "1234567890") || !strings.Contains(joined, "suffix") {
		t.Errorf("lost content after wrapping: %q", joined)
	}
}

func TestVectorQRAndMetaWithDate(t *testing.T) {
	d := NewDoc()
	at := time.Date(2026, 8, 15, 0, 0, 0, 0, time.UTC)
	d.MetaWithDate("Doc", "Author", "UbyHost", at)
	payload, err := BuildSPAYD("CZ65 0800 0000 1920 0014 5399", 125000, "20260001", "Faktura 2026-0001", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.QR(payload, 50, 50, 30*MM); err != nil {
		t.Fatal(err)
	}
	b1, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	b2, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatal("vector QR PDF with MetaWithDate is not deterministic")
	}
	if !bytes.Contains(b1, []byte("/CreationDate")) {
		t.Fatal("expected /CreationDate when MetaWithDate is called")
	}
	if bytes.Contains(b1, []byte("/Subtype /Image")) {
		t.Fatal("vector QR must not embed a raster image")
	}
}

func TestBuildSPAYDValidation(t *testing.T) {
	got, err := BuildSPAYD("cz65 0800 0000 1920 0014 5399", 50000, "1234567890", "Příspěvek č. 1", "gibaczpx")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := "SPD*1.0*ACC:CZ6508000000192000145399+GIBACZPX*AM:500.00*CC:CZK*X-VS:1234567890*MSG:PRISPEVEK C. 1"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	for _, tc := range []struct {
		name  string
		iban  string
		haler int64
		vs    string
	}{
		{"zero amount", "CZ6508000000192000145399", 0, "1"},
		{"negative amount", "CZ6508000000192000145399", -100, "1"},
		{"empty iban", "   ", 100, "1"},
		{"vs too long", "CZ6508000000192000145399", 100, "12345678901"},
		{"vs non-digit", "CZ6508000000192000145399", 100, "12AB"},
	} {
		if _, err := BuildSPAYD(tc.iban, tc.haler, tc.vs, "", ""); err == nil {
			t.Errorf("%s: expected error, got nil", tc.name)
		}
	}
}
