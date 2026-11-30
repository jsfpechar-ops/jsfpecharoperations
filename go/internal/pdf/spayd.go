package pdf

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/signintech/gopdf"
	"github.com/skip2/go-qrcode"
	"golang.org/x/text/unicode/norm"
)

const qrChars = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ $+-./:"

// asciiUpper normalizes text to SPAYD-safe uppercase ASCII within limit bytes.
func asciiUpper(text string, limit int) string {
	var up strings.Builder
	for _, r := range norm.NFKD.String(text) {
		if norm.NFC.PropertiesString(string(r)).CCC() != 0 {
			continue
		}
		if r == 'ß' {
			up.WriteString("SS")
			continue
		}
		up.WriteRune(unicode.ToUpper(r))
	}
	var b strings.Builder
	lastSpace := false
	for _, r := range up.String() {
		if !strings.ContainsRune(qrChars, r) {
			r = ' '
		}
		if r == ' ' {
			if lastSpace {
				continue
			}
			lastSpace = true
		} else {
			lastSpace = false
		}
		b.WriteRune(r)
	}
	plain := strings.TrimSpace(b.String())
	if len(plain) > limit {
		plain = plain[:limit]
	}
	return strings.TrimRight(plain, " ")
}

func stripSpacesUpper(s string) string {
	var b strings.Builder
	for _, r := range s {
		if !unicode.IsSpace(r) {
			b.WriteRune(unicode.ToUpper(r))
		}
	}
	return b.String()
}

// BuildSPAYD constructs a validated SPAYD 1.0 payload in CZK.
// It rejects non-positive amounts, blank IBANs, and non-numeric or >10-digit Czech VS.
func BuildSPAYD(iban string, haler int64, vs, message, bic string) (string, error) {
	if haler <= 0 {
		return "", errors.New("pdf: SPAYD amount must be positive")
	}
	cleanIBAN := stripSpacesUpper(iban)
	if cleanIBAN == "" {
		return "", errors.New("pdf: SPAYD IBAN is required")
	}
	account := cleanIBAN
	if cleanBIC := stripSpacesUpper(bic); cleanBIC != "" {
		account += "+" + cleanBIC
	}
	cleanVS := strings.TrimSpace(vs)
	if cleanVS != "" {
		if len(cleanVS) > 10 {
			return "", fmt.Errorf("pdf: SPAYD X-VS %q exceeds 10 digits", cleanVS)
		}
		for _, r := range cleanVS {
			if r < '0' || r > '9' {
				return "", fmt.Errorf("pdf: SPAYD X-VS %q must be digits only", cleanVS)
			}
		}
	}
	parts := []string{
		"SPD",
		"1.0",
		"ACC:" + account,
		fmt.Sprintf("AM:%d.%02d", haler/100, haler%100),
		"CC:CZK",
	}
	if cleanVS != "" {
		parts = append(parts, "X-VS:"+cleanVS)
	}
	if msg := asciiUpper(message, 60); msg != "" {
		parts = append(parts, "MSG:"+msg)
	}
	return strings.Join(parts, "*"), nil
}

// spayd is kept for legacy compatibility with callers expecting a string without validation error.
func spayd(iban string, haler int64, vs, message, bic string) string {
	if s, err := BuildSPAYD(iban, haler, vs, message, bic); err == nil {
		return s
	}
	account := stripSpacesUpper(iban)
	if cleanBIC := stripSpacesUpper(bic); cleanBIC != "" {
		account += "+" + cleanBIC
	}
	sign := ""
	if haler < 0 {
		sign, haler = "-", -haler
	}
	return strings.Join([]string{
		"SPD", "1.0", "ACC:" + account,
		fmt.Sprintf("AM:%s%d.%02d", sign, haler/100, haler%100),
		"CC:CZK", "X-VS:" + vs, "MSG:" + asciiUpper(message, 60),
	}, "*")
}

// qrPNG renders a raster PNG QR code (kept for any non-vector caller).
func qrPNG(payload string) ([]byte, error) {
	code, err := qrcode.New(payload, qrcode.Medium)
	if err != nil {
		return nil, err
	}
	return code.PNG(-6)
}

// renderVectorQR draws QR modules directly as PDF vector rectangles, merging
// contiguous dark horizontal runs per row for sharp print output and small size.
func renderVectorQR(p *gopdf.GoPdf, o Op) error {
	code, err := qrcode.New(o.S, qrcode.Medium)
	if err != nil {
		return err
	}
	code.DisableBorder = true
	bm := code.Bitmap()
	const quiet = 2
	n := len(bm)
	cell := o.W / float64(n+2*quiet)
	top := H - (o.Y + o.H)
	p.SetLineWidth(0)
	p.SetFillColor(255, 255, 255)
	if err := p.Rectangle(o.X, top, o.X+o.W, top+o.H, "F", 0, 0); err != nil {
		return err
	}
	p.SetFillColor(0, 0, 0)
	for row := 0; row < n; row++ {
		y1 := top + float64(row+quiet)*cell
		y2 := y1 + cell
		for col := 0; col < n; {
			if !bm[row][col] {
				col++
				continue
			}
			end := col + 1
			for end < n && bm[row][end] {
				end++
			}
			x1 := o.X + float64(col+quiet)*cell
			x2 := o.X + float64(end+quiet)*cell
			if err := p.Rectangle(x1, y1, x2, y2, "F", 0, 0); err != nil {
				return err
			}
			col = end
		}
	}
	return nil
}
