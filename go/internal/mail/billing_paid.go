package mail

import (
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
)

type billingPaidCopy struct {
	pill           string
	subject        string
	body           string
	labelNumber    string
	labelAmount    string
	labelPaidOn    string
	currencySuffix string
	action         string
}

var billingPaidByLang = map[string]billingPaidCopy{
	"cs": {
		pill:           "Zaplaceno",
		subject:        "Faktura %(number)s je zaplacena",
		body:           "Platbu %(amount)s Kč za fakturu %(number)s jsme přijali %(date)s. Faktura je označená jako zaplacená. Děkujeme.",
		labelNumber:    "Číslo faktury",
		labelAmount:    "Zaplacená částka",
		labelPaidOn:    "Datum platby",
		currencySuffix: " Kč",
		action:         "Otevřít předplatné",
	},
	"en": {
		pill:           "Payment received",
		subject:        "Invoice %(number)s is paid",
		body:           "We received your payment of %(amount)s CZK for invoice %(number)s on %(date)s. The invoice is now marked as paid. Thank you.",
		labelNumber:    "Invoice number",
		labelAmount:    "Amount paid",
		labelPaidOn:    "Payment date",
		currencySuffix: " CZK",
		action:         "Open subscription",
	},
	"vi": {
		pill:           "Đã thanh toán",
		subject:        "Hóa đơn %(number)s đã được thanh toán",
		body:           "Chúng tôi đã nhận khoản thanh toán %(amount)s CZK cho hóa đơn %(number)s vào ngày %(date)s. Hóa đơn đã được đánh dấu là đã thanh toán. Cảm ơn bạn.",
		labelNumber:    "Số hóa đơn",
		labelAmount:    "Số tiền đã thanh toán",
		labelPaidOn:    "Ngày thanh toán",
		currencySuffix: " CZK",
		action:         "Mở gói đăng ký",
	},
}

// BuildBillingPaid builds the payment confirmation in Czech (kept for
// backwards compatibility with existing callers/tests).
func BuildBillingPaid(appBaseURL, publicBaseURL, supportEmail, number string, amountCZK int64, paid string) Content {
	return BuildBillingPaidLang(appBaseURL, publicBaseURL, supportEmail, "cs", number, amountCZK, paid)
}

// BuildBillingPaidLang builds the payment confirmation in cs, en, or vi.
func BuildBillingPaidLang(appBaseURL, publicBaseURL, supportEmail, lang, number string, amountCZK int64, paid string) Content {
	lang = mailnotify.NormaliseHostMailLanguage(lang)
	cp := billingPaidByLang[lang]
	replacer := strings.NewReplacer("%(number)s", number, "%(amount)s", thousands(amountCZK), "%(date)s", paid)
	rows := []mailnotify.PanelRow{
		{Label: cp.labelNumber, Value: number, Mono: true},
		{Label: cp.labelAmount, Value: thousands(amountCZK) + cp.currencySuffix},
		{Label: cp.labelPaidOn, Value: paid},
	}
	return billingServiceContentLang(appBaseURL, publicBaseURL, supportEmail, lang,
		cp.pill, "success", replacer.Replace(cp.subject), replacer.Replace(cp.body), cp.action, rows)
}
