package mail

import (
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
)

type billingTrialCopy struct {
	pillEnding string
	pillToday  string
	subject0   string
	subject3   string
	subject7   string
	body       string
	action     string
}

var billingTrialByLang = map[string]billingTrialCopy{
	"cs": {
		pillEnding: "Zkušební doba brzy končí",
		pillToday:  "Zkušební doba dnes končí",
		subject0:   "Zkušební doba UbyHost dnes končí",
		subject3:   "Zkušební doba UbyHost končí za 3 dny",
		subject7:   "Zkušební doba UbyHost končí za 7 dní",
		body:       "Zkušební doba UbyHost končí %(date)s. Když si do té doby vyberete plán, vše poběží dál bez přerušení. Bez plánu půjde účet jen prohlížet; hosty, kteří už vyplnili údaje, ale cizinecké policii ohlásíme dál.",
		action:     "Vybrat plán",
	},
	"en": {
		pillEnding: "Trial ending soon",
		pillToday:  "Trial ends today",
		subject0:   "Your UbyHost trial ends today",
		subject3:   "Your UbyHost trial ends in 3 days",
		subject7:   "Your UbyHost trial ends in 7 days",
		body:       "Your UbyHost trial ends on %(date)s. Choose a plan before then to keep everything running without interruption. Without a plan, your account becomes read-only; guests who already submitted their details will still be reported to the police.",
		action:     "Choose a plan",
	},
	"vi": {
		pillEnding: "Sắp hết thời gian dùng thử",
		pillToday:  "Dùng thử kết thúc hôm nay",
		subject0:   "Thời gian dùng thử UbyHost kết thúc hôm nay",
		subject3:   "Thời gian dùng thử UbyHost còn 3 ngày",
		subject7:   "Thời gian dùng thử UbyHost còn 7 ngày",
		body:       "Thời gian dùng thử UbyHost sẽ kết thúc vào %(date)s. Hãy chọn một gói trước ngày này để mọi thứ tiếp tục hoạt động liên tục. Nếu chưa chọn gói, tài khoản sẽ chuyển sang chế độ chỉ đọc; khách đã gửi phiếu vẫn tiếp tục được khai báo công an.",
		action:     "Chọn gói dịch vụ",
	},
}

// BuildBillingTrial builds the trial-ending reminder in Czech (kept for
// backwards compatibility with existing callers/tests).
func BuildBillingTrial(appBaseURL, publicBaseURL, supportEmail string, daysLeft int, ends string) Content {
	return BuildBillingTrialLang(appBaseURL, publicBaseURL, supportEmail, "cs", daysLeft, ends)
}

// BuildBillingTrialLang builds the trial-ending reminder in cs, en, or vi.
func BuildBillingTrialLang(appBaseURL, publicBaseURL, supportEmail, lang string, daysLeft int, ends string) Content {
	lang = mailnotify.NormaliseHostMailLanguage(lang)
	cp := billingTrialByLang[lang]
	subject := cp.subject0
	pill := cp.pillToday
	pillTone := "urgent"
	switch daysLeft {
	case 3:
		subject = cp.subject3
		pill = cp.pillEnding
		pillTone = "warning"
	case 7:
		subject = cp.subject7
		pill = cp.pillEnding
		pillTone = "warning"
	}
	body := strings.NewReplacer("%(date)s", ends).Replace(cp.body)
	return billingServiceContentLang(appBaseURL, publicBaseURL, supportEmail, lang,
		pill, pillTone, subject, body, cp.action, nil)
}

func billingServiceContentLang(appBaseURL, publicBaseURL, supportEmail, lang, pill, pillTone, subject, body, action string, rows []mailnotify.PanelRow) Content {
	lang = mailnotify.NormaliseHostMailLanguage(lang)
	footerSupport := strings.NewReplacer("%(support)s", supportEmail).Replace(billingInvoiceByLang[lang].footerSupport)
	footer := []string{"UbyHost", footerSupport}
	link := strings.TrimRight(appBaseURL, "/") + "/predplatne"
	text := strings.Join(append([]string{body, "", action + ": " + link, "", "--"}, footer...), "\n")

	blocks := []string{
		mailnotify.BlockStatusPill(pill, pillTone),
		mailnotify.BlockHeading(subject),
		mailnotify.BlockParagraph(body, false),
	}
	if len(rows) > 0 {
		blocks = append(blocks, mailnotify.BlockActionPanel("", rows, &mailnotify.PanelAction{URL: link, Label: action}, ""))
	} else {
		blocks = append(blocks, mailnotify.BlockActionButton(link, action))
	}
	blocks = append(blocks, mailnotify.BlockLink(link, mailnotify.HostLinkFallback(lang)))

	html := mailnotify.RenderShell(mailnotify.RenderShellParams{
		PublicBaseURL: publicBaseURL,
		Lang:          lang,
		Title:         subject,
		Preheader:     body,
		Blocks:        blocks,
		FooterLines:   []any{"UbyHost", footerSupport},
	})
	return Content{Subject: subject, Text: text, HTML: html}
}
