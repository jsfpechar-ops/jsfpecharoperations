package stayfeepdf

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pdf"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/stayfee"
)

// EnhancedOpts configures the upgraded stay-fee hlášení PDF layout.
type EnhancedOpts struct {
	Sample         bool
	Draft          bool
	Version        int
	PriorTotalCZK  *int
	PriorIssuedOn  string
	RowPeriodNotes []string
}

// EnhancedRenderer implements stayfee.PDFRenderer using LayoutEnhanced.
type EnhancedRenderer struct {
	Opts EnhancedOpts
}

var _ stayfee.PDFRenderer = EnhancedRenderer{}

// Render produces deterministic PDF bytes for h using LayoutEnhanced.
func (r EnhancedRenderer) Render(h stayfee.Hlaseni) ([]byte, error) {
	pages, err := LayoutEnhanced(h, r.Opts)
	if err != nil {
		return nil, err
	}
	return pdf.PagesBytes(pages...)
}

func footerOf(p page, n, total int) {
	p.rule(20*mm, false)
	p.Image("mark", pdf.Mark(), mg, 12.7*mm, 4.5*mm, 4.5*mm)
	p.text(mg+6.5*mm, 14*mm, "UbyHost", 8.5, true, ink, false)
	p.text(mg+32*mm, 14*mm, "Vytvořeno v UbyHost", 7, false, muted, false)
	p.text(rt, 14*mm, fmt.Sprintf("Strana %d z %d", n, total), 7, false, muted, true)
}

func pageTopEnhanced(p page, h stayfee.Hlaseni, continuation bool, opts EnhancedOpts) float64 {
	p.Rect(0, ph-1.6*mm, pw, 1.6*mm, 0, &coral, nil, 0)
	switch {
	case opts.Draft:
		p.label(mg, ph-9*mm, "NÁHLED · NEULOŽENÉ HLÁŠENÍ", false, coral)
	case opts.Sample:
		p.label(mg, ph-9*mm, "NÁHLED · UKÁZKOVÁ DATA", false, coral)
	}
	if continuation {
		title := "HLÁŠENÍ K MÍSTNÍMU POPLATKU Z POBYTU · POKRAČOVÁNÍ"
		if opts.Version >= 2 {
			title = fmt.Sprintf("OPRAVNÉ HLÁŠENÍ (VERZE %d) · POKRAČOVÁNÍ", opts.Version)
		}
		p.label(mg, ph-18*mm, title, false, coral)
		p.text(rt, ph-18*mm, PeriodPhrase(h), 8, false, ink, true)
		return ph - 31*mm
	}
	top := ph - 26*mm
	p.label(mg, top, "PLÁTCE POPLATKU", false, muted)
	size := 13.0
	payer := p.SimpleSplit(h.PayerName, pdf.Bold, size, 95*mm)
	if len(payer) > 2 {
		size = 10.0
		payer = p.SimpleSplit(h.PayerName, pdf.Bold, size, 95*mm)
	}
	if len(payer) > 3 {
		size = 8.5
		payer = p.SimpleSplit(h.PayerName, pdf.Bold, size, 95*mm)
	}
	lead := 5.2 * mm
	if size <= 10.0 {
		lead = 4.2 * mm
	}
	y := top - 8*mm
	for _, part := range payer {
		p.text(mg, y, part, size, true, ink, false)
		y -= lead
	}
	if h.PayerSeat != "" {
		y = p.wrap(mg, y-0.5*mm, h.PayerSeat, 95*mm, 8, false, secondary, 3.8*mm)
	}
	var idParts []string
	if h.PayerICO != "" {
		idParts = append(idParts, "IČO "+h.PayerICO)
	}
	if h.PayerContact != "" {
		idParts = append(idParts, h.PayerContact)
	}
	if len(idParts) > 0 {
		y = p.wrap(mg, y-0.5*mm, strings.Join(idParts, " · "), 95*mm, 7.7, false, muted, 3.6*mm)
	}

	p.label(rt, top, "HLÁŠENÍ K MÍSTNÍMU POPLATKU Z POBYTU", true, coral)
	p.text(rt, top-8*mm, PeriodPhrase(h), 15, true, ink, true)
	ry := top - 14.5*mm
	if opts.Version >= 2 {
		p.label(rt, ry, fmt.Sprintf("OPRAVNÉ / DODATEČNÉ HLÁŠENÍ · VERZE %d", opts.Version), true, coral)
		ry -= 5 * mm
	}
	p.text(rt, ry, "VS: "+h.VS, 8.5, true, secondary, true)
	ry -= 5 * mm

	cardsTop := min(y-4*mm, ry-4*mm)
	gap := 6 * mm
	leftW := 102 * mm
	rightW := rt - mg - leftW - gap
	rx := mg + leftW + gap

	recLines := p.split(h.RecipientName, leftW-10*mm, 9.5, true)
	addrLines := p.split(h.RecipientAddress, leftW-10*mm, 8, false)
	contactLines := p.split(h.RecipientContact, leftW-10*mm, 7.7, false)
	leftH := (13 + float64(len(recLines))*4.4 + float64(len(addrLines))*3.8 + float64(len(contactLines))*3.6 + 4) * mm
	rightH := 28 * mm
	cardH := max(leftH, rightH)

	p.card(mg, cardsTop-cardH, leftW, cardH, true)
	p.label(mg+5*mm, cardsTop-7*mm, "SPRÁVCE POPLATKU (OBEC)", false, muted)
	cy := cardsTop - 13*mm
	cy = p.wrap(mg+5*mm, cy, h.RecipientName, leftW-10*mm, 9.5, true, ink, 4.4*mm)
	if h.RecipientAddress != "" {
		cy = p.wrap(mg+5*mm, cy-0.5*mm, h.RecipientAddress, leftW-10*mm, 8, false, secondary, 3.8*mm)
	}
	if h.RecipientContact != "" {
		p.wrap(mg+5*mm, cy-0.5*mm, h.RecipientContact, leftW-10*mm, 7.7, false, muted, 3.6*mm)
	}

	p.card(rx, cardsTop-cardH, rightW, cardH, false)
	p.label(rx+5*mm, cardsTop-7*mm, "OBDOBÍ A VYSTAVENÍ", false, muted)
	p.text(rx+5*mm, cardsTop-13.5*mm, "Období", 7.8, false, muted, false)
	p.text(rx+rightW-5*mm, cardsTop-13.5*mm, czDate(h.PeriodStart)+"–"+czDate(h.PeriodEnd), 8.2, true, ink, true)
	p.text(rx+5*mm, cardsTop-19.5*mm, "Vystaveno", 7.8, false, muted, false)
	p.text(rx+rightW-5*mm, cardsTop-19.5*mm, czDate(h.IssuedOn), 8.2, true, ink, true)
	p.text(rx+5*mm, cardsTop-25.5*mm, "Variabilní symbol", 7.8, false, muted, false)
	p.text(rx+rightW-5*mm, cardsTop-25.5*mm, h.VS, 8.2, true, ink, true)

	return cardsTop - cardH - 10*mm
}

func rowHeightEnhanced(p page, row stayfee.HlaseniRow, note string) float64 {
	name := p.SimpleSplit(row.PropertyName, pdf.Bold, 9, 79*mm)
	addr := p.SimpleSplit(row.PropertyAddress, pdf.Reg, 7.7, 79*mm)
	extra := 0.0
	if note != "" {
		extra = float64(len(p.SimpleSplit(note, pdf.Reg, 7.5, 79*mm))) * 3.6
	}
	return max(14*mm, (float64(len(name))*4.5+float64(len(addr))*4+extra+5)*mm)
}

func tableRowEnhanced(p page, y float64, row stayfee.HlaseniRow, note string) float64 {
	bottom := y - rowHeightEnhanced(p, row, note)
	curY := p.wrap(mg, y, row.PropertyName, 79*mm, 9, true, ink, 4.5*mm)
	if row.PropertyAddress != "" {
		curY = p.wrap(mg, curY-0.3*mm, row.PropertyAddress, 79*mm, 7.7, false, muted, 4*mm)
	}
	if note != "" {
		p.wrap(mg, curY-0.3*mm, note, 79*mm, 7.5, false, secondary, 3.6*mm)
	}
	p.text(rt-62*mm, y-1*mm, strconv.Itoa(row.LiableNights), 9, false, ink, true)
	p.text(rt-39*mm, y-1*mm, amount(row.RateCZK), 9, false, ink, true)
	p.text(rt, y-1*mm, amount(row.AmountCZK), 9, true, ink, true)
	p.rule(bottom+2*mm, false)
	return bottom - 3*mm
}

func summaryEnhanced(p page, y float64, h stayfee.Hlaseni, opts EnhancedOpts) float64 {
	bw := 82 * mm
	bx := rt - bw
	title := "CELKEM K ODVODU OBCI"
	if payee := strings.TrimSpace(h.Payee); payee != "" {
		title = "CELKEM K ODVODU NA ÚČET " + strings.ToUpper(payee)
	}
	titleLines := p.SimpleSplit(title, pdf.Bold, 7, bw-10*mm)
	extraTitleH := float64(max(0, len(titleLines)-1)) * 3.5 * mm
	deltaH := 0.0
	if opts.Version >= 2 && opts.PriorTotalCZK != nil {
		deltaH = 11 * mm
	}
	sh := 27*mm + extraTitleH + deltaH
	p.card(bx, y-sh, bw, sh, true)

	ty := y - 7.5*mm
	for _, line := range titleLines {
		p.text(bx+5*mm, ty, line, 7, true, muted, false)
		ty -= 3.5 * mm
	}
	p.text(rt-5*mm, ty-8.5*mm, amount(h.TotalCZK), 19, true, ink, true)

	if opts.Version >= 2 && opts.PriorTotalCZK != nil {
		prior := *opts.PriorTotalCZK
		diff := h.TotalCZK - prior
		dy := ty - 14.5*mm
		p.text(bx+5*mm, dy, "Původní hlášení:", 7.5, false, muted, false)
		p.text(rt-5*mm, dy, amount(prior), 7.5, false, secondary, true)
		dy -= 4.2 * mm
		label := "Beze změny částky:"
		val := "0 Kč"
		if diff > 0 {
			label = "Rozdíl k doplatku:"
			val = "+" + amount(diff)
		} else if diff < 0 {
			label = "Rozdíl (přeplatek):"
			val = amount(diff)
		}
		p.text(bx+5*mm, dy, label, 7.5, true, coral, false)
		p.text(rt-5*mm, dy, val, 7.5, true, coral, true)
	}

	p.label(mg, y-8*mm, "SOUHRN", false, muted)
	p.text(mg, y-15*mm, nights(h.LiableNights)+" podléhá poplatku", 8.5, false, secondary, false)
	p.text(mg, y-21*mm, nights(h.ExemptNights)+" osvobozeno", 8.5, false, secondary, false)
	p.text(mg, y-26.5*mm, "Lůžkoden = osoba × počet nocí", 7, false, muted, false)
	y -= sh + 10*mm
	if len(h.NotCharged) > 0 {
		p.label(mg, y, "OSVOBOZENÉ OSOBY", false, muted)
		p.rule(y-3.5*mm, false)
		y -= 10 * mm
		for _, it := range h.NotCharged {
			p.text(mg, y, it.Reason, 8.5, false, ink, false)
			p.text(rt, y, fmt.Sprintf("%d os. · %s", it.Count, nights(it.Nights)), 8.5, false, ink, true)
			y -= 5.5 * mm
		}
		y -= 4 * mm
	}
	return y
}

// LayoutEnhanced draws the upgraded stay-fee hlášení across one or more A4 pages.
func LayoutEnhanced(h stayfee.Hlaseni, opts EnhancedOpts) ([]*pdf.Doc, error) {
	if err := Validate(h); err != nil {
		return nil, err
	}
	var docs []*pdf.Doc
	newPage := func() page {
		d := pdf.NewDoc()
		docs = append(docs, d)
		return page{d}
	}
	p := newPage()
	title := "Hlášení k místnímu poplatku z pobytu – " + PeriodPhrase(h)
	if opts.Version >= 2 {
		title = fmt.Sprintf("Opravné hlášení (v%d) k místnímu poplatku z pobytu – %s", opts.Version, PeriodPhrase(h))
	}
	if dt, err := parseDate(h.IssuedOn); err == nil {
		p.MetaWithDate(title, h.PayerName, "UbyHost", time.Date(dt.Year(), dt.Month(), dt.Day(), 0, 0, 0, 0, time.UTC))
	} else {
		p.Meta(title, h.PayerName, "UbyHost")
	}

	y := tableHeader(p, pageTopEnhanced(p, h, false, opts))
	if len(h.Rows) == 0 || h.TotalCZK == 0 {
		msg := "V tomto období nevznikla povinnost odvést poplatek."
		if h.ExemptNights > 0 {
			msg = "V tomto období nevznikla povinnost odvést poplatek (všechny lůžkodny jsou osvobozeny)."
		}
		y = p.wrap(mg, y, msg, rt-mg, 9, false, secondary, 4.5*mm) - 6*mm
	} else {
		for i, row := range h.Rows {
			note := ""
			if i < len(opts.RowPeriodNotes) {
				note = opts.RowPeriodNotes[i]
			}
			if y-rowHeightEnhanced(p, row, note) < 55*mm {
				p = newPage()
				y = tableHeader(p, pageTopEnhanced(p, h, true, opts))
			}
			y = tableRowEnhanced(p, y, row, note)
		}
	}

	needSummary := 48*mm + float64(len(h.NotCharged))*6*mm
	if opts.Version >= 2 && opts.PriorTotalCZK != nil {
		needSummary += 14 * mm
	}
	if y-needSummary < 35*mm {
		p = newPage()
		y = pageTopEnhanced(p, h, true, opts)
	}
	y = summaryEnhanced(p, y, h, opts)

	if y-signatureHeight(p, h) < 28*mm {
		p = newPage()
		y = pageTopEnhanced(p, h, true, opts)
	}
	if _, err := signature(p, y, h); err != nil {
		return nil, err
	}

	total := len(docs)
	for i, d := range docs {
		footerOf(page{d}, i+1, total)
		if opts.Draft {
			d.Watermark("NÁHLED – NEULOŽENÉ HLÁŠENÍ", pdf.Bold, 28, coral, 0.12, 35, pw/2, ph/2)
		}
	}
	return docs, nil
}
