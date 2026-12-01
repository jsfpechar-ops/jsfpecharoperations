package lifecyclemail

import (
	"regexp"
	"strings"
)

const (
	legacyFontStack      = "-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,'Helvetica Neue',Arial,sans-serif"
	legacyColCanvas      = "#f7f7f5"
	legacyColSurface     = "#ffffff"
	legacyColInk         = "#20201e"
	legacyColInkSec      = "#50504c"
	legacyColInkMuted    = "#73736e"
	legacyColLine        = "#e4e4e1"
	legacyColBrandAction = "#ad4942"
	legacyLogoPath       = "/static/ubyhost-logo.jpg"
	legacyLogoWidth      = "180"
)

var (
	legacyPreheaderSpacer = strings.Repeat("\u2007\ufeff\u034f", 40)
	legacyFooterSlotRe    = regexp.MustCompile(`%\(([a-z0-9_]+)\)s`)
)

func legacyEsc(s string) string {
	return strings.NewReplacer(
		"&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#x27;",
	).Replace(s)
}

type legacyLink struct{ label, href string }

type legacyFooterSentence struct {
	text  string
	links map[string]legacyLink
}

func (f legacyFooterSentence) plain() string {
	return legacyFooterSlotRe.ReplaceAllStringFunc(f.text, func(m string) string {
		lk, ok := f.links[m[2:len(m)-2]]
		if !ok {
			return m
		}
		if lk.label != "" {
			return lk.label + " (" + lk.href + ")"
		}
		return lk.href
	})
}

func (f legacyFooterSentence) html() string {
	var b strings.Builder
	pos := 0
	for _, idx := range legacyFooterSlotRe.FindAllStringSubmatchIndex(f.text, -1) {
		b.WriteString(legacyEsc(f.text[pos:idx[0]]))
		key := f.text[idx[2]:idx[3]]
		if lk, ok := f.links[key]; ok {
			label := lk.label
			if label == "" {
				label = lk.href
			}
			b.WriteString(`<a href="` + legacyEsc(lk.href) + `" style="color:` + legacyColInkSec + `;text-decoration:underline;">` + legacyEsc(label) + `</a>`)
		} else {
			b.WriteString(legacyEsc(f.text[idx[0]:idx[1]]))
		}
		pos = idx[1]
	}
	b.WriteString(legacyEsc(f.text[pos:]))
	return b.String()
}

func legacyBlockHeading(text string) string {
	return `<tr><td style="padding:20px 24px 0 24px;"><h1 style="margin:0;font:600 22px/1.3 ` +
		legacyFontStack + `;color:` + legacyColInk + `;">` + legacyEsc(text) + `</h1></td></tr>`
}

func legacyBlockParagraph(text string, muted bool) string {
	colour, size := legacyColInkSec, "16"
	if muted {
		colour, size = legacyColInkMuted, "14"
	}
	return `<tr><td style="padding:12px 24px 0 24px;"><p style="margin:0;font:400 ` + size +
		`px/1.6 ` + legacyFontStack + `;color:` + colour + `;">` + legacyEsc(text) + `</p></td></tr>`
}

func legacyBlockButton(url, label string) string {
	return `<tr><td style="padding:8px 24px 0 24px;">` +
		`<table role="presentation" cellpadding="0" cellspacing="0" border="0" ` +
		`style="border-collapse:separate;margin:0 0 8px 0;">` +
		`<tr><td style="background:` + legacyColBrandAction + `;border-radius:8px;padding:14px 24px;">` +
		`<a href="` + legacyEsc(url) + `" style="display:block;padding:0;font:600 16px/20px ` + legacyFontStack +
		`;color:` + legacyColSurface + `;text-decoration:none;">` + legacyEsc(label) + `</a>` +
		`</td></tr></table></td></tr>`
}

func legacyShell(publicBaseURL, lang, title, preheader string, blocks []string, footerHTML string) string {
	preheaderHTML := ""
	if preheader != "" {
		preheaderHTML = `<div style="display:none;font-size:1px;line-height:1px;max-height:0;` +
			`max-width:0;opacity:0;overflow:hidden;mso-hide:all;">` + legacyEsc(preheader) + legacyPreheaderSpacer + `</div>`
	}
	logoURL := publicBaseURL + legacyLogoPath
	return `<!doctype html>
<html lang="` + legacyEsc(lang) + `">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="color-scheme" content="light only">
<title>` + legacyEsc(title) + `</title>
</head>
<body style="margin:0;padding:0;background:` + legacyColCanvas + `;">
` + preheaderHTML + `
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="background:` + legacyColCanvas + `;border-collapse:collapse;">
<tr><td align="center" style="padding:28px 12px;">
<table role="presentation" width="600" cellpadding="0" cellspacing="0" border="0" style="width:100%;max-width:600px;background:` + legacyColSurface + `;border:1px solid ` + legacyColLine + `;border-radius:14px;border-collapse:separate;">
<tr><td style="padding:28px 24px 0 24px;">
<img src="` + legacyEsc(logoURL) + `" width="` + legacyLogoWidth + `" alt="UbyHost" style="display:block;border:0;outline:none;text-decoration:none;width:` + legacyLogoWidth + `px;max-width:100%;height:auto;">
</td></tr>
` + strings.Join(blocks, "") + `
<tr><td style="padding:28px 24px 28px 24px;">
<div style="border-top:1px solid ` + legacyColLine + `;padding:16px 0 0 0;font:400 13px/1.6 ` + legacyFontStack + `;color:` + legacyColInkMuted + `;">
` + footerHTML + `
</div>
</td></tr>
</table>
</td></tr>
</table>
</body>
</html>
`
}
