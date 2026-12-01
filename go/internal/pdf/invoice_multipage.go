package pdf

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// roundDiv divides num by positive den using round-half-away-from-zero.
func roundDiv(num, den int64) int64 {
	if den <= 0 {
		return 0
	}
	if num < 0 {
		return -((-num + den/2) / den)
	}
	return (num + den/2) / den
}

// LayoutPages draws an invoice across as many A4 pages as needed, repeating the
// item header on continuation pages, using crisp vector QR modules and rounded
// net unit prices. It never fails with ErrTooLong.
func LayoutPages(in Invoice, items []Item, lang string, preview bool) ([]*Doc, error) {
	L, ok := labels[lang]
	if !ok {
		return nil, fmt.Errorf("pdf: unknown language %q", lang)
	}
	payer := in.VATStatus == "payer"
	title, err := titleFor(L, in, payer)
	if err != nil {
		return nil, err
	}
	const (
		M  = 18 * MM
		CW = W - 2*M
	)
	footerFloor := M + 19*MM
	var docs []*Doc
	var d *Doc
	var v *inv

	newPage := func(continuation bool) float64 {
		d = NewDoc()
		docs = append(docs, d)
		v = &inv{d: d}
		d.Rect(0, H-1.6*MM, W, 1.6*MM, 0, &Coral, nil, 0)
		if continuation {
			d.Text(M, H-M-2*MM, strings.ToUpper(title)+"  "+L["no"]+" "+in.Number+" · "+L["cont"], Bold, 8, Coral)
			d.TextRight(W-M, H-M-2*MM, in.SellerName, Reg, 8, Ink2)
			d.Line(M, H-M-5.5*MM, W-M, H-M-5.5*MM, LineCol, 0.5)
			return H - M - 13*MM
		}
		return H - M - 2*MM
	}

	drawTableHeader := func(y float64) float64 {
		v.label(M, y, L["desc"], false)
		if payer {
			v.label(W-M-72*MM, y, L["net"], true)
			v.label(W-M-52*MM, y, L["rate"], true)
			v.label(W-M-30*MM, y, L["vat"], true)
		} else {
			v.label(W-M-38*MM, y, L["qty"], true)
		}
		v.label(W-M, y, L["gross"], true)
		d.Line(M, y-3.2*MM, W-M, y-3.2*MM, Ink, 0.8)
		return y - 8*MM
	}

	top := newPage(false)
	if dt, err := time.Parse("2006-01-02", in.IssueDate); err == nil {
		d.MetaWithDate(L["invoice"]+" "+in.Number, in.SellerName, "UbyHost", time.Date(dt.Year(), dt.Month(), dt.Day(), 0, 0, 0, 0, time.UTC))
	} else {
		d.Meta(L["invoice"]+" "+in.Number, in.SellerName, "UbyHost")
	}

	v.label(M, top+6*MM, L["supplier"], false)
	d.Text(M, top, in.SellerName, Bold, 15, Ink)
	y := top - 5.2*MM
	if in.SellerSeat != "" {
		y = d.Wrap(M, y, in.SellerSeat, 90*MM, Reg, 8.5, Ink2, 0)
	}
	var sellerIDs []string
	if in.SellerICO != "" {
		sellerIDs = append(sellerIDs, L["ico"]+" "+in.SellerICO)
	}
	if in.SellerDIC != "" {
		sellerIDs = append(sellerIDs, L["dic"]+" "+in.SellerDIC)
	}
	if len(sellerIDs) > 0 {
		d.Text(M, y-0.5*MM, strings.Join(sellerIDs, "   ·   "), Reg, 8.5, Ink2)
		y -= 4.5 * MM
	}

	v.label(W-M, top+6*MM, title, true)
	d.TextRight(W-M, top, L["no"]+" "+in.Number, Bold, 16, Ink)
	ry := top - 6*MM
	if in.CorrectsNumber != "" {
		d.TextRight(W-M, ry, L["to"]+" "+in.CorrectsNumber, Reg, 8.5, Coral)
		ry -= 5 * MM
	}

	cardTop := min(y-6*MM, ry-6*MM)
	gap, leftW := 6*MM, 94*MM
	rightW := CW - leftW - gap
	var bIDs []string
	if in.BuyerICO != "" {
		bIDs = append(bIDs, L["ico"]+" "+in.BuyerICO)
	}
	if in.BuyerDIC != "" {
		bIDs = append(bIDs, L["dic"]+" "+in.BuyerDIC)
	}
	var buyerLines []string
	for _, s := range []string{in.BuyerName, in.BuyerStreet, join(" ", in.BuyerZip, in.BuyerCity), in.BuyerCountryName, strings.Join(bIDs, "  ·  ")} {
		if s != "" {
			buyerLines = append(buyerLines, s)
		}
	}

	type fact struct{ lab, val string }
	facts := []fact{{L["issued"], v.date(in.IssueDate)}}
	if payer && in.DUZP != "" {
		facts = append(facts, fact{L["duzp"], v.date(in.DUZP)})
	}
	if in.DueDate != "" && in.PaidOn == "" {
		facts = append(facts, fact{L["due"], v.date(in.DueDate)})
	}
	facts = append(facts, fact{L["vs"], in.VS})
	method := L["transfer"]
	if in.PaidOn != "" {
		method = in.PaidViaLabel
	}
	facts = append(facts, fact{L["method"], method})

	cardH := max(max(17*MM+float64(len(buyerLines))*4.6*MM, float64(len(facts))*6.2*MM+8*MM), 34*MM)
	d.Rect(M, cardTop-cardH, leftW, cardH, 3*MM, &Canvas, nil, 0)
	v.label(M+5*MM, cardTop-6.5*MM, L["customer"], false)
	yy := cardTop - 12.5*MM
	for i, line := range buyerLines {
		font, size, color := Reg, 8.5, Ink2
		if i == 0 {
			font, size, color = Bold, 10, Ink
		}
		yy = d.Wrap(M+5*MM, yy, line, leftW-10*MM, font, size, color, 4.5*MM)
	}

	rx := M + leftW + gap
	d.Rect(rx, cardTop-cardH, rightW, cardH, 3*MM, nil, &LineCol, 0.6)
	rowH := (cardH - 6*MM) / float64(len(facts))
	for i, f := range facts {
		ly := cardTop - 6.5*MM - float64(i)*rowH
		d.Text(rx+5*MM, ly, f.lab, Reg, 8, Muted)
		val := f.val
		if val == "" {
			val = "—"
		}
		d.TextRight(rx+rightW-5*MM, ly, val, Bold, 8.5, Ink)
	}

	curY := cardTop - cardH - 8*MM
	if in.StayLabel != "" {
		d.Text(M, curY, L["stay"]+": "+in.StayLabel, Reg, 8.5, Ink2)
		curY -= 8 * MM
	}

	descW := CW - 48*MM
	if payer {
		descW = CW - 92*MM
	}
	ry = drawTableHeader(curY)
	for _, it := range items {
		lines := d.SimpleSplit(it.Description, Reg, 9, descW)
		if len(lines) == 0 {
			lines = []string{""}
		}
		qty := max(it.Quantity, 1)
		itemH := float64(len(lines))*4.4*MM + 3.5*MM
		if payer && it.VATRate != nil {
			itemH += 4.2 * MM
		}
		if ry-itemH < footerFloor {
			ry = drawTableHeader(newPage(true))
		}
		rowTop, iy := ry, ry
		for _, ln := range lines {
			d.Text(M, iy, ln, Reg, 9, Ink)
			iy -= 4.4 * MM
		}
		if payer && it.VATRate != nil {
			unit := roundDiv(it.BaseHaler, int64(qty))
			d.Text(M, iy, strings.TrimSpace(fmt.Sprintf("%d %s × %s", qty, it.Unit, Money(unit))), Reg, 8, Muted)
			iy -= 4.2 * MM
		}
		if payer {
			if it.VATRate == nil {
				d.TextRight(W-M-72*MM, rowTop, Money(it.GrossHaler), Reg, 9, Ink)
				d.TextRight(W-M-52*MM, rowTop, L["outside_vat"], Reg, 8, Muted)
				d.TextRight(W-M-30*MM, rowTop, "—", Reg, 9, Muted)
			} else {
				d.TextRight(W-M-72*MM, rowTop, Money(it.BaseHaler), Reg, 9, Ink)
				d.TextRight(W-M-52*MM, rowTop, fmt.Sprintf("%d %%", *it.VATRate), Reg, 9, Ink)
				d.TextRight(W-M-30*MM, rowTop, Money(it.VATHaler), Reg, 9, Ink)
			}
		} else {
			d.TextRight(W-M-38*MM, rowTop, strconv.Itoa(it.Quantity), Reg, 9, Ink)
		}
		d.TextRight(W-M, rowTop, Money(it.GrossHaler), Bold, 9, Ink)
		ry = iy - 1.5*MM
		d.Line(M, ry, W-M, ry, LineCol, 0.5)
		ry -= 5.2 * MM
	}

	paid := in.PaidOn != ""
	showPay := !paid && in.TotalHaler > 0 && strings.TrimSpace(in.SellerIBAN) != ""
	needBottom := 34 * MM
	if showPay {
		needBottom += 42 * MM
	}
	ty := ry - 4*MM
	if ty-needBottom < footerFloor {
		ty = newPage(true) - 4*MM
	}

	if payer {
		v.label(M, ty, L["recap"], false)
		rates := map[int][3]int64{}
		for _, it := range items {
			if it.VATRate != nil {
				r := rates[*it.VATRate]
				r[0], r[1], r[2] = r[0]+it.BaseHaler, r[1]+it.VATHaler, r[2]+it.GrossHaler
				rates[*it.VATRate] = r
			}
		}
		keys := make([]int, 0, len(rates))
		for k := range rates {
			keys = append(keys, k)
		}
		sort.Ints(keys)
		ryy := ty - 5*MM
		for _, k := range keys {
			r := rates[k]
			d.Text(M, ryy, fmt.Sprintf("%d %%", k), Reg, 8.5, Ink2)
			d.TextRight(M+50*MM, ryy, L["base"]+" "+Money(r[0]), Reg, 8.5, Ink2)
			d.TextRight(M+84*MM, ryy, L["vat"]+" "+Money(r[1]), Reg, 8.5, Ink2)
			ryy -= 4.5 * MM
		}
	}

	boxW, boxH := 78*MM, 22*MM
	bx, by := W-M-boxW, ty-boxH+4*MM
	d.Rect(bx, by, boxW, boxH, 3*MM, &Canvas, nil, 0)
	isInvoice := in.Kind == "invoice"
	lab := L["gross"]
	if isInvoice {
		lab = L["total"]
		if paid {
			lab = L["paid_total"]
		}
	}
	v.label(bx+5*MM, by+boxH-7*MM, lab, false)
	d.TextRight(bx+boxW-5*MM, by+5.5*MM, Money(in.TotalHaler), Bold, 17, Ink)
	if paid && isInvoice {
		pill := L["paid"] + " " + v.date(in.PaidOn)
		pw := d.Width(Bold, pill, 6.5) + 5*MM
		px := bx + boxW - 5*MM - pw
		d.Rect(px, by+boxH-8.6*MM, pw, 4.8*MM, 2.4*MM, &GreenBG, nil, 0)
		d.Text(px+2.5*MM, by+boxH-7*MM, pill, Bold, 6.5, Green)
	}

	py := by - 6*MM
	if showPay {
		py = by - 12*MM
		v.label(M, py, L["pay_title"], false)
		type prow struct{ lab, val string }
		var rows []prow
		if strings.Contains(in.SellerBankAccount, "/") {
			rows = append(rows, prow{L["account"], in.SellerBankAccount})
		}
		rows = append(rows, prow{"IBAN", formatIBAN(in.SellerIBAN)})
		if in.SellerBIC != "" {
			rows = append(rows, prow{"BIC / SWIFT", strings.ToUpper(in.SellerBIC)})
		}
		if in.VS != "" {
			rows = append(rows, prow{L["vs"], in.VS})
		}
		rows = append(rows, prow{L["amount"], Money(in.TotalHaler)})
		pyy := py - 5.5*MM
		for _, r := range rows {
			d.Text(M, pyy, r.lab, Reg, 8.5, Muted)
			d.Text(M+34*MM, pyy, r.val, Bold, 8.5, Ink)
			pyy -= 4.8 * MM
		}
		if payload, err := BuildSPAYD(in.SellerIBAN, in.TotalHaler, in.VS, "FAKTURA "+in.Number, in.SellerBIC); err == nil {
			q := 30 * MM
			qx, qy := W-M-q, py-q-1*MM
			if err := d.QR(payload, qx, qy, q); err != nil {
				return nil, err
			}
			capW := d.Width(Bold, L["qr"], 7)
			d.Text(qx+(q-capW)/2, qy-3.5*MM, L["qr"], Bold, 7, Muted)
			py = min(pyy, qy-8*MM)
		} else {
			py = pyy
		}
	}

	var noteBlocks []string
	if in.CorrectionReason != "" {
		noteBlocks = append(noteBlocks, L["reason"]+": "+in.CorrectionReason)
	}
	if in.CorrectionDate != "" {
		noteBlocks = append(noteBlocks, L["correction_date"]+": "+v.date(in.CorrectionDate))
	}
	if in.Note != "" {
		noteBlocks = append(noteBlocks, in.Note)
	}
	if !payer {
		noteBlocks = append(noteBlocks, L["non_payer"])
	}
	ny := py - 2*MM
	for _, block := range noteBlocks {
		need := float64(len(d.SimpleSplit(block, Reg, 8.5, CW)))*8.5*1.35 + 2*MM
		if ny-need < footerFloor {
			ny = newPage(true)
		}
		ny = d.Wrap(M, ny, block, CW, Reg, 8.5, Ink2, 0) - 2*MM
	}

	totalPages := len(docs)
	fy2 := M + 7*MM
	for i, pageDoc := range docs {
		if in.SellerRegistry != "" {
			pageDoc.Text(M, fy2+4.5*MM, in.SellerRegistry, Reg, 7, Muted)
		}
		if contact := join("   ·   ", in.SellerEmail, in.SellerPhone); contact != "" {
			pageDoc.Text(M, fy2, contact, Reg, 7, Muted)
		}
		pageDoc.Line(M, M+5*MM, W-M, M+5*MM, LineCol, 0.5)
		mark := 3.6 * MM
		pageDoc.Image("mark", markPNG, M, M-0.4*MM, mark, mark)
		credit := L["footer"] + "  ·  ubyhost.com"
		pageDoc.Text(M+mark+1.8*MM, M+0.4*MM, credit, Reg, 7, Faint)
		pageDoc.Link(footerURL, M, M-1*MM, M+mark+1.8*MM+pageDoc.Width(Reg, credit, 7), M+3.5*MM)
		pageDoc.TextRight(W-M, M+0.4*MM, fmt.Sprintf(L["page_of"], i+1, totalPages), Reg, 7, Faint)
		if preview {
			pageDoc.Watermark(L["preview"], Bold, 34, Coral, 0.12, 35, W/2, H/2)
		}
	}
	return docs, nil
}

// RenderPages renders a multi-page invoice PDF using LayoutPages + PagesBytes.
func RenderPages(in Invoice, items []Item, lang string, preview bool) ([]byte, error) {
	docs, err := LayoutPages(in, items, lang, preview)
	if err != nil {
		return nil, err
	}
	return PagesBytes(docs...)
}
