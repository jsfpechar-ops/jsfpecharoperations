package onboarding

import (
	"bytes"
	_ "embed"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/signintech/gopdf"
	"github.com/skip2/go-qrcode"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
)

//go:embed fonts/DejaVuSans.ttf
var qrFontRegular []byte

//go:embed fonts/DejaVuSans-Bold.ttf
var qrFontBold []byte

const (
	qrFontRegName  = "DejaVuSans"
	qrFontBoldName = "DejaVuSans-Bold"

	// A5 portrait in points (148mm x 210mm).
	a5W = 419.527559
	a5H = 595.275591
)

// QRCardData holds the text rendered onto one printable A5 door/fridge card.
type QRCardData struct {
	ApartmentName string
	GuestURL      string
	PIN           string
	OperatorName  string
}

// RenderQRCardPDF renders an A5 single-page printable QR door card PDF.
func RenderQRCardPDF(d QRCardData) ([]byte, error) {
	p := &gopdf.GoPdf{}
	p.Start(gopdf.Config{
		Unit:     gopdf.UnitPT,
		PageSize: gopdf.Rect{W: a5W, H: a5H},
	})
	if err := p.AddTTFFontData(qrFontRegName, qrFontRegular); err != nil {
		return nil, err
	}
	if err := p.AddTTFFontData(qrFontBoldName, qrFontBold); err != nil {
		return nil, err
	}
	p.SetInfo(gopdf.PdfInfo{
		Title:    "Online check-in: " + d.ApartmentName,
		Author:   "UbyHost",
		Creator:  "UbyHost",
		Producer: "UbyHost",
	})
	p.AddPage()

	// Warm page frame + coral top bar (#c85a52 = 200, 90, 82).
	p.SetFillColor(247, 247, 245) // --canvas #f7f7f5
	p.RectFromUpperLeftWithStyle(0, 0, a5W, a5H, "F")

	margin := 24.0
	cardX, cardY := margin, margin
	cardW, cardH := a5W-2*margin, a5H-2*margin

	p.SetFillColor(255, 255, 255)
	p.SetStrokeColor(222, 222, 217) // --border #deded9
	p.SetLineWidth(1)
	if err := p.Rectangle(cardX, cardY, cardX+cardW, cardY+cardH, "DF", 10, 10); err != nil {
		return nil, err
	}

	// Top coral accent bar.
	p.SetFillColor(200, 90, 82)
	p.RectFromUpperLeftWithStyle(cardX+16, cardY+14, cardW-32, 4, "F")

	// Brand kicker.
	y := cardY + 28
	if err := drawCentered(p, qrFontBoldName, 10, 150, 62, 56, "UBYHOST · ONLINE CHECK-IN", cardX+16, y, cardW-32); err != nil {
		return nil, err
	}
	y += 18

	// Apartment title (wrap up to 2 lines cleanly).
	aptName := strings.TrimSpace(d.ApartmentName)
	if aptName == "" {
		aptName = "Check-in"
	}
	lines := wrapWords(p, qrFontBoldName, 17, aptName, cardW-40)
	if len(lines) > 2 {
		lines = lines[:2]
	}
	for _, line := range lines {
		if err := drawCentered(p, qrFontBoldName, 17, 32, 32, 30, line, cardX+20, y, cardW-40); err != nil {
			return nil, err
		}
		y += 22
	}
	y += 8

	// Crisp vector QR box.
	qrSize := 168.0
	qrPad := 10.0
	boxW := qrSize + 2*qrPad
	boxX := (a5W - boxW) / 2
	boxY := y

	p.SetFillColor(255, 255, 255)
	p.SetStrokeColor(201, 201, 194) // --border-strong
	p.SetLineWidth(0.8)
	if err := p.Rectangle(boxX, boxY, boxX+boxW, boxY+boxW, "DF", 8, 8); err != nil {
		return nil, err
	}
	if err := drawVectorQR(p, d.GuestURL, boxX+qrPad, boxY+qrPad, qrSize); err != nil {
		return nil, err
	}
	y = boxY + boxW + 12

	// Readable short URL.
	displayURL := strings.TrimPrefix(strings.TrimPrefix(d.GuestURL, "https://"), "http://")
	if err := drawCentered(p, qrFontBoldName, 9.5, 80, 80, 76, displayURL, cardX+16, y, cardW-32); err != nil {
		return nil, err
	}
	y += 18

	// Optional Access PIN pill.
	if pin := strings.TrimSpace(d.PIN); pin != "" {
		pinW := 180.0
		pinH := 38.0
		pinX := (a5W - pinW) / 2
		p.SetFillColor(249, 233, 231)   // --brand-soft #f9e9e7
		p.SetStrokeColor(240, 201, 196) // --coral-200
		p.SetLineWidth(0.8)
		if err := p.Rectangle(pinX, y, pinX+pinW, y+pinH, "DF", 6, 6); err != nil {
			return nil, err
		}
		if err := drawCentered(p, qrFontRegName, 8, 150, 62, 56, "PŘÍSTUPOVÝ PIN / ACCESS PIN", pinX, y+7, pinW); err != nil {
			return nil, err
		}
		if err := drawCentered(p, qrFontBoldName, 16, 32, 32, 30, pin, pinX, y+19, pinW); err != nil {
			return nil, err
		}
		y += pinH + 14
	} else {
		y += 8
	}

	// Divider.
	p.SetStrokeColor(222, 222, 217)
	p.SetLineWidth(0.6)
	p.Line(cardX+24, y, cardX+cardW-24, y)
	y += 14

	// 3-step bilingual CS + EN guest check-in instructions.
	steps := []struct {
		num string
		cs  string
		en  string
	}{
		{"1", "Naskenujte QR kód telefonem", "Scan the QR code with your phone"},
		{"2", "Zadejte PIN a vyplňte údaje hostů", "Enter the PIN and fill in guest details"},
		{"3", "Hotovo, přejeme příjemný pobyt!", "All done, enjoy your stay!"},
	}
	if strings.TrimSpace(d.PIN) == "" {
		steps[1] = struct{ num, cs, en string }{
			"2", "Vyplňte údaje všech hostů v mobilu", "Fill in guest details on your phone",
		}
	}

	leftX := cardX + 28
	for _, st := range steps {
		// Small numbered circle.
		p.SetFillColor(249, 233, 231)
		p.Oval(leftX, y+1, leftX+18, y+19)
		if err := drawCentered(p, qrFontBoldName, 9, 150, 62, 56, st.num, leftX, y+5, 18); err != nil {
			return nil, err
		}
		if err := drawLeft(p, qrFontBoldName, 9.5, 32, 32, 30, st.cs, leftX+26, y+1); err != nil {
			return nil, err
		}
		if err := drawLeft(p, qrFontRegName, 8.5, 115, 115, 110, st.en, leftX+26, y+13); err != nil {
			return nil, err
		}
		y += 30
	}

	// Footer with operator name if present.
	footerY := cardY + cardH - 22
	footer := "UbyHost · Bezpečný online check-in / Secure online check-in"
	if op := strings.TrimSpace(d.OperatorName); op != "" {
		footer = op + " · UbyHost"
	}
	if err := drawCentered(p, qrFontRegName, 7.5, 146, 146, 140, footer, cardX+16, footerY, cardW-32); err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	if _, err := p.WriteTo(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func drawCentered(p *gopdf.GoPdf, font string, size float64, r, g, b uint8, text string, x, y, w float64) error {
	if err := p.SetFont(font, "", size); err != nil {
		return err
	}
	p.SetTextColor(r, g, b)
	tw, err := p.MeasureTextWidth(text)
	if err != nil {
		return err
	}
	tx := x + (w-tw)/2
	if tx < x {
		tx = x
	}
	p.SetXY(tx, y)
	return p.Cell(nil, text)
}

func drawLeft(p *gopdf.GoPdf, font string, size float64, r, g, b uint8, text string, x, y float64) error {
	if err := p.SetFont(font, "", size); err != nil {
		return err
	}
	p.SetTextColor(r, g, b)
	p.SetXY(x, y)
	return p.Cell(nil, text)
}

func wrapWords(p *gopdf.GoPdf, font string, size float64, text string, maxW float64) []string {
	if err := p.SetFont(font, "", size); err != nil {
		return []string{text}
	}
	words := strings.Fields(text)
	if len(words) == 0 {
		return nil
	}
	var lines []string
	cur := words[0]
	for _, w := range words[1:] {
		cand := cur + " " + w
		tw, err := p.MeasureTextWidth(cand)
		if err == nil && tw <= maxW {
			cur = cand
		} else {
			lines = append(lines, cur)
			cur = w
		}
	}
	lines = append(lines, cur)
	return lines
}

func drawVectorQR(p *gopdf.GoPdf, payload string, x, y, size float64) error {
	q, err := qrcode.New(payload, qrcode.Medium)
	if err != nil {
		return err
	}
	q.DisableBorder = true
	bmp := q.Bitmap()
	n := len(bmp)
	if n == 0 {
		return nil
	}
	cell := size / float64(n)
	p.SetFillColor(32, 32, 30)
	for row := 0; row < n; row++ {
		for col := 0; col < n; col++ {
			if bmp[row][col] {
				p.RectFromUpperLeftWithStyle(x+float64(col)*cell, y+float64(row)*cell, cell+0.15, cell+0.15, "F")
			}
		}
	}
	return nil
}

// QRCardPDFHandler serves GET /apartments/{id}/qr-card.pdf (M1 Part 1).
// Owner-scoped behind hostweb.Login; returns 404 when not found or owned by another workspace.
func QRCardPDFHandler(pool *pgxpool.Pool, getenv func(string) string, now func() time.Time) http.HandlerFunc {
	s := &wizardServer{pool: pool, getenv: getenv, now: now}
	return func(w http.ResponseWriter, r *http.Request) {
		at := s.now()
		id, ok := wizardPathID(w, r)
		if !ok {
			return
		}
		h, err := hostweb.Login(w, r, s.pool, s.getenv, at)
		if err != nil {
			serverError(w, err)
			return
		}
		if h == nil {
			return
		}
		ctx := r.Context()
		apt, err := s.wizardLoadApt(ctx, h.Workspace.ID, id)
		if err != nil {
			serverError(w, err)
			return
		}
		if apt == nil {
			http.NotFound(w, r)
			return
		}
		linkKey, err := s.wizardLinkKey(ctx, apt, at)
		if err != nil {
			serverError(w, err)
			return
		}
		if linkKey == "" {
			http.NotFound(w, r)
			return
		}
		var opName string
		if apt.LegalEntityID != nil {
			_ = s.pool.QueryRow(ctx, `SELECT COALESCE(name, '') FROM legal_entity WHERE id = $1 AND owner_user_id IS NOT DISTINCT FROM $2`, *apt.LegalEntityID, h.Workspace.ID).Scan(&opName)
		}
		guestURL := wizardPublicBase(s.getenv) + "/l/" + linkKey
		pdfBytes, err := RenderQRCardPDF(QRCardData{
			ApartmentName: apt.InternalName,
			GuestURL:      guestURL,
			PIN:           apt.PermalinkPIN,
			OperatorName:  opName,
		})
		if err != nil {
			serverError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="qr-checkin-%d.pdf"`, apt.ID))
		w.Header().Set("Cache-Control", "private, no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(pdfBytes)
	}
}
