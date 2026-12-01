package exports

// Upgraded Foreign Police registration form PDF (§ 101 Act 326/1999 Coll.):
// eliminates literal "None" outputs, formats timestamps in Europe/Prague with
// explicit zone label, sets deterministic PDF CreationDate, and aligns visual
// hierarchy with UbyHost's invoice and stay-fee document family.

import (
	"fmt"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pdf"
)

var pragueTZ = func() *time.Location {
	loc, err := time.LoadLocation("Europe/Prague")
	if err != nil {
		return time.UTC
	}
	return loc
}()

func cleanDisplay(v string) string {
	s := strings.TrimSpace(v)
	if s == "" || s == "None" {
		return "—"
	}
	return s
}

func cleanSigText(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	// Strip legacy Python "as None, None, wording None" artifacts cleanly.
	s = strings.ReplaceAll(s, ", as None", "")
	s = strings.ReplaceAll(s, ", wording None", "")
	s = strings.ReplaceAll(s, ", None", "")
	if s == "None" {
		return ""
	}
	return s
}

func drawFieldV2(doc *pdf.Doc, x, y float64, label, value string, width float64) {
	doc.Text(x, y+12, label, pdf.Bold, 6.8, pdf.Muted)
	text := cleanDisplay(value)
	if doc.Width(pdf.Reg, text, 9.5) > width-2 {
		runes := []rune(text)
		for len(runes) > 3 && doc.Width(pdf.Reg, string(runes)+"…", 9.5) > width-2 {
			runes = runes[:len(runes)-1]
		}
		text = string(runes) + "…"
	}
	doc.Text(x, y, text, pdf.Reg, 9.5, pdf.Ink)
	doc.Line(x, y-3.5, x+width, y-3.5, pdf.LineCol, 0.7)
}

// drawRegistrationFormV2 renders the upgraded § 101 registration form PDF.
func drawRegistrationFormV2(g row, rec sigRecord, at time.Time) *pdf.Doc {
	doc := pdf.NewDoc()
	mm := pdf.MM
	left := 18 * mm
	inner := pdf.W - 2*left
	pragueAt := at.In(pragueTZ)

	facilityName := orStr(g.str("uby_name"), g.str("internal_name"))
	doc.MetaWithDate("Přihlašovací tiskopis cizince", facilityName, "UbyHost", at.UTC())

	// Top coral rule matching UbyHost invoice & stay-fee documents.
	doc.Rect(0, pdf.H-1.6*mm, pdf.W, 1.6*mm, 0, &pdf.Coral, nil, 0)
	doc.Text(left, pdf.H-16*mm, "PŘIHLAŠOVACÍ TISKOPIS CIZINCE", pdf.Bold, 7.5, pdf.Coral)
	doc.Text(left, pdf.H-23*mm, "Přihlašovací tiskopis cizince", pdf.Bold, 15, pdf.Ink)
	doc.Text(left, pdf.H-29*mm, "Foreigner's registration form / house book entry (§ 101 zák. č. 326/1999 Sb.)", pdf.Reg, 8.5, pdf.Muted)
	doc.Line(left, pdf.H-33*mm, left+inner, pdf.H-33*mm, pdf.LineCol, 0.6)

	facility := joinNonEmpty(", ",
		joinNonEmpty(" ", g.str("addr_street"), houseLabel(g)),
		g.str("addr_obec_cast"),
		joinNonEmpty(" ", g.str("addr_zip"), g.str("addr_obec")))

	y := pdf.H - 43*mm
	doc.Text(left, y, "UBYTOVATEL / ACCOMMODATION PROVIDER", pdf.Bold, 8, pdf.Ink2)
	y -= 9 * mm
	drawFieldV2(doc, left, y, "NÁZEV ZAŘÍZENÍ / FACILITY", facilityName, inner*0.64)
	drawFieldV2(doc, left+inner*0.68, y, "IDUB", g.str("uby_idub"), inner*0.32)
	y -= 14 * mm
	drawFieldV2(doc, left, y, "ADRESA / ADDRESS", facility, inner)

	y -= 17 * mm
	doc.Text(left, y, "UBYTOVANÝ CIZINEC / ACCOMMODATED FOREIGNER", pdf.Bold, 8, pdf.Ink2)
	y -= 9 * mm

	half := inner * 0.48
	rightX := left + inner*0.52
	nat := g.str("nationality")
	drawFieldV2(doc, left, y, "PŘÍJMENÍ / SURNAME", g.str("surname"), half)
	drawFieldV2(doc, rightX, y, "JMÉNO / GIVEN NAME(S)", g.str("first_name"), half)
	y -= 14 * mm
	drawFieldV2(doc, left, y, "DATUM NAROZENÍ / DATE OF BIRTH", formatBirthDate(g.str("birth_date")), half)
	drawFieldV2(doc, rightX, y, "STÁTNÍ OBČANSTVÍ / NATIONALITY", strings.TrimSpace(nat+" "+countryNameEN(nat)), half)
	y -= 14 * mm
	drawFieldV2(doc, left, y, "ČÍSLO CESTOVNÍHO DOKLADU / TRAVEL DOCUMENT NO.", g.str("doc_number"), half)
	drawFieldV2(doc, rightX, y, "ČÍSLO VÍZA / VISA NO.", g.str("visa_number"), half)
	y -= 14 * mm
	drawFieldV2(doc, left, y, "BYDLIŠTĚ V ZAHRANIČÍ / PERMANENT RESIDENCE ABROAD",
		composeResidence(g.str("res_street"), g.str("res_city"), strings.ToUpper(g.str("res_country"))), inner)
	y -= 14 * mm
	drawFieldV2(doc, left, y, "ÚČEL POBYTU / PURPOSE OF STAY", purposeLabel(g.str("purpose")), half)
	drawFieldV2(doc, rightX, y, "POZNÁMKA / NOTE", g.str("note"), half)
	y -= 14 * mm
	drawFieldV2(doc, left, y, "OD / FROM", orStr(g.str("stay_from"), g.str("res_from")), half)
	drawFieldV2(doc, rightX, y, "DO / TO", orStr(g.str("stay_to"), g.str("res_to")), half)

	// Signature block
	y -= 30 * mm
	doc.Text(left, y+24*mm, "PODPIS CIZINCE / SIGNATURE OF THE FOREIGNER", pdf.Bold, 8, pdf.Ink2)
	recText := cleanSigText(rec.Text)
	vouched := rec.Kind == "signed_for" || rec.Kind == "exempt"
	if vouched && recText != "" {
		lines := doc.SimpleSplit(recText, pdf.Reg, 9, inner)
		for i := range lines {
			doc.Text(left, y+8+11*float64(i), lines[len(lines)-1-i], pdf.Reg, 9, pdf.Ink)
		}
	} else if sig := g.str("signature_png"); sig != "" {
		if img, iw, ih, ok := signatureImage(sig); ok {
			boxW, boxH := 70*mm, 22*mm
			scale := min(boxW/float64(iw), boxH/float64(ih))
			doc.Image("signature", img, left, y, scale*float64(iw), scale*float64(ih))
		} else {
			doc.Text(left, y+8, "(signature could not be rendered)", pdf.Reg, 9, pdf.Muted)
		}
	}
	doc.Line(left, y-2*mm, left+80*mm, y-2*mm, pdf.LineCol, 0.8)
	signed := orStr(g.str("signed_at"), g.str("filled_at"))
	if vouched && recText != "" && doc.Width(pdf.Reg, recText, 8) <= 80*mm {
		doc.Text(left, y-7*mm, recText, pdf.Reg, 8, pdf.Muted)
	} else if signed != "" {
		doc.Text(left, y-7*mm, "Podepsáno / Signed: "+signed, pdf.Reg, 8, pdf.Muted)
	}

	// Footer with Prague timestamp and UbyHost mark
	doc.Line(left, 20*mm, left+inner, 20*mm, pdf.LineCol, 0.5)
	doc.Image("mark", pdf.Mark(), left, 12.7*mm, 4.2*mm, 4.2*mm)
	zone, _ := pragueAt.Zone()
	gen := fmt.Sprintf("Generated %s %s · retain for %d years from end of stay (§ 101 Act 326/1999 Coll.)",
		pragueAt.Format("02.01.2006 15:04"), zone, housebookRetentionYears)
	doc.Text(left+6*mm, 14*mm, gen, pdf.Reg, 7, pdf.Muted)
	return doc
}
