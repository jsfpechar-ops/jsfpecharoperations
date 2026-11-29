package stayfeemail

// Port of App/app/mail_notify.py build_stay_fee_report and
// build_stay_fee_blocked (the two host mails of the daily stay_fee_mail job)
// and App/app/stay_fee_auto.py period_label. Follows the host's language
// (cs, en, vi) and renders through the unified mailnotify.RenderShell.

import (
	_ "embed"
	"strconv"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
)

//go:embed i18n.json
var stayFeeJSON []byte

var stayFeeStrings = hostweb.Load(stayFeeJSON)

const (
	stayFeeQRContentID  = "stayfeeqr" // mail.QR_CONTENT_ID
	stayFeeTurnOffPath  = "/settings/account#settings-stay-fee-emails"
	stayFeeQRImgPadding = `<tr><td style="padding:12px 24px 0 24px;">`
)

// StayFeeReport is the input of BuildStayFeeReport, as queue_stay_fee_report
// computes it. Amount is stay_fee.format_czk(TotalCZK) ("1 234 Kč"), Period is
// PeriodLabel, ReportURL the absolute report link.
type StayFeeReport struct {
	PropertyName string
	Period       string
	Amount       string
	TotalCZK     int
	Authority    string
	Databox      string
	Account      string
	VS           string
	HasQR        bool
	ReportURL    string
}

// stayFeeLang is host_i18n.normalise_language (cs, en, vi).
func stayFeeLang(lang string) string {
	switch code := normaliseLanguage(lang); code {
	case "cs", "vi":
		return code
	}
	return "en"
}

// stayFeeT is mail_notify._text: pairs are name, value, name, value.
func stayFeeT(lang, key string, pairs ...string) string {
	if len(pairs) == 0 {
		return stayFeeStrings.T(lang, key, nil)
	}
	params := make(map[string]any, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		params[pairs[i]] = pairs[i+1]
	}
	return stayFeeStrings.T(lang, key, params)
}

// PeriodLabel is stay_fee_auto.period_label: "Q2 2026" for a quarterly
// cadence, else "<month name> <year>", in the host's language.
func PeriodLabel(lang, cadence string, year, month int) string {
	lang = stayFeeLang(lang)
	if cadence == "quarterly" {
		return stayFeeStrings.T(lang, "stay_fees.quarter", map[string]any{
			"n": (month-1)/3 + 1, "year": year,
		})
	}
	return stayFeeStrings.T(lang, "month."+strconv.Itoa(month), nil) + " " + strconv.Itoa(year)
}

func stayFeeFooterLines(footer, turnOff, turnOffURL string) []any {
	return []any{
		"UbyHost",
		footer,
		[]mailnotify.FooterLink{{Label: turnOff, Href: turnOffURL}},
	}
}

func stayFeeBlockedPill(lang string) string {
	switch lang {
	case "cs":
		return "Vyžaduje úpravu"
	case "vi":
		return "Cần xử lý"
	default:
		return "Action needed"
	}
}

// BuildStayFeeReport is build_stay_fee_report: the finished report mail (PDF
// attached and QR inline by the sender, not here). appBaseURL carries the
// "turn off" link and publicBaseURL the logo.
func BuildStayFeeReport(appBaseURL, publicBaseURL, lang string, r StayFeeReport) Content {
	lang = stayFeeLang(lang)
	zero := r.TotalCZK == 0
	var subject string
	if zero {
		subject = stayFeeT(lang, "mail.stay_fee.subject_zero", "period", r.Period, "property", r.PropertyName)
	} else {
		subject = stayFeeT(lang, "mail.stay_fee.subject", "period", r.Period, "amount", r.Amount, "property", r.PropertyName)
	}
	intro := stayFeeT(lang, "mail.stay_fee.intro", "period", r.Period, "property", r.PropertyName)
	var stepSend string
	if r.Databox != "" {
		stepSend = stayFeeT(lang, "mail.stay_fee.step_send", "authority", r.Authority, "databox", r.Databox)
	} else {
		stepSend = stayFeeT(lang, "mail.stay_fee.step_send_plain", "authority", r.Authority)
	}
	var stepPay string
	switch {
	case zero:
		stepPay = stayFeeT(lang, "mail.stay_fee.zero")
	case r.HasQR:
		stepPay = stayFeeT(lang, "mail.stay_fee.step_pay", "amount", r.Amount, "account", r.Account, "vs", r.VS)
	default:
		stepPay = stayFeeT(lang, "mail.stay_fee.step_pay_plain", "amount", r.Amount, "vs", r.VS)
	}
	qrAlt := stayFeeT(lang, "mail.stay_fee.qr_alt")
	fix := stayFeeT(lang, "mail.stay_fee.fix")
	openLabel := stayFeeT(lang, "mail.stay_fee.open")
	footer := stayFeeT(lang, "mail.stay_fee.footer")
	turnOff := stayFeeT(lang, "mail.stay_fee.turn_off")
	turnOffURL := appBaseURL + stayFeeTurnOffPath
	showQR := r.HasQR && !zero

	lines := []string{intro, "", stepSend, stepPay}
	if showQR {
		lines = append(lines, qrAlt)
	}
	lines = append(lines, "", fix, r.ReportURL, "", "--", "UbyHost", footer, turnOff+": "+turnOffURL)

	blocks := []string{
		mailnotify.BlockHeading(subject),
		mailnotify.BlockParagraph(intro, false),
		mailnotify.BlockParagraph(stepSend, false),
		mailnotify.BlockParagraph(stepPay, false),
	}
	if showQR {
		blocks = append(blocks, stayFeeQRImgPadding+
			`<img src="cid:`+stayFeeQRContentID+`" width="200" height="200" alt="`+esc(qrAlt)+`" `+
			`style="display:block;border:0;width:200px;height:200px;"></td></tr>`)
	}
	blocks = append(blocks, mailnotify.BlockParagraph(fix, true), mailnotify.BlockActionButton(r.ReportURL, openLabel))
	return Content{
		Subject: subject,
		Text:    strings.Join(lines, "\n"),
		HTML: mailnotify.RenderShell(mailnotify.RenderShellParams{
			PublicBaseURL: publicBaseURL,
			Lang:          lang,
			Title:         r.PropertyName,
			Preheader:     intro,
			Blocks:        blocks,
			FooterLines:   stayFeeFooterLines(footer, turnOff, turnOffURL),
		}),
	}
}

// BuildStayFeeBlocked is build_stay_fee_blocked: the "what to fix" mail. issues
// are catalog keys (stay_fee.report_issues plus stay_fees.issue.unsigned).
func BuildStayFeeBlocked(appBaseURL, publicBaseURL, lang, propertyName, period string, issues []string, reportURL string) Content {
	lang = stayFeeLang(lang)
	subject := stayFeeT(lang, "mail.stay_fee_blocked.subject", "period", period, "property", propertyName)
	intro := stayFeeT(lang, "mail.stay_fee_blocked.intro", "period", period, "property", propertyName)
	items := make([]string, 0, len(issues))
	for _, key := range issues {
		items = append(items, stayFeeT(lang, key))
	}
	after := stayFeeT(lang, "mail.stay_fee_blocked.after")
	openLabel := stayFeeT(lang, "mail.stay_fee.open")
	footer := stayFeeT(lang, "mail.stay_fee.footer")
	turnOff := stayFeeT(lang, "mail.stay_fee.turn_off")
	turnOffURL := appBaseURL + stayFeeTurnOffPath

	lines := []string{intro, ""}
	for _, item := range items {
		lines = append(lines, "- "+item)
	}
	lines = append(lines, "", after, reportURL, "", "--", "UbyHost", footer, turnOff+": "+turnOffURL)

	blocks := []string{
		mailnotify.BlockStatusPill(stayFeeBlockedPill(lang), "warning"),
		mailnotify.BlockHeading(subject),
		mailnotify.BlockParagraph(intro, false),
	}
	for _, item := range items {
		blocks = append(blocks, mailnotify.BlockParagraph("• "+item, false))
	}
	blocks = append(blocks, mailnotify.BlockParagraph(after, true), mailnotify.BlockActionButton(reportURL, openLabel))
	return Content{
		Subject: subject,
		Text:    strings.Join(lines, "\n"),
		HTML: mailnotify.RenderShell(mailnotify.RenderShellParams{
			PublicBaseURL: publicBaseURL,
			Lang:          lang,
			Title:         propertyName,
			Preheader:     intro,
			Blocks:        blocks,
			FooterLines:   stayFeeFooterLines(footer, turnOff, turnOffURL),
		}),
	}
}
