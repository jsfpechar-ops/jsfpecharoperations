package mailnotify

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/validation"
)

// RenderShellParams builds the unified HTML shell used by all active guest and
// host e-mails. When PropertyHeader is non-empty, the card opens with a clean
// property-first header (for guests); otherwise it renders the UbyHost logo
// header (for hosts and operators).
type RenderShellParams struct {
	PublicBaseURL  string
	Lang           string
	Title          string
	Preheader      string
	PropertyHeader string
	Blocks         []string
	FooterLines    []any
	FallbackURL    string
	FallbackLabel  string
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

// RenderShell builds the shared light-mode, mobile-friendly HTML e-mail shell.
func RenderShell(p RenderShellParams) string {
	var footer strings.Builder
	for i, line := range p.FooterLines {
		if i > 0 {
			footer.WriteString(`<div style="padding:3px 0 0 0;">` + footerLineHTML(line) + `</div>`)
		} else {
			footer.WriteString(`<div>` + footerLineHTML(line) + `</div>`)
		}
	}
	if strings.TrimSpace(p.FallbackURL) != "" {
		lbl := strings.TrimSpace(p.FallbackLabel)
		if lbl == "" {
			lbl = HostLinkFallback(p.Lang)
		}
		footer.WriteString(`<div style="padding:10px 0 0 0;font:400 11px/1.5 ` + Font + `;color:` + InkMuted + `;word-break:break-all;">` +
			Esc(lbl) + ` <a href="` + Esc(p.FallbackURL) + `" style="color:` + InkMuted + `;text-decoration:underline;">` + Esc(p.FallbackURL) + `</a></div>`)
	}
	preheaderHTML := ""
	if p.Preheader != "" {
		preheaderHTML = `<div style="display:none;font-size:1px;line-height:1px;max-height:0;` +
			`max-width:0;opacity:0;overflow:hidden;mso-hide:all;">` + Esc(p.Preheader) + preheaderSpacer + `</div>`
	}

	var headerRow string
	if prop := strings.TrimSpace(p.PropertyHeader); prop != "" {
		headerRow = `<tr><td style="padding:22px 24px 16px 24px;border-bottom:1px solid ` + Line + `;">` +
			`<div style="font:600 15px/1.3 ` + Font + `;color:` + Ink + `;letter-spacing:-0.01em;">` + Esc(prop) + `</div>` +
			`</td></tr>`
	} else {
		logo := strings.TrimRight(p.PublicBaseURL, "/") + LogoPath
		width := strconv.Itoa(LogoWidth)
		headerRow = `<tr><td style="padding:28px 24px 0 24px;">` +
			`<img src="` + Esc(logo) + `" width="` + width + `" alt="UbyHost" ` +
			`style="display:block;border:0;outline:none;text-decoration:none;width:` + width + `px;max-width:100%;height:auto;` +
			`font:700 18px/1.2 ` + Font + `;color:` + Ink + `;">` +
			`</td></tr>`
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
<tr><td align="center" style="padding:24px 12px;">
<table role="presentation" width="600" cellpadding="0" cellspacing="0" border="0" style="width:100%;max-width:600px;background:` + Surface + `;border:1px solid ` + Line + `;border-radius:14px;border-collapse:separate;">
` + headerRow + `
` + strings.Join(p.Blocks, "") + `
<tr><td style="padding:20px 24px 22px 24px;">
<div style="border-top:1px solid ` + Line + `;padding:14px 0 0 0;font:400 12px/1.5 ` + Font + `;color:` + InkMuted + `;">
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
	return `<table role="presentation" cellpadding="0" cellspacing="0" border="0" style="border-collapse:separate;margin:0 0 8px 0;">` +
		`<tr><td style="background:` + BrandAction + `;border-radius:8px;mso-padding-alt:14px 24px;">` +
		`<a href="` + Esc(url) + `" style="display:inline-block;padding:14px 24px;border-radius:8px;` +
		`background:` + BrandAction + `;font:600 16px/20px ` + Font + `;color:` + Surface + `;text-decoration:none;">` +
		Esc(label) + `</a></td></tr></table>`
}

// BlockActionButton wraps ActionButton in a padded table row.
func BlockActionButton(url, label string) string {
	return `<tr><td style="padding:18px 24px 0 24px;">` + ActionButton(url, label) + `</td></tr>`
}

// BlockFinePrint renders compact, low-emphasis 12px muted helper text directly
// beneath a CTA or at the end of the body without turning the email into a wall of text.
func BlockFinePrint(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return `<tr><td style="padding:8px 24px 0 24px;"><p style="margin:0;font:400 12px/1.5 ` +
		Font + `;color:` + InkMuted + `;">` + Esc(text) + `</p></td></tr>`
}

// BlockActionPanel is BlockPanel with a full-area clickable ActionButton.
func BlockActionPanel(title string, rows []PanelRow, action *PanelAction, note string) string {
	rendered := make([]string, 0, len(rows))
	for _, row := range rows {
		valueStyle := `font:600 15px/1.5 ` + Font + `;color:` + Ink + `;`
		if row.Mono {
			valueStyle = `font:400 14px/1.5 ` + MonoFont + `;color:` + Ink + `;word-break:break-all;`
		}
		rendered = append(rendered, `<tr>`+
			`<td style="padding:0 12px 8px 0;font:400 13px/1.5 `+Font+`;color:`+InkMuted+`;vertical-align:top;white-space:nowrap;">`+Esc(row.Label)+`</td>`+
			`<td style="padding:0 0 8px 0;text-align:right;`+valueStyle+`vertical-align:top;">`+Esc(row.Value)+`</td>`+
			`</tr>`)
	}
	parts := make([]string, 0, 4)
	if strings.TrimSpace(title) != "" {
		parts = append(parts, `<div style="font:600 15px/1.4 `+Font+`;color:`+Ink+`;padding:0 0 10px 0;">`+Esc(title)+`</div>`)
	}
	parts = append(parts, `<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="border-collapse:collapse;">`+strings.Join(rendered, "")+`</table>`)
	if note != "" {
		parts = append(parts, `<div style="font:400 13px/1.6 `+Font+`;color:`+InkMuted+`;padding:8px 0 0 0;">`+Esc(note)+`</div>`)
	}
	if action != nil && action.URL != "" {
		parts = append(parts, `<div style="padding:14px 0 0 0;">`+ActionButton(action.URL, action.Label)+`</div>`)
	}
	return `<tr><td style="padding:20px 24px 0 24px;">` +
		`<div style="background:` + Canvas + `;border:1px solid ` + Line + `;border-radius:12px;padding:18px 20px;">` +
		strings.Join(parts, "") + `</div></td></tr>`
}

// BlockStatusPill renders a compact semantic pill above the main heading.
// Valid tones: "success", "warning", "urgent", "info".
func BlockStatusPill(label, tone string) string {
	if strings.TrimSpace(label) == "" {
		return ""
	}
	bg, fg, border := "#f1f1ee", InkSecondary, "#dcdcd7"
	switch tone {
	case "success":
		bg, fg, border = "#ebf5ee", "#1f6b3a", "#c5e4cf"
	case "warning":
		bg, fg, border = "#fdf4e3", "#8a5400", "#f2d9a6"
	case "urgent":
		bg, fg, border = BrandSoft, BrandInk, "#ecc4bf"
	}
	return `<tr><td style="padding:20px 24px 0 24px;">` +
		`<span style="display:inline-block;background:` + bg + `;color:` + fg + `;border:1px solid ` + border + `;` +
		`border-radius:999px;padding:4px 12px;font:600 12px/1.4 ` + Font + `;letter-spacing:0.01em;">` +
		Esc(label) + `</span></td></tr>`
}

// BlockCodeCard renders a high-contrast, scannable door or entry PIN card.
// Code is shown in 28px bold monospace with wide tracking so 0/O and 1/l are
// unmistakable on a phone screen at night.
func BlockCodeCard(label, code, validity, warning string) string {
	var parts []string
	if label != "" {
		parts = append(parts, `<div style="font:600 12px/1.4 `+Font+`;color:`+InkMuted+`;text-transform:uppercase;letter-spacing:0.06em;padding:0 0 6px 0;">`+Esc(label)+`</div>`)
	}
	parts = append(parts, `<div style="font:700 28px/1.2 `+MonoFont+`;color:`+Ink+`;letter-spacing:0.14em;padding:4px 0 6px 0;">`+Esc(code)+`</div>`)
	if validity != "" {
		parts = append(parts, `<div style="font:400 14px/1.5 `+Font+`;color:`+InkSecondary+`;padding:4px 0 0 0;">`+Esc(validity)+`</div>`)
	}
	if warning != "" {
		parts = append(parts, `<div style="font:400 13px/1.5 `+Font+`;color:`+BrandInk+`;padding:6px 0 0 0;">`+Esc(warning)+`</div>`)
	}
	return `<tr><td style="padding:16px 24px 0 24px;">` +
		`<div style="background:` + Canvas + `;border:1px solid ` + Line + `;border-radius:12px;padding:18px 20px;">` +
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
			contact = append(contact, FooterLink{Label: host.Phone, Href: "tel:" + strings.ReplaceAll(host.Phone, " ", "")})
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
