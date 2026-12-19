package mailnotify

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/validation"
)

// RenderShellParams builds the unified warm-stationery HTML shell used by all
// guest and host e-mails. When PropertyHeader is non-empty, the sheet opens
// with a property-first cream letterhead (for guests); otherwise it renders the
// UbyHost logo letterhead (for hosts and operators).
type RenderShellParams struct {
	PublicBaseURL  string
	Lang           string
	Title          string
	Preheader      string
	PropertyHeader string
	StayDates      string // optional stay date range shown under PropertyHeader
	CategoryLabel  string // optional uppercase label shown in host letterhead
	Host           *Host  // optional host contact rendered as a compact tap-button strip
	Blocks         []string
	FooterLines    []any
	FallbackURL    string
	FallbackLabel  string
}

// FormatPhone formats compact international phone strings such as "+420776596478"
// into readable groups ("+420 776 596 478"). Already-spaced inputs are returned trimmed.
func FormatPhone(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, " -()") {
		return s
	}
	if strings.HasPrefix(s, "+") {
		digits := s[1:]
		for _, r := range digits {
			if r < '0' || r > '9' {
				return s
			}
		}
		switch {
		case len(digits) == 12 && (strings.HasPrefix(digits, "420") || strings.HasPrefix(digits, "421")):
			return "+" + digits[:3] + " " + digits[3:6] + " " + digits[6:9] + " " + digits[9:]
		case len(digits) >= 10 && len(digits) <= 13:
			ccLen := 2
			if len(digits) == 12 {
				ccLen = 3
			}
			cc, rest := digits[:ccLen], digits[ccLen:]
			var groups []string
			for len(rest) > 0 {
				n := 3
				if len(rest) == 4 {
					n = 4
				} else if len(rest) < 3 {
					n = len(rest)
				}
				groups = append(groups, rest[:n])
				rest = rest[n:]
			}
			return "+" + cc + " " + strings.Join(groups, " ")
		}
	}
	return s
}

func guestNeedHelpLabel(lang, hostName string) string {
	code := GuestLanguage(lang)
	name := strings.TrimSpace(hostName)
	switch code {
	case "cs":
		if name != "" {
			return "Pokud budete potřebovat pomoc, neváhejte kontaktovat hostitele – " + name
		}
		return "Pokud budete potřebovat pomoc, neváhejte kontaktovat hostitele"
	case "de":
		if name != "" {
			return "Wenn Sie Hilfe benötigen, wenden Sie sich gerne an Ihren Gastgeber, " + name
		}
		return "Wenn Sie Hilfe benötigen, wenden Sie sich gerne an Ihren Gastgeber"
	case "es":
		if name != "" {
			return "Si necesita ayuda, no dude en contactar con su anfitrión, " + name
		}
		return "Si necesita ayuda, no dude en contactar con su anfitrión"
	case "fr":
		if name != "" {
			return "Si vous avez besoin d'aide, n'hésitez pas à contacter votre hôte, " + name
		}
		return "Si vous avez besoin d'aide, n'hésitez pas à contacter votre hôte"
	case "uk":
		if name != "" {
			return "Якщо вам знадобиться допомога, не соромтеся звернутися до господаря – " + name
		}
		return "Якщо вам знадобиться допомога, не соромтеся звернутися до господаря"
	default:
		if name != "" {
			return "If you need any help, please do not hesitate to contact your host, " + name
		}
		return "If you need any help, please do not hesitate to contact your host"
	}
}

func renderHostContactStrip(lang string, host *Host) string {
	if host == nil {
		return ""
	}
	email := strings.TrimSpace(host.Email)
	phone := strings.TrimSpace(host.Phone)
	name := strings.TrimSpace(host.Name)
	if email == "" && phone == "" && name == "" {
		return ""
	}
	var btns []string
	btnStyle := `display:inline-block;padding:9px 14px;background:` + Surface + `;border:1.5px solid #c9c3b8;` +
		`border-radius:8px;font:700 14px/1.2 ` + Font + `;color:` + Ink + `;text-decoration:none;margin:0 8px 6px 0;`
	if phone != "" {
		telHref := "tel:" + strings.ReplaceAll(strings.ReplaceAll(phone, " ", ""), "-", "")
		btns = append(btns, `<a href="`+Esc(telHref)+`" style="`+btnStyle+`">`+Esc(FormatPhone(phone))+`</a>`)
	}
	if email != "" {
		btns = append(btns, `<a href="mailto:`+Esc(email)+`" style="`+btnStyle+`">`+Esc(email)+`</a>`)
	}
	btnHTML := ""
	if len(btns) > 0 {
		btnHTML = `<div style="padding:10px 0 0 0;">` + strings.Join(btns, "") + `</div>`
	}
	return `<tr><td style="padding:20px 0 0 0;">` +
		`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="background:` + LetterheadBG + `;border-top:1px solid ` + LineSoft + `;border-collapse:collapse;">` +
		`<tr><td style="padding:16px 28px 12px 28px;">` +
		`<div style="font:600 13.5px/1.35 ` + Font + `;color:` + InkSecondary + `;">` + Esc(guestNeedHelpLabel(lang, name)) + `</div>` +
		btnHTML +
		`</td></tr></table></td></tr>`
}

// NormaliseHTMLTag returns a clean lowercase language code for <html lang="...">.
func NormaliseHTMLTag(lang string) string {
	code := strings.ToLower(strings.TrimSpace(lang))
	code = strings.ReplaceAll(code, "_", "-")
	if i := strings.Index(code, "-"); i >= 0 {
		code = code[:i]
	}
	if code == "sk" {
		return "cs"
	}
	switch code {
	case "cs", "en", "vi", "de", "es", "fr", "uk":
		return code
	default:
		return "en"
	}
}

// RenderShell builds the shared warm-stationery light-mode HTML e-mail shell.
func RenderShell(p RenderShellParams) string {
	var footer strings.Builder
	// When Host is rendered as a dedicated warm contact strip, suppress redundant
	// host-name and []FooterLink contact rows from the fine-print footer below.
	hasHostStrip := strings.TrimSpace(p.PropertyHeader) != "" && p.Host != nil &&
		(strings.TrimSpace(p.Host.Email) != "" || strings.TrimSpace(p.Host.Phone) != "" || strings.TrimSpace(p.Host.Name) != "")
	hostLabelPrefix := ""
	if hasHostStrip {
		hostLabelPrefix = GuestText(p.Lang, "mail_guest_footer_host_label", nil) + ":"
	}
	lineIdx := 0
	for _, line := range p.FooterLines {
		if hasHostStrip {
			if _, isLinks := line.([]FooterLink); isLinks {
				continue
			}
			if s, ok := line.(string); ok && hostLabelPrefix != "" && strings.HasPrefix(s, hostLabelPrefix) {
				continue
			}
		}
		if lineIdx > 0 {
			footer.WriteString(`<div style="padding:3px 0 0 0;">` + footerLineHTML(line) + `</div>`)
		} else {
			footer.WriteString(`<div>` + footerLineHTML(line) + `</div>`)
		}
		lineIdx++
	}
	if strings.TrimSpace(p.FallbackURL) != "" {
		lbl := strings.TrimSpace(p.FallbackLabel)
		if lbl == "" {
			lbl = HostLinkFallback(p.Lang)
		}
		pad := "0"
		if lineIdx > 0 {
			pad = "8px"
		}
		footer.WriteString(`<div style="padding:` + pad + ` 0 0 0;font:400 11px/1.45 ` + Font + `;color:` + InkMuted + `;overflow-wrap:anywhere;word-break:break-word;">` +
			Esc(lbl) + ` <a href="` + Esc(p.FallbackURL) + `" style="color:` + InkMuted + `;text-decoration:underline;overflow-wrap:anywhere;">` + Esc(p.FallbackURL) + `</a></div>`)
	}
	preheaderHTML := ""
	if p.Preheader != "" {
		preheaderHTML = `<div style="display:none;font-size:1px;line-height:1px;max-height:0;` +
			`max-width:0;opacity:0;overflow:hidden;mso-hide:all;">` + Esc(p.Preheader) + preheaderSpacer + `</div>`
	}

	var headerRow string
	if prop := strings.TrimSpace(p.PropertyHeader); prop != "" {
		datesHTML := ""
		if d := strings.TrimSpace(p.StayDates); d != "" {
			datesHTML = `<div style="padding:3px 0 0 0;font:400 13.5px/1.35 ` + Font + `;color:` + InkSecondary + `;">` + Esc(d) + `</div>`
		}
		headerRow = `<tr><td style="background:` + LetterheadBG + `;padding:18px 28px 16px 28px;border-bottom:1px solid ` + LineSoft + `;">` +
			`<div style="font:700 16px/1.3 ` + Font + `;color:` + Ink + `;letter-spacing:-0.01em;">` + Esc(prop) + `</div>` +
			datesHTML +
			`</td></tr>`
	} else {
		logo := strings.TrimRight(p.PublicBaseURL, "/") + LogoPath
		width := strconv.Itoa(LogoWidth)
		catHTML := ""
		if cat := strings.TrimSpace(p.CategoryLabel); cat != "" {
			catHTML = `<td align="right" valign="middle" style="font:700 11px/1.2 ` + Font + `;color:` + InkMuted + `;text-transform:uppercase;letter-spacing:0.08em;">` + Esc(cat) + `</td>`
		}
		headerRow = `<tr><td style="background:` + Surface + `;padding:16px 28px 14px 28px;border-bottom:1px solid ` + LineSoft + `;">` +
			`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="border-collapse:collapse;"><tr>` +
			`<td valign="middle"><img src="` + Esc(logo) + `" width="` + width + `" alt="UbyHost" ` +
			`style="display:block;border:0;outline:none;text-decoration:none;width:` + width + `px;max-width:100%;height:auto;` +
			`font:700 18px/1.2 ` + Font + `;color:` + Ink + `;"></td>` +
			catHTML +
			`</tr></table></td></tr>`
	}

	hostStrip := ""
	if hasHostStrip {
		hostStrip = renderHostContactStrip(p.Lang, p.Host)
	}
	footerTopPad := "20px"
	footerBorder := `border-top:1px solid ` + LineSoft + `;padding:14px 28px 18px 28px;`
	if hostStrip != "" {
		footerTopPad = "0"
		footerBorder = `border-top:1px solid ` + LineSoft + `;padding:12px 28px 18px 28px;`
	}

	htmlLang := NormaliseHTMLTag(p.Lang)
	return `<!doctype html>
<html lang="` + Esc(htmlLang) + `">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="color-scheme" content="light only">
<title>` + Esc(p.Title) + `</title>
</head>
<body style="margin:0;padding:0;background:` + Canvas + `;">
` + preheaderHTML + `
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="background:` + Canvas + `;border-collapse:collapse;">
<tr><td align="center" style="padding:20px 12px 28px 12px;">
<table role="presentation" width="600" cellpadding="0" cellspacing="0" border="0" style="width:100%;max-width:600px;background:` + Surface + `;border:1.5px solid ` + Line + `;border-radius:12px;overflow:hidden;border-collapse:separate;">
<tr><td style="height:4px;line-height:4px;font-size:0;background:` + BrandAction + `;">&nbsp;</td></tr>
` + headerRow + `
` + strings.Join(p.Blocks, "") + `
` + hostStrip + `
<tr><td style="padding:` + footerTopPad + ` 0 0 0;">
<div style="` + footerBorder + `font:400 11.5px/1.45 ` + Font + `;color:` + InkMuted + `;">
` + footer.String() + `
</div>
</td></tr>
</table>
</td></tr>
</table>
</body>
</html>
`
}

// ActionButton renders a full-area clickable terracotta primary button.
// Padding lives on <a> (with mso-padding-alt on <td>) so tapping anywhere in
// the button works in Apple Mail, iOS Mail, Gmail and Outlook.
func ActionButton(url, label string) string {
	return `<table role="presentation" cellpadding="0" cellspacing="0" border="0" style="border-collapse:separate;margin:0 0 6px 0;">` +
		`<tr><td style="background:` + BrandAction + `;border-radius:10px;mso-padding-alt:15px 28px;">` +
		`<a href="` + Esc(url) + `" style="display:inline-block;padding:15px 28px;border-radius:10px;` +
		`background:` + BrandAction + `;font:700 16.5px/20px ` + Font + `;color:` + Surface + `;text-decoration:none;">` +
		Esc(label) + `</a></td></tr></table>`
}

// BlockActionButton wraps ActionButton in a padded table row.
func BlockActionButton(url, label string) string {
	return `<tr><td style="padding:18px 28px 0 28px;">` + ActionButton(url, label) + `</td></tr>`
}

// BlockFinePrint renders genuinely small, low-emphasis 11.5px helper text so
// legal and fallback copy never competes with the main bits.
func BlockFinePrint(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return `<tr><td style="padding:8px 28px 0 28px;"><p style="margin:0;font:400 11.5px/1.45 ` +
		Font + `;color:` + InkMuted + `;">` + Esc(text) + `</p></td></tr>`
}

// BlockReceiptSummary renders the send-time "What you sent" confirmation in
// compact, quiet 12px fine-print styling beneath a soft hairline divider.
func BlockReceiptSummary(title string, lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(`<tr><td style="padding:18px 28px 0 28px;"><div style="border-top:1px solid ` + LineSoft + `;padding:12px 0 0 0;">`)
	if strings.TrimSpace(title) != "" {
		b.WriteString(`<div style="font:700 11px/1.3 ` + Font + `;color:` + InkMuted + `;text-transform:uppercase;letter-spacing:0.06em;padding:0 0 4px 0;">` + Esc(title) + `</div>`)
	}
	for _, line := range lines {
		b.WriteString(`<div style="font:400 12px/1.45 ` + Font + `;color:` + InkMuted + `;padding:2px 0 0 0;">` + Esc(line) + `</div>`)
	}
	b.WriteString(`</div></td></tr>`)
	return b.String()
}

// BlockCallout renders a compact editorial alert strip (warning, urgent, or info).
func BlockCallout(title, body, tone string) string {
	if strings.TrimSpace(title) == "" && strings.TrimSpace(body) == "" {
		return ""
	}
	bg, border, accent, ink := LetterheadBG, Line, CodeBorder, Ink
	switch tone {
	case "warning":
		bg, border, accent, ink = WarnBG, WarnBorder, WarnBorder, WarnInk
	case "urgent":
		bg, border, accent, ink = UrgentBG, "#e4a39e", UrgentBorder, UrgentInk
	}
	var inner strings.Builder
	if strings.TrimSpace(title) != "" {
		inner.WriteString(`<div style="font:700 12.5px/1.35 ` + Font + `;color:` + ink + `;text-transform:uppercase;letter-spacing:0.05em;padding:0 0 4px 0;">` + Esc(title) + `</div>`)
	}
	if strings.TrimSpace(body) != "" {
		weight := "400"
		if tone == "warning" || tone == "urgent" {
			weight = "600"
		}
		inner.WriteString(`<div style="font:` + weight + ` 14px/1.45 ` + Font + `;color:` + ink + `;white-space:pre-wrap;word-break:break-word;">` + Esc(body) + `</div>`)
	}
	return `<tr><td style="padding:16px 28px 0 28px;">` +
		`<div style="background:` + bg + `;border:1.5px solid ` + border + `;border-left:5px solid ` + accent + `;border-radius:8px;padding:12px 16px;">` +
		inner.String() + `</div></td></tr>`
}

// BlockActionPanel renders a clean ruled white ledger (no grey sub-card box)
// with crisp horizontal dividers, readable labels, bold values, and an optional button.
func BlockActionPanel(title string, rows []PanelRow, action *PanelAction, note string) string {
	rendered := make([]string, 0, len(rows))
	for i, row := range rows {
		border := `border-bottom:1px solid ` + LineSoft + `;`
		if i == len(rows)-1 {
			border = ``
		}
		valueStyle := `font:700 16px/1.4 ` + Font + `;color:` + Ink + `;`
		if row.Mono {
			valueStyle = `font:700 15px/1.4 ` + MonoFont + `;color:` + Ink + `;overflow-wrap:anywhere;`
		}
		rendered = append(rendered, `<tr>`+
			`<td style="padding:10px 12px 10px 0;`+border+`font:400 14.5px/1.4 `+Font+`;color:`+InkSecondary+`;vertical-align:top;white-space:nowrap;">`+Esc(row.Label)+`</td>`+
			`<td style="padding:10px 0 10px 0;`+border+`text-align:right;`+valueStyle+`vertical-align:top;">`+Esc(row.Value)+`</td>`+
			`</tr>`)
	}
	parts := make([]string, 0, 4)
	if strings.TrimSpace(title) != "" {
		parts = append(parts, `<div style="font:700 11.5px/1.3 `+Font+`;color:`+InkMuted+`;text-transform:uppercase;letter-spacing:0.07em;border-bottom:1.5px solid `+Line+`;padding:0 0 6px 0;">`+Esc(title)+`</div>`)
	}
	parts = append(parts, `<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="border-collapse:collapse;">`+strings.Join(rendered, "")+`</table>`)
	if note != "" {
		parts = append(parts, `<div style="font:400 12.5px/1.5 `+Font+`;color:`+InkMuted+`;padding:8px 0 0 0;">`+Esc(note)+`</div>`)
	}
	if action != nil && action.URL != "" {
		parts = append(parts, `<div style="padding:14px 0 0 0;">`+ActionButton(action.URL, action.Label)+`</div>`)
	}
	return `<tr><td style="padding:18px 28px 0 28px;">` + strings.Join(parts, "") + `</td></tr>`
}

// BlockStatusPill renders a crisp inline editorial status line above the heading
// (check or alert mark + semibold uppercase label, with no pastel pill box).
// Valid tones: "success", "warning", "urgent", "info".
func BlockStatusPill(label, tone string) string {
	if strings.TrimSpace(label) == "" {
		return ""
	}
	fg, mark := InkMuted, ""
	switch tone {
	case "success":
		fg, mark = SuccessInk, "✓ "
	case "warning":
		fg, mark = WarnInk, "! "
	case "urgent":
		fg, mark = UrgentBorder, "! "
	}
	return `<tr><td style="padding:20px 28px 0 28px;">` +
		`<div style="font:700 12.5px/1.3 ` + Font + `;color:` + fg + `;text-transform:uppercase;letter-spacing:0.05em;">` +
		mark + Esc(label) + `</div></td></tr>`
}

// BlockCodeCard renders a framed ivory Hero Access Pass with a 34px bold
// monospace code so 0/O and 1/l are unmistakable on any phone screen at night.
func BlockCodeCard(label, code, validity, warning string) string {
	var parts []string
	if label != "" {
		parts = append(parts, `<div style="font:700 12px/1.3 `+Font+`;color:`+InkSecondary+`;text-transform:uppercase;letter-spacing:0.08em;padding:0 0 4px 0;">`+Esc(label)+`</div>`)
	}
	parts = append(parts, `<div style="font:700 34px/1.15 `+MonoFont+`;color:`+Ink+`;letter-spacing:0.14em;padding:4px 0 6px 0;">`+Esc(code)+`</div>`)
	if validity != "" {
		parts = append(parts, `<div style="font:400 14px/1.45 `+Font+`;color:`+InkSecondary+`;padding:2px 0 0 0;">`+Esc(validity)+`</div>`)
	}
	if warning != "" {
		parts = append(parts, `<div style="margin:10px 0 0 0;padding:8px 12px;background:`+WarnBG+`;border:1px solid `+WarnBorder+`;border-left:4px solid `+WarnBorder+`;border-radius:6px;font:600 13px/1.4 `+Font+`;color:`+WarnInk+`;">`+Esc(warning)+`</div>`)
	}
	return `<tr><td style="padding:16px 28px 0 28px;">` +
		`<div style="background:` + LetterheadBG + `;border:2px solid ` + CodeBorder + `;border-left:6px solid ` + BrandAction + `;border-radius:10px;padding:16px 20px;">` +
		strings.Join(parts, "") + `</div></td></tr>`
}

// HostLinkFallback returns the localized button-fallback instruction in any
// host language (cs, en, vi).
func HostLinkFallback(lang string) string {
	switch NormaliseHostMailLanguage(lang) {
	case "cs":
		return "Nefunguje tlačítko? Otevřete:"
	case "vi":
		return "Nút không hoạt động? Mở:"
	default:
		return "Button not working? Open:"
	}
}

// GuestStatusPillLabel returns a short localized status pill for guest mail.
func GuestStatusPillLabel(lang, kind string) string {
	code := GuestLanguage(lang)
	switch kind {
	case "completed":
		switch code {
		case "cs":
			return "Registrace dokončena"
		case "de":
			return "Anmeldung abgeschlossen"
		case "es":
			return "Registro completado"
		case "fr":
			return "Enregistrement terminé"
		case "uk":
			return "Реєстрацію завершено"
		default:
			return "Check-in form completed"
		}
	case "checkin_today":
		switch code {
		case "cs":
			return "Dnes příjezd"
		case "de":
			return "Anreise heute"
		case "es":
			return "Llegada hoy"
		case "fr":
			return "Arrivée aujourd'hui"
		case "uk":
			return "Заїзд сьогодні"
		default:
			return "Arriving today"
		}
	case "door_code":
		switch code {
		case "cs":
			return "Přístupový kód"
		case "de":
			return "Zugangscode"
		case "es":
			return "Código de acceso"
		case "fr":
			return "Code d'accès"
		case "uk":
			return "Код доступу"
		default:
			return "Access code"
		}
	}
	return ""
}

// GuestCompactFooterLines renders a brief, non-redundant footer for modern
// RenderShell guest e-mails: stay context, host contact, and powered-by line.
func GuestCompactFooterLines(lang, propertyName string, host *Host) []any {
	code := GuestLanguage(lang)
	whyTmpl := map[string]string{
		"cs": "Odesláno k pobytu: %(property)s.",
		"de": "Gesendet für Ihren Aufenthalt in %(property)s.",
		"es": "Enviado para su estancia en %(property)s.",
		"fr": "Envoyé pour votre séjour à %(property)s.",
		"uk": "Надіслано для вашого проживання в %(property)s.",
		"en": "Sent for your stay at %(property)s.",
	}[code]
	lines := []any{strings.ReplaceAll(whyTmpl, "%(property)s", propertyName)}
	if host != nil {
		if host.Name != "" {
			lines = append(lines, GuestText(lang, "mail_guest_footer_host_label", nil)+": "+host.Name)
		}
		var contact []FooterLink
		if host.Email != "" {
			contact = append(contact, FooterLink{Label: host.Email, Href: "mailto:" + host.Email})
		}
		if host.Phone != "" {
			contact = append(contact, FooterLink{Label: FormatPhone(host.Phone), Href: "tel:" + strings.ReplaceAll(strings.ReplaceAll(host.Phone, " ", ""), "-", "")})
		}
		if len(contact) > 0 {
			lines = append(lines, contact)
		}
	}
	return append(lines, GuestPoweredByLine(lang))
}

// GuestPoweredByLine returns a subtle footer attribution for property-first guest e-mails.
func GuestPoweredByLine(lang string) string {
	switch GuestLanguage(lang) {
	case "cs":
		return "Online registraci zajišťuje UbyHost."
	case "de":
		return "Online-Anmeldung bereitgestellt von UbyHost."
	case "es":
		return "Registro en línea gestionado por UbyHost."
	case "fr":
		return "Enregistrement en ligne assuré par UbyHost."
	case "uk":
		return "Онлайн-реєстрацію забезпечує UbyHost."
	default:
		return "Online guest registration powered by UbyHost."
	}
}

var shortMonthsEN = [...]string{"", "Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}
var shortMonthsES = [...]string{"", "ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"}
var shortMonthsFR = [...]string{"", "janv.", "févr.", "mars", "avr.", "mai", "juin", "juil.", "août", "sept.", "oct.", "nov.", "déc."}

// FormatDateLocale formats an ISO YYYY-MM-DD date naturally for lang.
func FormatDateLocale(lang, value string) string {
	d, ok := validation.ParseISODate(value)
	if !ok {
		return value
	}
	switch NormaliseHTMLTag(lang) {
	case "cs":
		return fmt.Sprintf("%d. %d. %d", d.Day(), int(d.Month()), d.Year())
	case "de", "uk":
		return d.Format("02.01.2006")
	case "vi":
		return d.Format("02/01/2006")
	case "es":
		return fmt.Sprintf("%d %s %d", d.Day(), shortMonthsES[d.Month()], d.Year())
	case "fr":
		return fmt.Sprintf("%d %s %d", d.Day(), shortMonthsFR[d.Month()], d.Year())
	default:
		return fmt.Sprintf("%d %s %d", d.Day(), shortMonthsEN[d.Month()], d.Year())
	}
}

// FormatDateRangeLocale formats a stay date range naturally for lang (using an en-dash).
func FormatDateRangeLocale(lang, from, to string) string {
	start, end := FormatDateLocale(lang, from), FormatDateLocale(lang, to)
	if start != "" && end != "" {
		return start + " – " + end
	}
	return start + end
}
