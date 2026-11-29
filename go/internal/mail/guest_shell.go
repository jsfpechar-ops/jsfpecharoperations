package mail

import (
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
)

// toNotifyFooter converts mail's guest footer lines into mailnotify's footer representation.
func toNotifyFooter(lines []any) []any {
	out := make([]any, 0, len(lines))
	for _, line := range lines {
		switch v := line.(type) {
		case []GuestFooterLink:
			links := make([]mailnotify.FooterLink, len(v))
			for i, l := range v {
				links[i] = mailnotify.FooterLink{Label: l.Label, Href: l.Href}
			}
			out = append(out, links)
		default:
			out = append(out, line)
		}
	}
	return out
}

// guestShell delegates to the unified mailnotify.RenderShell with a property-first header.
func guestShell(publicBaseURL, lang, pageTitle, preheader string, blocks []string, footerLines []any) string {
	return mailnotify.RenderShell(mailnotify.RenderShellParams{
		PublicBaseURL:  publicBaseURL,
		Lang:           GuestLanguage(lang),
		Title:          pageTitle,
		Preheader:      preheader,
		PropertyHeader: pageTitle,
		Blocks:         blocks,
		FooterLines:    toNotifyFooter(footerLines),
	})
}

type invoicePanelRow struct {
	label, value string
}

// blockInvoicePanel delegates to mailnotify.BlockActionPanel for full-area clickable buttons.
func blockInvoicePanel(title string, rows []invoicePanelRow, actionURL, actionLabel string) string {
	pRows := make([]mailnotify.PanelRow, len(rows))
	for i, r := range rows {
		pRows[i] = mailnotify.PanelRow{Label: r.label, Value: r.value}
	}
	var act *mailnotify.PanelAction
	if actionURL != "" {
		act = &mailnotify.PanelAction{URL: actionURL, Label: actionLabel}
	}
	return mailnotify.BlockActionPanel(title, pRows, act, "")
}
