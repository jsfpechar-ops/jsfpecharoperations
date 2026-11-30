package pdf

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestRoundDiv(t *testing.T) {
	cases := []struct {
		num, den, want int64
	}{
		{100000, 3, 33333},
		{200000, 3, 66667},
		{-200000, 3, -66667},
		{5, 2, 3},
		{-5, 2, -3},
		{0, 3, 0},
	}
	for _, tc := range cases {
		if got := roundDiv(tc.num, tc.den); got != tc.want {
			t.Errorf("roundDiv(%d,%d) = %d, want %d", tc.num, tc.den, got, tc.want)
		}
	}
}

func TestLayoutPagesMultiPageAndVectorQR(t *testing.T) {
	rate := 12
	in := Invoice{
		Number:            "2026-0042",
		Kind:              "invoice",
		VATStatus:         "payer",
		SellerName:        "Horský penzion s.r.o.",
		SellerSeat:        "Horská 1, 543 51 Špindlerův Mlýn",
		SellerICO:         "12345678",
		SellerDIC:         "CZ12345678",
		SellerRegistry:    "Zapsána u KS v Hradci Králové",
		SellerIBAN:        "CZ65 0800 0000 1920 0014 5399",
		SellerBankAccount: "19-2000145399/0800",
		BuyerName:         "Acme Travel GmbH",
		BuyerStreet:       "Hauptstrasse 10",
		BuyerCity:         "Berlin",
		BuyerZip:          "10115",
		BuyerCountryName:  "Německo",
		IssueDate:         "2026-08-15",
		DUZP:              "2026-08-15",
		DueDate:           "2026-08-29",
		VS:                "20260042",
		TotalHaler:        500000,
	}
	var items []Item
	for i := 1; i <= 25; i++ {
		items = append(items, Item{
			Description: fmt.Sprintf("Ubytování a doplňková služba č. %d pro pobyt skupiny hostů", i),
			Quantity:    3,
			Unit:        "noc",
			VATRate:     &rate,
			BaseHaler:   20000,
			VATHaler:    2400,
			GrossHaler:  22400,
		})
	}
	docs, err := LayoutPages(in, items, "cs", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) < 2 {
		t.Fatalf("expected 2+ pages for 25 items, got %d", len(docs))
	}
	hasQR := false
	hasRoundedUnit := false
	hasPage1 := false
	hasPageLast := false
	lastLabel := fmt.Sprintf("Strana %d/%d", len(docs), len(docs))
	for _, d := range docs {
		for _, op := range d.Ops() {
			if op.Kind == "qr" && strings.Contains(op.S, "ACC:CZ6508000000192000145399") {
				hasQR = true
			}
			if op.Kind == "text" {
				if strings.Contains(op.S, "66,67 Kč") {
					hasRoundedUnit = true
				}
				if op.S == fmt.Sprintf("Strana 1/%d", len(docs)) {
					hasPage1 = true
				}
				if op.S == lastLabel {
					hasPageLast = true
				}
			}
		}
	}
	if !hasQR {
		t.Error("expected vector qr op with stripped IBAN")
	}
	if !hasRoundedUnit {
		t.Error("expected rounded unit price 66,67 Kč (20000/3)")
	}
	if !hasPage1 || !hasPageLast {
		t.Errorf("missing pagination labels: page1=%v last=%v", hasPage1, hasPageLast)
	}
	b1, err := RenderPages(in, items, "cs", false)
	if err != nil {
		t.Fatal(err)
	}
	b2, _ := RenderPages(in, items, "cs", false)
	if !bytes.Equal(b1, b2) || !bytes.HasPrefix(b1, []byte("%PDF-")) {
		t.Fatal("multi-page invoice PDF must be valid and deterministic")
	}
}
