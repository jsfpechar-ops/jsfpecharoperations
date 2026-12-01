package mail

import (
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
)

type billingOverdueCopy struct {
	pillReminder    string
	pillPaused      string
	subjectReminder string
	subjectSecond   string
	subjectPaused   string
	bodyReminder    string
	bodyPaused      string
	labelNumber     string
	labelAmount     string
	labelDue        string
	currencySuffix  string
	action          string
}

var billingOverdueByLang = map[string]billingOverdueCopy{
	"cs": {
		pillReminder:    "Po splatnosti",
		pillPaused:      "Účet jen pro čtení",
		subjectReminder: "Faktura %(number)s je po splatnosti",
		subjectSecond:   "Připomínka: faktura %(number)s",
		subjectPaused:   "Účet UbyHost je jen pro čtení",
		bodyReminder:    "Faktura %(number)s na %(amount)s Kč byla splatná %(due)s a platbu jsme zatím nepřijali. Pokud jste už zaplatili, tento e-mail prosím ignorujte. Fakturu i QR Platbu najdete v přehledu předplatného.",
		bodyPaused:      "Platbu faktury %(number)s na %(amount)s Kč jsme do %(date)s nepřijali, proto je účet jen pro čtení. Hosty, kteří už vyplnili údaje, cizinecké policii hlásíme dál. Po zaplacení se účet znovu otevře.",
		labelNumber:     "Číslo faktury",
		labelAmount:     "Částka",
		labelDue:        "Splatnost",
		currencySuffix:  " Kč",
		action:          "Otevřít předplatné",
	},
	"en": {
		pillReminder:    "Overdue",
		pillPaused:      "Account read-only",
		subjectReminder: "Invoice %(number)s is overdue",
		subjectSecond:   "Reminder: invoice %(number)s",
		subjectPaused:   "Your UbyHost account is read-only",
		bodyReminder:    "Invoice %(number)s for %(amount)s CZK was due on %(due)s and we have not received payment yet. If you have already paid, please ignore this e-mail. You can find the invoice and QR code in your subscription overview.",
		bodyPaused:      "We did not receive payment for invoice %(number)s (%(amount)s CZK) by %(date)s, so your account is now read-only. Guests who already submitted their details are still reported to the police. Your account unlocks automatically once paid.",
		labelNumber:     "Invoice number",
		labelAmount:     "Amount",
		labelDue:        "Due date",
		currencySuffix:  " CZK",
		action:          "Open subscription",
	},
	"vi": {
		pillReminder:    "Quá hạn thanh toán",
		pillPaused:      "Tài khoản chỉ đọc",
		subjectReminder: "Hóa đơn %(number)s đã quá hạn",
		subjectSecond:   "Nhắc thanh toán: hóa đơn %(number)s",
		subjectPaused:   "Tài khoản UbyHost đang ở chế độ chỉ đọc",
		bodyReminder:    "Hóa đơn %(number)s trị giá %(amount)s CZK có hạn thanh toán %(due)s và chúng tôi chưa nhận được khoản thanh toán. Nếu bạn đã chuyển khoản, vui lòng bỏ qua e-mail này. Bạn có thể xem hóa đơn và mã QR trong mục gói đăng ký.",
		bodyPaused:      "Chúng tôi chưa nhận được thanh toán cho hóa đơn %(number)s (%(amount)s CZK) tính đến %(date)s nên tài khoản hiện ở chế độ chỉ đọc. Khách đã điền phiếu vẫn tiếp tục được khai báo công an. Tài khoản sẽ mở lại ngay sau khi thanh toán.",
		labelNumber:     "Số hóa đơn",
		labelAmount:     "Số tiền",
		labelDue:        "Hạn thanh toán",
		currencySuffix:  " CZK",
		action:          "Mở gói đăng ký",
	},
}

// BuildBillingOverdue builds the overdue reminder in Czech (kept for backwards
// compatibility with existing callers/tests).
func BuildBillingOverdue(appBaseURL, publicBaseURL, supportEmail, stage, number string, amountCZK int64, due, today string) Content {
	return BuildBillingOverdueLang(appBaseURL, publicBaseURL, supportEmail, "cs", stage, number, amountCZK, due, today)
}

// BuildBillingOverdueLang builds the overdue reminder in cs, en, or vi.
func BuildBillingOverdueLang(appBaseURL, publicBaseURL, supportEmail, lang, stage, number string, amountCZK int64, due, today string) Content {
	lang = mailnotify.NormaliseHostMailLanguage(lang)
	cp := billingOverdueByLang[lang]
	subjectText := cp.subjectSecond
	pill := cp.pillReminder
	pillTone := "warning"
	switch stage {
	case "reminder":
		subjectText = cp.subjectReminder
	case "paused":
		subjectText = cp.subjectPaused
		pill = cp.pillPaused
		pillTone = "urgent"
	}
	replacer := strings.NewReplacer(
		"%(number)s", number, "%(amount)s", thousands(amountCZK), "%(due)s", due, "%(date)s", today)
	bodyText := cp.bodyReminder
	if stage == "paused" {
		bodyText = cp.bodyPaused
	}
	rows := []mailnotify.PanelRow{
		{Label: cp.labelNumber, Value: number, Mono: true},
		{Label: cp.labelAmount, Value: thousands(amountCZK) + cp.currencySuffix},
		{Label: cp.labelDue, Value: due},
	}
	return billingServiceContentLang(appBaseURL, publicBaseURL, supportEmail, lang,
		pill, pillTone, replacer.Replace(subjectText), replacer.Replace(bodyText), cp.action, rows)
}
