package invoices

import (
	"bytes"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func int64Ptr(v int64) *int64 { return &v }

func TestBuildISDOCPayerWithOutsideVATAndCorrective(t *testing.T) {
	inv := invoiceRow{
		ID: 7, Number: "2026-0007", VS: "20260007", Kind: "invoice", VATStatus: "payer",
		IssueDate: "2026-08-15", DUZP: "2026-08-15", DueDate: "2026-08-29",
		SellerName: "Horský penzion s.r.o.", SellerSeat: "Horská 1, Špindlerův Mlýn",
		SellerICO: "12345678", SellerDIC: "CZ12345678", SellerIBAN: "CZ65 0800 0000 1920 0014 5399",
		SellerBank: "19-2000145399/0800", SellerEmail: "host@example.test",
		BuyerName: "Acme GmbH", BuyerStreet: "Hauptstrasse 1", BuyerCity: "Berlin",
		BuyerZip: "10115", BuyerCountry: "DEU", BuyerICO: "87654321", BuyerEmail: "guest@example.test",
		PDFSHA256: "abc123", TotalHaler: 127000,
	}
	items := []invoiceItemRow{
		{Kind: "stay", Description: "Ubytování", Quantity: 2, Unit: "noc", VATRate: int64Ptr(12), Base: int64Ptr(100000), VAT: int64Ptr(12000), Gross: 112000},
		{Kind: "stay_fee", Description: "Poplatek z pobytu", Quantity: 3, Unit: "noc", VATRate: nil, Gross: 15000},
	}
	raw, err := BuildISDOC(inv, items, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw2, _ := BuildISDOC(inv, items, nil)
	if !bytes.Equal(raw, raw2) {
		t.Fatal("ISDOC XML must be deterministic")
	}
	var parsed isdocDoc
	if err := xml.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("invalid XML: %v\n%s", err, raw)
	}
	if parsed.Version != "6.0.2" || parsed.DocumentType != 1 || !parsed.VATApplicable {
		t.Fatalf("header mismatch: %+v", parsed)
	}
	if parsed.AccountingCustomerParty.Party.PostalAddress.Country.IdentificationCode != "DE" {
		t.Errorf("expected DE country code, got %q", parsed.AccountingCustomerParty.Party.PostalAddress.Country.IdentificationCode)
	}
	if len(parsed.InvoiceLines.Lines) != 2 || parsed.InvoiceLines.Lines[1].ClassifiedTaxCategory.VATApplicable {
		t.Errorf("expected second line outside VAT: %+v", parsed.InvoiceLines.Lines)
	}
	if parsed.TaxTotal.TaxAmount != "120.00" || parsed.LegalMonetaryTotal.PayableAmount != "1270.00" {
		t.Errorf("totals mismatch: tax=%s payable=%s", parsed.TaxTotal.TaxAmount, parsed.LegalMonetaryTotal.PayableAmount)
	}

	// Corrective / credit note carries DocumentType=2 and OriginalDocumentReferences.
	corr := inv
	corr.Kind = "corrective"
	corr.Number = "2026-0008"
	corr.TotalHaler = -127000
	orig := &isdocOrigRef{Number: inv.Number, IssueDate: inv.IssueDate, UUID: parsed.UUID}
	rawCorr, err := BuildISDOC(corr, items, orig)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawCorr), "<DocumentType>2</DocumentType>") ||
		!strings.Contains(string(rawCorr), "<OriginalDocumentReferences>") ||
		!strings.Contains(string(rawCorr), "<ID>2026-0007</ID>") {
		t.Errorf("missing corrective metadata:\n%s", rawCorr)
	}
}

func TestAccountantCSVFormulaInjectionSafe(t *testing.T) {
	rows := []invoiceRow{{
		ID: 1, Number: "2026-0001", Kind: "invoice", IssueDate: "2026-08-15",
		BuyerName: "=CMD|' /C calc'!A0", BuyerICO: "+123", TotalHaler: 50000, VS: "20260001",
	}}
	blob, err := buildAccountantCSV(rows, map[int64][2]int64{1: {50000, 0}})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(blob, []byte{0xEF, 0xBB, 0xBF}) {
		t.Error("expected UTF-8 BOM for Czech Excel compatibility")
	}
	s := string(blob)
	if !strings.Contains(s, "'=CMD") || !strings.Contains(s, "'+123") {
		t.Errorf("formula injection not neutralized:\n%s", s)
	}
}

func TestExportZipRouteWinsOverInvoiceDetailPattern(t *testing.T) {
	mux := http.NewServeMux()
	for _, r := range Routes(nil, testEnv(), func() time.Time { return testNow }) {
		mux.Handle(r.Pattern, r.Handler)
	}
	_, patZip := mux.Handler(httptest.NewRequest(http.MethodGet, "/invoices/export.zip?month=2026-08", nil))
	if patZip != "GET /invoices/export.zip" {
		t.Fatalf("export.zip pattern %q, want GET /invoices/export.zip", patZip)
	}
	_, patIsdoc := mux.Handler(httptest.NewRequest(http.MethodGet, "/invoices/12.isdoc", nil))
	if patIsdoc != "GET /invoices/{id}" {
		t.Fatalf("isdoc pattern %q, want GET /invoices/{id}", patIsdoc)
	}
}
