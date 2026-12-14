package mailnotify

import (
	"strings"
)

// ClaimInput is the localized content for a claim link sent to a guest.
type ClaimInput struct {
	Lang, PropertyName, Dates, Link string
	Resend, StayComplete            bool
	Host                            *Host
	Guide                           *GuestGuide
}

// BuildClaim is the Go port of mail_notify.build_claim_link.
func BuildClaim(publicBaseURL string, in ClaimInput) Content {
	lang := GuestLanguage(in.Lang)
	resendKey := ""
	if in.Resend {
		resendKey = "_resend"
	}
	subject := claimText(lang, "mail_claim"+resendKey+"_subject", Args{"property": in.PropertyName})
	introKey := "mail_claim_intro"
	if in.StayComplete {
		introKey = "mail_claim_intro_done"
	}
	intro := claimText(lang, introKey, Args{"dates": in.Dates})
	action := claimText(lang, "mail_claim_action", nil)
	finePrint := claimText(lang, "mail_claim_fine_print"+resendKey, nil)
	fallback := claimText(lang, "mail_link_fallback", nil)
	preheader := claimText(lang, "mail_claim"+resendKey+"_preheader", nil)
	heading := claimText(lang, "mail_claim"+resendKey+"_heading", nil)
	footer := GuestCompactFooterLines(lang, in.PropertyName, in.Host)

	textLines := []string{in.PropertyName + " (" + in.Dates + ")", intro, "", action + ": " + in.Link, "", finePrint}
	blocks := []string{
		BlockHeading(heading),
		BlockParagraph(intro, false),
		BlockActionButton(in.Link, action),
		BlockFinePrint(finePrint),
	}

	guideStyle := GuideBlockSecondary
	if in.StayComplete {
		guideStyle = GuideBlockPrimary
	}
	if sec := GuestGuideBlocks(lang, in.Guide, guideStyle, !in.StayComplete); len(sec.Blocks) > 0 {
		blocks = append(blocks, sec.Blocks...)
		textLines = append(textLines, sec.Lines...)
	}
	textLines = append(textLines, "", "--")
	textLines = append(textLines, FooterText(footer)...)

	return Content{Subject: subject, Text: strings.Join(textLines, "\n"), HTML: RenderShell(RenderShellParams{
		PublicBaseURL:  strings.TrimRight(publicBaseURL, "/"),
		Lang:           lang,
		Title:          in.PropertyName,
		Preheader:      preheader,
		PropertyHeader: in.PropertyName,
		StayDates:      in.Dates,
		Host:           in.Host,
		Blocks:         blocks,
		FooterLines:    footer,
		FallbackURL:    in.Link,
		FallbackLabel:  fallback,
	})}
}
