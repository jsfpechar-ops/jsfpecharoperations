package stayfeepdf

import (
	"bytes"
	"strings"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/stayfee"
)

func sampleHlaseni() stayfee.Hlaseni {
	return stayfee.Hlaseni{
		PayerName:        "Ubytování Staré Město s.r.o.",
		PayerSeat:        "Dlouhá 12, 110 00 Praha 1",
		PayerICO:         "12345678",
		PayerContact:     "info@example.test",
		VS:               "20260001",
		RecipientName:    "Úřad městské části Praha 1",
		RecipientAddress: "Vodičkova 18, 115 68 Praha 1",
		Cadence:          "monthly",
		PeriodStart:      "2026-08-01",
		PeriodEnd:        "2026-08-31",
		IssuedOn:         "2026-09-01",
		Rows: []stayfee.HlaseniRow{
			{PropertyName: "Old Town Loft", PropertyAddress: "Dlouhá 12, Praha 1", LiableNights: 20, RateCZK: 50, AmountCZK: 1000},
		},
		LiableNights: 20,
		ExemptNights: 2,
		TotalCZK:     1000,
		NotCharged: []stayfee.NotCharged{
			{Reason: "Mladší 18 let", Count: 1, Nights: 2},
		},
	}
}

func TestEnhancedAmendedFilingAndDelta(t *testing.T) {
	h := sampleHlaseni()
	prior := 750
	docs, err := LayoutEnhanced(h, EnhancedOpts{Version: 2, PriorTotalCZK: &prior})
	if err != nil {
		t.Fatal(err)
	}
	var joined []string
	for _, d := range docs {
		for _, op := range d.Ops() {
			if op.Kind == "text" {
				joined = append(joined, op.S)
			}
		}
	}
	all := strings.Join(joined, "\n")
	for _, want := range []string{
		"OPRAVNÉ / DODATEČNÉ HLÁŠENÍ · VERZE 2",
		"Původní hlášení:",
		"750 Kč",
		"Rozdíl k doplatku:",
		"+250 Kč",
		"Strana 1 z 1",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in output:\n%s", want, all)
		}
	}
}

func TestEnhancedLongPayerAndLongPayeeWrapWithoutTruncation(t *testing.T) {
	h := sampleHlaseni()
	h.PayerName = "Společenství vlastníků jednotek rezidenčního komplexu Královské Vinohrady a okolí s.r.o. konec"
	h.Payee = "Hlavního města Prahy – městské části Praha 1 odbor financí"
	docs, err := LayoutEnhanced(h, EnhancedOpts{})
	if err != nil {
		t.Fatal(err)
	}
	var all strings.Builder
	for _, op := range docs[0].Ops() {
		if op.Kind == "text" {
			all.WriteString(op.S)
			all.WriteByte(' ')
		}
	}
	if !strings.Contains(all.String(), "konec") {
		t.Errorf("long payer name was truncated: %s", all.String())
	}
	if !strings.Contains(all.String(), "FINANCÍ") {
		t.Errorf("long payee name missing: %s", all.String())
	}
}

func TestEnhancedZeroFeeVariants(t *testing.T) {
	h := sampleHlaseni()
	h.Rows = []stayfee.HlaseniRow{{PropertyName: "Loft", LiableNights: 0, RateCZK: 50, AmountCZK: 0}}
	h.LiableNights = 0
	h.ExemptNights = 5
	h.TotalCZK = 0
	h.NotCharged = []stayfee.NotCharged{{Reason: "Mladší 18 let", Count: 1, Nights: 5}}

	docs, err := LayoutEnhanced(h, EnhancedOpts{})
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, op := range docs[0].Ops() {
		if op.Kind == "text" {
			texts = append(texts, op.S)
		}
	}
	all := strings.Join(texts, " ")
	if !strings.Contains(all, "všechny lůžkodny jsou osvobozeny") {
		t.Errorf("expected all-exempt zero-fee notice, got: %s", all)
	}
	if strings.Contains(all, "Loft") {
		t.Errorf("zero-fee filing must not emit stray zero-amount row: %s", all)
	}
}

func TestEnhancedDraftWatermarkAndMultiRateNotes(t *testing.T) {
	h := sampleHlaseni()
	h.Rows = []stayfee.HlaseniRow{
		{PropertyName: "Old Town Loft", PropertyAddress: "Dlouhá 12", LiableNights: 10, RateCZK: 40, AmountCZK: 400},
		{PropertyName: "Old Town Loft", PropertyAddress: "Dlouhá 12", LiableNights: 10, RateCZK: 50, AmountCZK: 500},
	}
	h.TotalCZK = 900
	opts := EnhancedOpts{
		Draft:          true,
		RowPeriodNotes: []string{"1. 8.–15. 8. 2026", "16. 8.–31. 8. 2026"},
	}
	docs, err := LayoutEnhanced(h, opts)
	if err != nil {
		t.Fatal(err)
	}
	hasWM := false
	var all strings.Builder
	for _, op := range docs[0].Ops() {
		if op.Kind == "watermark" && strings.Contains(op.S, "NEULOŽENÉ") {
			hasWM = true
		}
		if op.Kind == "text" {
			all.WriteString(op.S + "\n")
		}
	}
	if !hasWM {
		t.Error("expected draft watermark op")
	}
	if !strings.Contains(all.String(), "1. 8.–15. 8. 2026") || !strings.Contains(all.String(), "16. 8.–31. 8. 2026") {
		t.Errorf("missing multi-rate period notes:\n%s", all.String())
	}
	b1, err := (EnhancedRenderer{Opts: opts}).Render(h)
	if err != nil {
		t.Fatal(err)
	}
	b2, _ := (EnhancedRenderer{Opts: opts}).Render(h)
	if !bytes.Equal(b1, b2) || !bytes.HasPrefix(b1, []byte("%PDF-")) {
		t.Fatal("rendered PDF must be deterministic and valid")
	}
}
