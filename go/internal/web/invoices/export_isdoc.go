package invoices

// ISDOC 6.0.2 XML export (http://isdoc.cz/namespace/2013) for 1-click import
// into Czech accounting software (Pohoda, Money S3, Abra Flexi, iDoklad).
// Uses Go stdlib encoding/xml only (zero new dependencies).

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

const isdocNamespace = "http://isdoc.cz/namespace/2013"

type isdocOrigRef struct {
	Number    string
	IssueDate string
	UUID      string
}

type isdocDoc struct {
	XMLName                    xml.Name              `xml:"Invoice"`
	Xmlns                      string                `xml:"xmlns,attr"`
	Version                    string                `xml:"version,attr"`
	DocumentType               int                   `xml:"DocumentType"`
	ID                         string                `xml:"ID"`
	UUID                       string                `xml:"UUID"`
	IssuingSystem              string                `xml:"IssuingSystem"`
	IssueDate                  string                `xml:"IssueDate"`
	TaxPointDate               string                `xml:"TaxPointDate,omitempty"`
	VATApplicable              bool                  `xml:"VATApplicable"`
	ElectronicPossibilityAgree bool                  `xml:"ElectronicPossibilityAgreementReference,omitempty"`
	Note                       string                `xml:"Note,omitempty"`
	LocalCurrencyCode          string                `xml:"LocalCurrencyCode"`
	CurrRate                   string                `xml:"CurrRate"`
	RefCurrRate                string                `xml:"RefCurrRate"`
	OriginalDocumentReferences *isdocOrigDocRefs     `xml:"OriginalDocumentReferences,omitempty"`
	AccountingSupplierParty    isdocPartyWrapper     `xml:"AccountingSupplierParty"`
	AccountingCustomerParty    isdocPartyWrapper     `xml:"AccountingCustomerParty"`
	InvoiceLines               isdocLines            `xml:"InvoiceLines"`
	TaxTotal                   isdocTaxTotal         `xml:"TaxTotal"`
	LegalMonetaryTotal         isdocMonetaryTotal    `xml:"LegalMonetaryTotal"`
	PaymentMeans               *isdocPaymentMeans    `xml:"PaymentMeans,omitempty"`
}

type isdocOrigDocRefs struct {
	Refs []isdocOrigDocRef `xml:"OriginalDocumentReference"`
}

type isdocOrigDocRef struct {
	ID        string `xml:"ID"`
	IssueDate string `xml:"IssueDate,omitempty"`
	UUID      string `xml:"UUID,omitempty"`
}

type isdocPartyWrapper struct {
	Party isdocParty `xml:"Party"`
}

type isdocParty struct {
	PartyIdentification *isdocPartyID        `xml:"PartyIdentification,omitempty"`
	PartyName           isdocPartyName       `xml:"PartyName"`
	PostalAddress       isdocPostalAddress   `xml:"PostalAddress"`
	PartyTaxScheme      *isdocPartyTaxScheme `xml:"PartyTaxScheme,omitempty"`
	RegisterID          string               `xml:"RegisterIdentification,omitempty"`
	Contact             *isdocContact        `xml:"Contact,omitempty"`
}

type isdocPartyID struct {
	ID string `xml:"ID"`
}

type isdocPartyName struct {
	Name string `xml:"Name"`
}

type isdocPostalAddress struct {
	StreetName string       `xml:"StreetName"`
	CityName   string       `xml:"CityName"`
	PostalZone string       `xml:"PostalZone"`
	Country    isdocCountry `xml:"Country"`
}

type isdocCountry struct {
	IdentificationCode string `xml:"IdentificationCode"`
	Name               string `xml:"Name,omitempty"`
}

type isdocPartyTaxScheme struct {
	CompanyID string         `xml:"CompanyID"`
	TaxScheme isdocTaxScheme `xml:"TaxScheme"`
}

type isdocTaxScheme struct {
	ID string `xml:"ID"`
}

type isdocContact struct {
	Telephone      string `xml:"Telephone,omitempty"`
	ElectronicMail string `xml:"ElectronicMail,omitempty"`
}

type isdocLines struct {
	Lines []isdocLine `xml:"InvoiceLine"`
}

type isdocLine struct {
	ID                           string              `xml:"ID"`
	InvoicedQuantity             isdocQty            `xml:"InvoicedQuantity"`
	LineExtensionAmount          string              `xml:"LineExtensionAmount"`
	LineExtensionAmountTaxIncl   string              `xml:"LineExtensionAmountTaxInclusive"`
	LineExtensionTaxAmount       string              `xml:"LineExtensionTaxAmount"`
	UnitPrice                    string              `xml:"UnitPrice"`
	UnitPriceTaxInclusive        string              `xml:"UnitPriceTaxInclusive"`
	ClassifiedTaxCategory        isdocTaxCategory    `xml:"ClassifiedTaxCategory"`
	Item                         isdocItemDesc       `xml:"Item"`
}

type isdocQty struct {
	UnitCode string `xml:"unitCode,attr,omitempty"`
	Value    string `xml:",chardata"`
}

type isdocTaxCategory struct {
	Percent              string `xml:"Percent"`
	VATCalculationMethod int    `xml:"VATCalculationMethod"`
	VATApplicable        bool   `xml:"VATApplicable"`
}

type isdocItemDesc struct {
	Description string `xml:"Description"`
}

type isdocTaxTotal struct {
	SubTotals []isdocTaxSubTotal `xml:"TaxSubTotal"`
	TaxAmount string             `xml:"TaxAmount"`
}

type isdocTaxSubTotal struct {
	TaxableAmount                   string           `xml:"TaxableAmount"`
	TaxAmount                       string           `xml:"TaxAmount"`
	TaxInclusiveAmount              string           `xml:"TaxInclusiveAmount"`
	AlreadyClaimedTaxableAmount     string           `xml:"AlreadyClaimedTaxableAmount"`
	AlreadyClaimedTaxAmount         string           `xml:"AlreadyClaimedTaxAmount"`
	AlreadyClaimedTaxInclusive      string           `xml:"AlreadyClaimedTaxInclusiveAmount"`
	DifferenceTaxableAmount         string           `xml:"DifferenceTaxableAmount"`
	DifferenceTaxAmount             string           `xml:"DifferenceTaxAmount"`
	DifferenceTaxInclusiveAmount    string           `xml:"DifferenceTaxInclusiveAmount"`
	TaxCategory                     isdocTaxCategory `xml:"TaxCategory"`
}

type isdocMonetaryTotal struct {
	TaxExclusiveAmount               string `xml:"TaxExclusiveAmount"`
	TaxInclusiveAmount               string `xml:"TaxInclusiveAmount"`
	AlreadyClaimedTaxExclusiveAmount string `xml:"AlreadyClaimedTaxExclusiveAmount"`
	AlreadyClaimedTaxInclusiveAmount string `xml:"AlreadyClaimedTaxInclusiveAmount"`
	DifferenceTaxExclusiveAmount     string `xml:"DifferenceTaxExclusiveAmount"`
	DifferenceTaxInclusiveAmount     string `xml:"DifferenceTaxInclusiveAmount"`
	PayableRoundingAmount            string `xml:"PayableRoundingAmount"`
	PaidDepositsAmount               string `xml:"PaidDepositsAmount"`
	PayableAmount                    string `xml:"PayableAmount"`
}

type isdocPaymentMeans struct {
	Payments []isdocPayment `xml:"Payment"`
}

type isdocPayment struct {
	PaidAmount      string            `xml:"PaidAmount"`
	PaymentMeansCode int              `xml:"PaymentMeansCode"`
	Details         *isdocPayDetails  `xml:"Details,omitempty"`
}

type isdocPayDetails struct {
	PaymentDueDate string `xml:"PaymentDueDate,omitempty"`
	ID             string `xml:"ID,omitempty"`
	BankCode       string `xml:"BankCode,omitempty"`
	IBAN           string `xml:"IBAN,omitempty"`
	BIC            string `xml:"BIC,omitempty"`
	VariableSymbol string `xml:"VariableSymbol,omitempty"`
}

func isdocUUID(number, sha string) string {
	h := sha256.Sum256([]byte("ubyhost-isdoc:" + number + ":" + sha))
	h[6] = (h[6] & 0x0f) | 0x50
	h[8] = (h[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08X-%04X-%04X-%04X-%012X", h[0:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

func halerDec(h int64) string {
	neg := ""
	if h < 0 {
		neg, h = "-", -h
	}
	return fmt.Sprintf("%s%d.%02d", neg, h/100, h%100)
}

func halerRoundDiv(num, den int64) int64 {
	if den <= 0 {
		return num
	}
	if num < 0 {
		return -((-num + den/2) / den)
	}
	return (num + den/2) / den
}

func iso2Country(code string) string {
	c := strings.ToUpper(strings.TrimSpace(code))
	switch c {
	case "", "CZE":
		return "CZ"
	case "SVK":
		return "SK"
	case "DEU":
		return "DE"
	case "AUT":
		return "AT"
	case "POL":
		return "PL"
	case "GBR":
		return "GB"
	case "USA":
		return "US"
	case "FRA":
		return "FR"
	case "ITA":
		return "IT"
	case "ESP":
		return "ES"
	case "NLD":
		return "NL"
	case "CHE":
		return "CH"
	case "UKR":
		return "UA"
	case "VNM":
		return "VN"
	}
	if len(c) == 2 {
		return c
	}
	return "CZ"
}

// BuildISDOC serializes an invoice and its items into valid ISDOC 6.0.2 XML.
func BuildISDOC(inv invoiceRow, items []invoiceItemRow, orig *isdocOrigRef) ([]byte, error) {
	payer := inv.VATStatus == "payer"
	docType := 1
	if inv.Kind == "storno" || inv.Kind == "corrective" {
		docType = 2
	}

	doc := isdocDoc{
		Xmlns:             isdocNamespace,
		Version:           "6.0.2",
		DocumentType:      docType,
		ID:                inv.Number,
		UUID:              isdocUUID(inv.Number, inv.PDFSHA256),
		IssuingSystem:     "UbyHost",
		IssueDate:         inv.IssueDate,
		VATApplicable:     payer,
		Note:              inv.Note,
		LocalCurrencyCode: "CZK",
		CurrRate:          "1",
		RefCurrRate:       "1",
		AccountingSupplierParty: isdocPartyWrapper{
			Party: isdocParty{
				PartyName: isdocPartyName{Name: inv.SellerName},
				PostalAddress: isdocPostalAddress{
					StreetName: inv.SellerSeat,
					Country:    isdocCountry{IdentificationCode: "CZ"},
				},
				RegisterID: inv.SellerRegistry,
			},
		},
		AccountingCustomerParty: isdocPartyWrapper{
			Party: isdocParty{
				PartyName: isdocPartyName{Name: inv.BuyerName},
				PostalAddress: isdocPostalAddress{
					StreetName: inv.BuyerStreet,
					CityName:   inv.BuyerCity,
					PostalZone: inv.BuyerZip,
					Country:    isdocCountry{IdentificationCode: iso2Country(inv.BuyerCountry)},
				},
			},
		},
	}
	if payer && inv.DUZP != "" {
		doc.TaxPointDate = inv.DUZP
	}
	if inv.SellerICO != "" {
		doc.AccountingSupplierParty.Party.PartyIdentification = &isdocPartyID{ID: inv.SellerICO}
	}
	if inv.SellerDIC != "" {
		doc.AccountingSupplierParty.Party.PartyTaxScheme = &isdocPartyTaxScheme{
			CompanyID: inv.SellerDIC, TaxScheme: isdocTaxScheme{ID: "VAT"},
		}
	}
	if inv.SellerPhone != "" || inv.SellerEmail != "" {
		doc.AccountingSupplierParty.Party.Contact = &isdocContact{
			Telephone: inv.SellerPhone, ElectronicMail: inv.SellerEmail,
		}
	}
	if inv.BuyerICO != "" {
		doc.AccountingCustomerParty.Party.PartyIdentification = &isdocPartyID{ID: inv.BuyerICO}
	}
	if inv.BuyerDIC != "" {
		doc.AccountingCustomerParty.Party.PartyTaxScheme = &isdocPartyTaxScheme{
			CompanyID: inv.BuyerDIC, TaxScheme: isdocTaxScheme{ID: "VAT"},
		}
	}
	if inv.BuyerEmail != "" {
		doc.AccountingCustomerParty.Party.Contact = &isdocContact{ElectronicMail: inv.BuyerEmail}
	}
	if orig != nil && orig.Number != "" {
		doc.OriginalDocumentReferences = &isdocOrigDocRefs{
			Refs: []isdocOrigDocRef{{ID: orig.Number, IssueDate: orig.IssueDate, UUID: orig.UUID}},
		}
	}

	type taxKey struct {
		rate       int64
		applicable bool
	}
	taxBuckets := map[taxKey][3]int64{}
	var sumBase, sumVAT, sumGross int64

	for idx, it := range items {
		qty := it.Quantity
		if qty == 0 {
			qty = 1
		}
		base := it.Gross
		var vat int64
		rate := int64(0)
		vatApplicable := false
		if payer && it.VATRate != nil {
			rate = *it.VATRate
			vatApplicable = true
			if it.Base != nil {
				base = *it.Base
			}
			if it.VAT != nil {
				vat = *it.VAT
			}
		}
		sumBase += base
		sumVAT += vat
		sumGross += it.Gross

		tk := taxKey{rate: rate, applicable: vatApplicable}
		b := taxBuckets[tk]
		b[0], b[1], b[2] = b[0]+base, b[1]+vat, b[2]+it.Gross
		taxBuckets[tk] = b

		doc.InvoiceLines.Lines = append(doc.InvoiceLines.Lines, isdocLine{
			ID:                         strconv.Itoa(idx + 1),
			InvoicedQuantity:           isdocQty{UnitCode: it.Unit, Value: strconv.FormatInt(qty, 10)},
			LineExtensionAmount:        halerDec(base),
			LineExtensionAmountTaxIncl: halerDec(it.Gross),
			LineExtensionTaxAmount:     halerDec(vat),
			UnitPrice:                  halerDec(halerRoundDiv(base, qty)),
			UnitPriceTaxInclusive:      halerDec(halerRoundDiv(it.Gross, qty)),
			ClassifiedTaxCategory: isdocTaxCategory{
				Percent: strconv.FormatInt(rate, 10), VATCalculationMethod: 0, VATApplicable: vatApplicable,
			},
			Item: isdocItemDesc{Description: it.Description},
		})
	}

	keys := make([]taxKey, 0, len(taxBuckets))
	for k := range taxBuckets {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].applicable != keys[j].applicable {
			return keys[i].applicable
		}
		return keys[i].rate < keys[j].rate
	})
	for _, k := range keys {
		b := taxBuckets[k]
		doc.TaxTotal.SubTotals = append(doc.TaxTotal.SubTotals, isdocTaxSubTotal{
			TaxableAmount:                halerDec(b[0]),
			TaxAmount:                    halerDec(b[1]),
			TaxInclusiveAmount:           halerDec(b[2]),
			AlreadyClaimedTaxableAmount:  "0.00",
			AlreadyClaimedTaxAmount:      "0.00",
			AlreadyClaimedTaxInclusive:   "0.00",
			DifferenceTaxableAmount:      halerDec(b[0]),
			DifferenceTaxAmount:          halerDec(b[1]),
			DifferenceTaxInclusiveAmount: halerDec(b[2]),
			TaxCategory: isdocTaxCategory{
				Percent: strconv.FormatInt(k.rate, 10), VATCalculationMethod: 0, VATApplicable: k.applicable,
			},
		})
	}
	doc.TaxTotal.TaxAmount = halerDec(sumVAT)
	if len(items) == 0 {
		sumBase, sumGross = inv.TotalHaler, inv.TotalHaler
	}
	doc.LegalMonetaryTotal = isdocMonetaryTotal{
		TaxExclusiveAmount:               halerDec(sumBase),
		TaxInclusiveAmount:               halerDec(sumGross),
		AlreadyClaimedTaxExclusiveAmount: "0.00",
		AlreadyClaimedTaxInclusiveAmount: "0.00",
		DifferenceTaxExclusiveAmount:     halerDec(sumBase),
		DifferenceTaxInclusiveAmount:     halerDec(sumGross),
		PayableRoundingAmount:            "0.00",
		PaidDepositsAmount:               "0.00",
		PayableAmount:                    halerDec(inv.TotalHaler),
	}

	meansCode := 42 // bank transfer
	if inv.PaidVia == "cash" {
		meansCode = 10
	} else if inv.PaidVia == "card" {
		meansCode = 48
	}
	pay := isdocPayment{PaidAmount: halerDec(inv.TotalHaler), PaymentMeansCode: meansCode}
	if meansCode == 42 && (inv.SellerIBAN != "" || inv.SellerBank != "" || inv.DueDate != "" || inv.VS != "") {
		det := &isdocPayDetails{
			PaymentDueDate: inv.DueDate,
			IBAN:           strings.ReplaceAll(strings.ToUpper(strings.TrimSpace(inv.SellerIBAN)), " ", ""),
			BIC:            strings.ToUpper(strings.TrimSpace(inv.SellerBIC)),
			VariableSymbol: inv.VS,
		}
		if acc, bank, ok := strings.Cut(inv.SellerBank, "/"); ok {
			det.ID = strings.TrimSpace(acc)
			det.BankCode = strings.TrimSpace(bank)
		}
		pay.Details = det
	}
	doc.PaymentMeans = &isdocPaymentMeans{Payments: []isdocPayment{pay}}

	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

func loadOrigRef(ctx context.Context, q queryer, origID *int64) (*isdocOrigRef, error) {
	if origID == nil {
		return nil, nil
	}
	var num, issue, sha string
	err := q.QueryRow(ctx, `SELECT number, issue_date, COALESCE(pdf_sha256,'') FROM invoice WHERE id = $1`, *origID).Scan(&num, &issue, &sha)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &isdocOrigRef{Number: num, IssueDate: issue, UUID: isdocUUID(num, sha)}, nil
}

// isdocDownload serves GET /invoices/{id}.isdoc (owner-scoped, no-store).
func (d deps) isdocDownload(w http.ResponseWriter, r *http.Request, raw string) {
	c, id := d.enterID(w, r, raw)
	if c == nil {
		return
	}
	ctx := r.Context()
	inv, err := loadInvoice(ctx, d.pool, c.owner, id)
	if err != nil {
		c.fail(err)
		return
	}
	if inv == nil {
		c.back("/invoices", noFlash, c.flash("flash.error.no_such_invoice", nil))
		return
	}
	items, err := loadItems(ctx, d.pool, id)
	if err != nil {
		c.fail(err)
		return
	}
	orig, err := loadOrigRef(ctx, d.pool, inv.CorrectsInvoiceID)
	if err != nil {
		c.fail(err)
		return
	}
	blob, err := BuildISDOC(*inv, items, orig)
	if err != nil {
		c.fail(err)
		return
	}
	name := strings.TrimSuffix(safeInvoiceFilename(inv.Number), ".pdf") + ".isdoc"
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(blob)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(blob)
}
