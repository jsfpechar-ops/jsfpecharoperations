package mail

import (
	"strconv"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
)

type billingInvoiceCopy struct {
	pillInvoice     string
	pillCreditNote  string
	subjectInvoice  string
	subjectCredit   string
	bodyInvoice     string
	bodyCredit      string
	labelNumber     string
	labelCreditNum  string
	labelPeriod     string
	labelAmount     string
	labelDue        string
	labelVS         string
	currencySuffix  string
	action          string
	footerSupport   string
}

var billingInvoiceByLang = map[string]billingInvoiceCopy{
	"cs": {
		pillInvoice:    "Nová faktura",
		pillCreditNote: "Dobropis",
		subjectInvoice: "Faktura %(number)s od UbyHost",
		subjectCredit:  "Dobropis %(number)s od UbyHost",
		bodyInvoice:    "Posíláme fakturu %(number)s na %(amount)s Kč za období %(period)s se splatností %(due)s, variabilní symbol %(vs)s. Faktura je v příloze, QR Platba je přímo v ní.",
		bodyCredit:     "Posíláme dobropis %(number)s na %(amount)s Kč za období %(period)s. Dobropis je v příloze tohoto e-mailu.",
		labelNumber:    "Číslo faktury",
		labelCreditNum: "Číslo dobropisu",
		labelPeriod:    "Období",
		labelAmount:    "Částka",
		labelDue:       "Splatnost",
		labelVS:        "Variabilní symbol",
		currencySuffix: " Kč",
		action:         "Otevřít předplatné",
		footerSupport:  "Dotazy: %(support)s",
	},
	"en": {
		pillInvoice:    "New invoice",
		pillCreditNote: "Credit note",
		subjectInvoice: "Invoice %(number)s from UbyHost",
		subjectCredit:  "Credit note %(number)s from UbyHost",
		bodyInvoice:    "Your invoice %(number)s for %(amount)s CZK covering %(period)s is attached (due %(due)s, variable symbol %(vs)s). The PDF includes a QR payment code.",
		bodyCredit:     "Your credit note %(number)s for %(amount)s CZK covering %(period)s is attached to this e-mail.",
		labelNumber:    "Invoice number",
		labelCreditNum: "Credit note number",
		labelPeriod:    "Period",
		labelAmount:    "Amount",
		labelDue:       "Due date",
		labelVS:        "Variable symbol",
		currencySuffix: " CZK",
		action:         "Open subscription",
		footerSupport:  "Questions: %(support)s",
	},
	"vi": {
		pillInvoice:    "Hóa đơn mới",
		pillCreditNote: "Hóa đơn điều chỉnh giảm",
		subjectInvoice: "Hóa đơn %(number)s từ UbyHost",
		subjectCredit:  "Hóa đơn điều chỉnh giảm %(number)s từ UbyHost",
		bodyInvoice:    "Chúng tôi gửi kèm hóa đơn %(number)s trị giá %(amount)s CZK cho kỳ %(period)s (hạn thanh toán %(due)s, mã tham chiếu %(vs)s). Tệp PDF đính kèm có sẵn mã QR thanh toán.",
		bodyCredit:     "Chúng tôi gửi kèm hóa đơn điều chỉnh giảm %(number)s trị giá %(amount)s CZK cho kỳ %(period)s trong e-mail này.",
		labelNumber:    "Số hóa đơn",
		labelCreditNum: "Số hóa đơn điều chỉnh",
		labelPeriod:    "Kỳ cước",
		labelAmount:    "Số tiền",
		labelDue:       "Hạn thanh toán",
		labelVS:        "Mã tham chiếu (VS)",
		currencySuffix: " CZK",
		action:         "Mở gói đăng ký",
		footerSupport:  "Hỗ trợ: %(support)s",
	},
}

// thousands is f"{n:,}".replace(",", " ").
func thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	var out []byte
	for i := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ' ')
		}
		out = append(out, s[i])
	}
	return sign + string(out)
}

// BuildBillingInvoice builds the billing invoice mail in Czech (kept for
// backwards compatibility with existing callers/tests).
func BuildBillingInvoice(appBaseURL, publicBaseURL, supportEmail, number, vs string, amountCZK int64, due, period string) Content {
	return BuildBillingInvoiceLang(appBaseURL, publicBaseURL, supportEmail, "cs", number, vs, amountCZK, due, period)
}

// BuildBillingInvoiceLang builds the billing invoice (or credit note when
// amountCZK < 0) in cs, en, or vi using mailnotify.RenderShell.
func BuildBillingInvoiceLang(appBaseURL, publicBaseURL, supportEmail, lang, number, vs string, amountCZK int64, due, period string) Content {
	lang = mailnotify.NormaliseHostMailLanguage(lang)
	cp := billingInvoiceByLang[lang]
	isCredit := amountCZK < 0
	displayAmt := thousands(amountCZK)
	if isCredit {
		displayAmt = thousands(-amountCZK)
	}
	repl := strings.NewReplacer(
		"%(number)s", number,
		"%(amount)s", displayAmt,
		"%(period)s", period,
		"%(due)s", due,
		"%(vs)s", vs,
	)
	subject := repl.Replace(cp.subjectInvoice)
	body := repl.Replace(cp.bodyInvoice)
	pill := cp.pillInvoice
	pillTone := "info"
	numLabel := cp.labelNumber
	if isCredit {
		subject = repl.Replace(cp.subjectCredit)
		body = repl.Replace(cp.bodyCredit)
		pill = cp.pillCreditNote
		pillTone = "success"
		numLabel = cp.labelCreditNum
	}
	footerSupport := strings.NewReplacer("%(support)s", supportEmail).Replace(cp.footerSupport)
	footer := []string{"UbyHost", footerSupport}
	link := strings.TrimRight(appBaseURL, "/") + "/predplatne"
	text := strings.Join(append([]string{body, "", cp.action + ": " + link, "", "--"}, footer...), "\n")

	rows := []mailnotify.PanelRow{
		{Label: numLabel, Value: number, Mono: true},
		{Label: cp.labelPeriod, Value: period},
		{Label: cp.labelAmount, Value: thousands(amountCZK) + cp.currencySuffix},
	}
	if !isCredit {
		if due != "" {
			rows = append(rows, mailnotify.PanelRow{Label: cp.labelDue, Value: due})
		}
		if vs != "" {
			rows = append(rows, mailnotify.PanelRow{Label: cp.labelVS, Value: vs, Mono: true})
		}
	}
	html := mailnotify.RenderShell(mailnotify.RenderShellParams{
		PublicBaseURL: publicBaseURL,
		Lang:          lang,
		Title:         subject,
		Preheader:     body,
		Blocks: []string{
			mailnotify.BlockStatusPill(pill, pillTone),
			mailnotify.BlockHeading(subject),
			mailnotify.BlockParagraph(body, false),
			mailnotify.BlockActionPanel("", rows, &mailnotify.PanelAction{URL: link, Label: cp.action}, ""),
			mailnotify.BlockLink(link, mailnotify.HostLinkFallback(lang)),
		},
		FooterLines: []any{"UbyHost", footerSupport},
	})
	return Content{Subject: subject, Text: text, HTML: html}
}
