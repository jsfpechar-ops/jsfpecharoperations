package mailnotify

import (
	"fmt"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/apartmententrycode"
)

// GuestGuide is the resolved guide links shown in guest mail (UbyHost and/or external).
type GuestGuide struct {
	StayURL      string
	GuideURL     string // internal guide page, empty when not live
	QRGuideURL   string // public /g/{guide_token} for guests before stay claim
	ExternalURL  string
	ExternalHost string
	GuideLive    bool
}

// CompletionGuide is the completion receipt's guide block (same shape as GuestGuide).
type CompletionGuide = GuestGuide

// GuideBlockStyle chooses how prominent the guide block is relative to another CTA.
type GuideBlockStyle int

const (
	// GuideBlockPrimary: heading, intro, terracotta button (completion, door code, stay ready).
	GuideBlockPrimary GuideBlockStyle = iota
	// GuideBlockSecondary: bordered callout under the main registration button.
	GuideBlockSecondary
)

// GuestGuideVisible reports whether a guide section should be rendered.
func GuestGuideVisible(g *GuestGuide) bool {
	if g == nil {
		return false
	}
	return g.GuideURL != "" || g.ExternalURL != "" || g.QRGuideURL != ""
}

// ResolveGuestGuide builds absolute guide URLs from apartment fields (no database).
func ResolveGuestGuide(publicBase, permalinkToken string, reservationID int64, guideExternalRaw, guideToken string, guideLive bool) *GuestGuide {
	extURL, extHost := apartmententrycode.ExternalGuideHost(guideExternalRaw)
	if !guideLive && extURL == "" {
		return nil
	}
	base := strings.TrimRight(publicBase, "/")
	g := &GuestGuide{ExternalURL: extURL, ExternalHost: extHost, GuideLive: guideLive}
	if guideLive {
		if qt := strings.TrimSpace(guideToken); qt != "" {
			g.QRGuideURL = fmt.Sprintf("%s/g/%s", base, qt)
		}
	}
	token := strings.TrimSpace(permalinkToken)
	if token != "" && reservationID != 0 {
		g.StayURL = fmt.Sprintf("%s/l/%s/%d", base, token, reservationID)
		if guideLive {
			g.GuideURL = g.StayURL + "/guide"
		}
	}
	if g.GuideURL == "" && g.ExternalURL == "" && g.QRGuideURL == "" {
		return nil
	}
	return g
}

// GuideBlocksResult is HTML blocks plus plain-text lines for one guide section.
type GuideBlocksResult struct {
	Blocks []string
	Lines  []string
}

func guidePrimaryTarget(g *GuestGuide, beforeClaim bool) (url, labelKey string, args Args) {
	if beforeClaim {
		if g.QRGuideURL != "" && g.GuideLive {
			return g.QRGuideURL, "mail_guest_guide_action", nil
		}
		if g.ExternalURL != "" {
			return g.ExternalURL, "mail_guest_guide_action_host", Args{"domain": g.ExternalHost}
		}
	}
	if g.GuideURL != "" {
		return g.GuideURL, "mail_guest_guide_action", nil
	}
	return g.ExternalURL, "mail_guest_guide_action_host", Args{"domain": g.ExternalHost}
}

// GuestGuideBlocks renders the "Your guide" section for guest email shells.
// beforeClaim selects the public QR guide when the guest has not yet opened the stay link.
func GuestGuideBlocks(lang string, g *GuestGuide, style GuideBlockStyle, beforeClaim bool) GuideBlocksResult {
	if !GuestGuideVisible(g) {
		return GuideBlocksResult{}
	}
	title := GuestText(lang, "mail_guest_guide_title", nil)
	intro := GuestText(lang, "mail_guest_guide_intro", nil)
	primaryURL, labelKey, labelArgs := guidePrimaryTarget(g, beforeClaim)
	primaryLabel := GuestText(lang, labelKey, labelArgs)

	var blocks []string
	switch style {
	case GuideBlockSecondary:
		blocks = []string{BlockGuideCallout(title, intro, primaryURL, primaryLabel)}
	default:
		blocks = []string{
			BlockHeading(title),
			BlockParagraph(intro, false),
			BlockActionButton(primaryURL, primaryLabel),
		}
	}
	lines := []string{"", title, intro, primaryLabel + ": " + primaryURL}

	if g.ExternalURL != "" && primaryURL != g.ExternalURL {
		extra := GuestText(lang, "mail_guest_guide_host_extra", Args{"domain": g.ExternalHost})
		blocks = append(blocks, BlockQuietLink(g.ExternalURL, extra))
		lines = append(lines, extra+": "+g.ExternalURL)
	}
	return GuideBlocksResult{Blocks: blocks, Lines: lines}
}

// outlinedButton is a high-contrast secondary CTA: white fill, terracotta border and label.
func outlinedButton(url, label string) string {
	return `<table role="presentation" cellpadding="0" cellspacing="0" border="0" ` +
		`style="border-collapse:separate;margin:0;">` +
		`<tr><td style="background:` + Surface + `;border:2px solid ` + BrandAction + `;border-radius:10px;` +
		`mso-padding-alt:11px 20px;">` +
		`<a href="` + Esc(url) + `" style="display:inline-block;padding:11px 20px;border-radius:8px;` +
		`font:700 14.5px/18px ` + Font + `;color:` + BrandAction + `;text-decoration:none;">` +
		Esc(label) + `</a>` +
		`</td></tr></table>`
}

// BlockGuideCallout is a compact warm-stationery highlight box with an outlined guide button (secondary CTA).
func BlockGuideCallout(title, intro, url, label string) string {
	return `<tr><td style="padding:18px 28px 0 28px;">` +
		`<div style="background:` + LetterheadBG + `;border:1.5px solid ` + Line + `;border-radius:10px;padding:16px 18px;">` +
		`<div style="font:700 15px/1.35 ` + Font + `;color:` + Ink + `;margin:0 0 4px 0;">` + Esc(title) + `</div>` +
		`<div style="font:400 14px/1.45 ` + Font + `;color:` + InkSecondary + `;margin:0 0 12px 0;">` + Esc(intro) + `</div>` +
		outlinedButton(url, label) +
		`</div></td></tr>`
}
