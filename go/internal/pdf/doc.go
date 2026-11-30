// Package pdf draws A4 documents with embedded DejaVu Sans (regular and bold).
//
// Generic layer (reusable across invoices, stay-fee hlášení, and registration forms):
//
//	d := pdf.NewDoc()                            // A4, bottom-left origin in points
//	d.Meta(title, author, creator)
//	d.MetaWithDate(title, author, creator, at)   // deterministic /CreationDate
//	d.Text(x, y, s, pdf.Reg, 9, pdf.Ink)         // baseline y
//	d.TextRight(x, y, s, pdf.Bold, 9, pdf.Ink)
//	y = d.Wrap(x, y, s, width, pdf.Reg, 9, pdf.Ink, 0)
//	d.QR(payload, x, y, size)                    // crisp vector QR modules
//	d.Ops() / d.Bytes() / pdf.PagesBytes(docs...)
package pdf

import (
	"bytes"
	_ "embed"
	"math"
	"strings"
	"time"

	"github.com/signintech/gopdf"
	"github.com/skip2/go-qrcode"
)

//go:embed fonts/DejaVuSans.ttf
var fontReg []byte

//go:embed fonts/DejaVuSans-Bold.ttf
var fontBold []byte

// Font names (REG, BOLD).
const (
	Reg  = "UHSans"
	Bold = "UHSans-Bold"
)

// Page size (A4) and unit.
const (
	W  = 595.2755905511812
	H  = 841.8897637795277
	MM = 72.0 / 25.4
)

// Color is an RGB triple in 0..1.
type Color [3]float64

// RGB builds a Color from 0..255 values.
func RGB(r, g, b int) Color { return Color{float64(r) / 255, float64(g) / 255, float64(b) / 255} }

var regM, boldM *metrics

func init() {
	var err error
	if regM, err = parseMetrics(fontReg); err != nil {
		panic(err)
	}
	if boldM, err = parseMetrics(fontBold); err != nil {
		panic(err)
	}
}

// Op is one recorded draw operation.
type Op struct {
	Kind                   string // text, rect, line, image, qr, link, watermark, meta
	S, Font, Name, URL     string
	Title, Author, Creator string
	CreatedAt              time.Time
	Size, X, Y, W, H, R    float64
	X2, Y2, LW, Alpha, Ang float64
	Fill, Stroke, Color    *Color
	Right                  bool
	PNG                    []byte
}

func col(c *Color) []float64 { return []float64{c[0], c[1], c[2]} }

// Map is the testable JSON form of the op.
func (o Op) Map() map[string]any {
	m := map[string]any{"op": o.Kind}
	switch o.Kind {
	case "text":
		m["s"], m["font"], m["size"], m["x"], m["y"] = o.S, o.Font, o.Size, o.X, o.Y
		m["color"] = col(o.Color)
		m["align"] = "left"
		if o.Right {
			m["align"] = "right"
		}
	case "rect":
		m["x"], m["y"], m["w"], m["h"], m["r"] = o.X, o.Y, o.W, o.H, o.R
		if o.Fill != nil {
			m["fill"] = col(o.Fill)
		}
		if o.Stroke != nil {
			m["stroke"], m["lw"] = col(o.Stroke), o.LW
		}
	case "line":
		m["x"], m["y"], m["x2"], m["y2"], m["lw"], m["color"] = o.X, o.Y, o.X2, o.Y2, o.LW, col(o.Color)
	case "image":
		m["name"], m["x"], m["y"], m["w"], m["h"] = o.Name, o.X, o.Y, o.W, o.H
		if o.S != "" {
			m["payload"] = o.S
		}
	case "qr":
		m["payload"], m["x"], m["y"], m["w"], m["h"] = o.S, o.X, o.Y, o.W, o.H
	case "link":
		m["url"], m["x"], m["y"], m["x2"], m["y2"] = o.URL, o.X, o.Y, o.X2, o.Y2
	case "watermark":
		m["s"], m["font"], m["size"], m["color"] = o.S, o.Font, o.Size, col(o.Color)
		m["alpha"], m["angle"], m["x"], m["y"] = o.Alpha, o.Ang, o.X, o.Y
	case "meta":
		m["title"], m["author"], m["creator"] = o.Title, o.Author, o.Creator
	}
	return m
}

// Doc records the operations of one A4 page.
type Doc struct{ ops []Op }

// NewDoc starts an empty page.
func NewDoc() *Doc { return &Doc{} }

// Ops returns the recorded operations.
func (d *Doc) Ops() []Op { return d.ops }

func fontMetrics(font string) *metrics {
	if font == Bold {
		return boldM
	}
	return regM
}

// Width is string width in points.
func (d *Doc) Width(font, s string, size float64) float64 {
	return fontMetrics(font).width(s, size)
}

// SimpleSplit wraps text greedily on white space; unbroken tokens wider than
// maxW (long URLs, emails, IBANs) are split rune-by-rune to prevent overflow.
func (d *Doc) SimpleSplit(text, font string, size, maxW float64) []string {
	sw := func(s string) float64 { return d.Width(font, s, size) }
	var out []string
	for _, line := range strings.Split(text, "\n") {
		ws := sw(" ")
		var cur []string
		w := -ws
		for _, t := range pyFields(line) {
			lt := sw(t)
			if w+ws+lt <= maxW {
				cur = append(cur, t)
				w += ws + lt
				continue
			}
			if len(cur) > 0 {
				out = append(out, strings.Join(cur, " "))
				cur, w = nil, -ws
			}
			if lt <= maxW || maxW <= 0 {
				cur, w = []string{t}, lt
				continue
			}
			chunks := splitLongToken(t, maxW, sw)
			out = append(out, chunks[:len(chunks)-1]...)
			last := chunks[len(chunks)-1]
			cur, w = []string{last}, sw(last)
		}
		if len(cur) > 0 {
			out = append(out, strings.Join(cur, " "))
		}
	}
	return out
}

func splitLongToken(tok string, maxW float64, sw func(string) float64) []string {
	var chunks []string
	runes := []rune(tok)
	for start := 0; start < len(runes); {
		end := start + 1
		for end < len(runes) && sw(string(runes[start:end+1])) <= maxW {
			end++
		}
		chunks = append(chunks, string(runes[start:end]))
		start = end
	}
	return chunks
}

func (d *Doc) Meta(title, author, creator string) {
	d.ops = append(d.ops, Op{Kind: "meta", Title: title, Author: author, Creator: creator})
}

func (d *Doc) MetaWithDate(title, author, creator string, createdAt time.Time) {
	d.ops = append(d.ops, Op{Kind: "meta", Title: title, Author: author, Creator: creator, CreatedAt: createdAt})
}

func (d *Doc) Text(x, y float64, s, font string, size float64, c Color) {
	d.ops = append(d.ops, Op{Kind: "text", X: x, Y: y, S: s, Font: font, Size: size, Color: &c})
}

func (d *Doc) TextRight(x, y float64, s, font string, size float64, c Color) {
	d.ops = append(d.ops, Op{Kind: "text", X: x, Y: y, S: s, Font: font, Size: size, Color: &c, Right: true})
}

func (d *Doc) Wrap(x, y float64, s string, width float64, font string, size float64, c Color, leading float64) float64 {
	if leading == 0 {
		leading = size * 1.35
	}
	for _, line := range d.SimpleSplit(s, font, size, width) {
		d.Text(x, y, line, font, size, c)
		y -= leading
	}
	return y
}

func (d *Doc) Rect(x, y, w, h, r float64, fill, stroke *Color, lw float64) {
	d.ops = append(d.ops, Op{Kind: "rect", X: x, Y: y, W: w, H: h, R: r, Fill: fill, Stroke: stroke, LW: lw})
}

func (d *Doc) Line(x1, y1, x2, y2 float64, c Color, lw float64) {
	d.ops = append(d.ops, Op{Kind: "line", X: x1, Y: y1, X2: x2, Y2: y2, Color: &c, LW: lw})
}

func (d *Doc) Image(name string, png []byte, x, y, w, h float64) {
	d.ops = append(d.ops, Op{Kind: "image", Name: name, PNG: png, X: x, Y: y, W: w, H: h})
}

// QR records a crisp vector QR code (medium EC) in the square box (x, y, size, size).
func (d *Doc) QR(payload string, x, y, size float64) error {
	if _, err := qrcode.New(payload, qrcode.Medium); err != nil {
		return err
	}
	d.ops = append(d.ops, Op{Kind: "qr", S: payload, X: x, Y: y, W: size, H: size})
	return nil
}

func (d *Doc) Link(url string, x1, y1, x2, y2 float64) {
	d.ops = append(d.ops, Op{Kind: "link", URL: url, X: x1, Y: y1, X2: x2, Y2: y2})
}

func (d *Doc) Watermark(s, font string, size float64, c Color, alpha, angle, cx, cy float64) {
	d.ops = append(d.ops, Op{Kind: "watermark", S: s, Font: font, Size: size, Color: &c, Alpha: alpha, Ang: angle, X: cx, Y: cy})
}

func u8(v float64) uint8              { return uint8(math.Round(v * 255)) }
func (d *Doc) Bytes() ([]byte, error) { return PagesBytes(d) }
func Mark() []byte                    { return markPNG }

// PagesBytes replays several Docs into one deterministic multi-page A4 PDF.
func PagesBytes(docs ...*Doc) ([]byte, error) {
	p := &gopdf.GoPdf{}
	p.Start(gopdf.Config{Unit: gopdf.UnitPT, PageSize: gopdf.Rect{W: W, H: H}})
	if err := p.AddTTFFontData(Reg, fontReg); err != nil {
		return nil, err
	}
	if err := p.AddTTFFontData(Bold, fontBold); err != nil {
		return nil, err
	}
	info := gopdf.PdfInfo{Producer: "UbyHost", Creator: "UbyHost"}
	for _, d := range docs {
		p.AddPage()
		for _, o := range d.ops {
			switch o.Kind {
			case "meta":
				info.Title, info.Author, info.Creator = o.Title, o.Author, o.Creator
				if !o.CreatedAt.IsZero() {
					info.CreationDate = o.CreatedAt.UTC()
				}
			case "text":
				if err := p.SetFont(o.Font, "", o.Size); err != nil {
					return nil, err
				}
				p.SetTextColor(u8(o.Color[0]), u8(o.Color[1]), u8(o.Color[2]))
				x := o.X
				if o.Right {
					x -= fontMetrics(o.Font).width(o.S, o.Size)
				}
				p.SetXY(x, H-o.Y-baselineOffset(o.Size))
				if err := p.Text(o.S); err != nil {
					return nil, err
				}
			case "rect":
				style := ""
				if o.Fill != nil {
					p.SetFillColor(u8(o.Fill[0]), u8(o.Fill[1]), u8(o.Fill[2]))
					style += "F"
				}
				if o.Stroke != nil {
					p.SetStrokeColor(u8(o.Stroke[0]), u8(o.Stroke[1]), u8(o.Stroke[2]))
					p.SetLineWidth(o.LW)
					style += "D"
				}
				top := H - (o.Y + o.H)
				if o.R > 0 {
					if err := p.Rectangle(o.X, top, o.X+o.W, top+o.H, style, o.R, 20); err != nil {
						return nil, err
					}
				} else {
					if o.Stroke == nil {
						p.SetLineWidth(0)
					}
					if err := p.Rectangle(o.X, top, o.X+o.W, top+o.H, style, 0, 0); err != nil {
						return nil, err
					}
				}
			case "line":
				p.SetStrokeColor(u8(o.Color[0]), u8(o.Color[1]), u8(o.Color[2]))
				p.SetLineWidth(o.LW)
				p.Line(o.X, H-o.Y, o.X2, H-o.Y2)
			case "image":
				h, err := gopdf.ImageHolderByBytes(o.PNG)
				if err != nil {
					return nil, err
				}
				if err := p.ImageByHolderWithOptions(h, gopdf.ImageOptions{X: o.X, Y: H - o.Y - o.H, Rect: &gopdf.Rect{W: o.W, H: o.H}}); err != nil {
					return nil, err
				}
			case "qr":
				if err := renderVectorQR(p, o); err != nil {
					return nil, err
				}
			case "link":
				p.AddExternalLink(o.URL, o.X, H-o.Y2, o.X2-o.X, o.Y2-o.Y)
			case "watermark":
				if err := p.SetFont(o.Font, "", o.Size); err != nil {
					return nil, err
				}
				p.SetTextColor(u8(o.Color[0]), u8(o.Color[1]), u8(o.Color[2]))
				p.Rotate(o.Ang, o.X, H-o.Y)
				p.SetXY(o.X-fontMetrics(o.Font).width(o.S, o.Size)/2, H-o.Y-wmOffset(o.Font, o.Size))
				opt := gopdf.CellOption{Transparency: &gopdf.Transparency{Alpha: o.Alpha, BlendModeType: gopdf.NormalBlendMode}}
				if err := p.CellWithOption(&gopdf.Rect{W: fontMetrics(o.Font).width(o.S, o.Size) + 1, H: o.Size}, o.S, opt); err != nil {
					return nil, err
				}
				p.RotateReset()
			}
		}
	}
	p.SetInfo(info)
	var buf bytes.Buffer
	if _, err := p.WriteTo(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func baselineOffset(size float64) float64        { return 0 }
func wmOffset(font string, size float64) float64 { return size * 25.83 / 34 }
