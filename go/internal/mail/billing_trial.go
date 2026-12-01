package mail

import (
	"strconv"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
)

// TrialStats carries optional proof-of-use and preselected plan summary
// shown in the trial-ending reminder.
type TrialStats struct {
	Guests           int
	Filed            int
	SelectedPlan     string
	SelectedInterval string
}

type billingTrialCopy struct {
	pillEnding    string
	pillToday     string
	subject0      string
	subject3      string
	subject7      string
	body          string
	action        string
	labelGuests   string
	labelFiled    string
	labelPlan     string
	planStandard  string
	planMax       string
	intervalMonth string
	intervalYear  string
}

var billingTrialByLang = map[string]billingTrialCopy{
	"cs": {
		pillEnding:    "Zkušební doba brzy končí",
		pillToday:     "Zkušební doba dnes končí",
		subject0:      "Zkušební doba UbyHost dnes končí",
		subject3:      "Zkušební doba UbyHost končí za 3 dny",
		subject7:      "Zkušební doba UbyHost končí za 7 dní",
		body:          "Zkušební doba UbyHost končí %(date)s. Nic automaticky nestrháváme. Když si do té doby vyberete plán, vše poběží dál bez přerušení. Bez plánu půjde účet jen prohlížet; hosty, kteří už vyplnili údaje, ale cizinecké policii ohlásíme dál.",
		action:        "Vybrat plán",
		labelGuests:   "Odbavení hosté",
		labelFiled:    "Hlášení do UbyPortu",
		labelPlan:     "Vybraný plán",
		planStandard:  "Standard",
		planMax:       "Max",
		intervalMonth: "měsíčně",
		intervalYear:  "ročně",
	},
	"en": {
		pillEnding:    "Trial ending soon",
		pillToday:     "Trial ends today",
		subject0:      "Your UbyHost trial ends today",
		subject3:      "Your UbyHost trial ends in 3 days",
		subject7:      "Your UbyHost trial ends in 7 days",
		body:          "Your UbyHost trial ends on %(date)s. We never charge automatically. Choose a plan before then to keep everything running without interruption. Without a plan, your account becomes read-only; guests who already submitted their details will still be reported to the police.",
		action:        "Choose a plan",
		labelGuests:   "Guests checked in",
		labelFiled:    "UbyPort reports filed",
		labelPlan:     "Selected plan",
		planStandard:  "Standard",
		planMax:       "Max",
		intervalMonth: "monthly",
		intervalYear:  "yearly",
	},
	"vi": {
		pillEnding:    "Sắp hết thời gian dùng thử",
		pillToday:     "Dùng thử kết thúc hôm nay",
		subject0:      "Thời gian dùng thử UbyHost kết thúc hôm nay",
		subject3:      "Thời gian dùng thử UbyHost còn 3 ngày",
		subject7:      "Thời gian dùng thử UbyHost còn 7 ngày",
		body:          "Thời gian dùng thử UbyHost sẽ kết thúc vào %(date)s. Chúng tôi không bao giờ tự động trừ tiền. Hãy chọn một gói trước ngày này để mọi thứ tiếp tục hoạt động liên tục. Nếu chưa chọn gói, tài khoản sẽ chuyển sang chế độ chỉ đọc; khách đã gửi phiếu vẫn tiếp tục được khai báo công an.",
		action:        "Chọn gói dịch vụ",
		labelGuests:   "Khách đã đăng ký",
		labelFiled:    "Khai báo UbyPort đã gửi",
		labelPlan:     "Gói đã chọn",
		planStandard:  "Standard",
		planMax:       "Max",
		intervalMonth: "hàng tháng",
		intervalYear:  "hàng năm",
	},
}

// BuildBillingTrial builds the trial-ending reminder in Czech (kept for
// backwards compatibility with existing callers/tests).
func BuildBillingTrial(appBaseURL, publicBaseURL, supportEmail string, daysLeft int, ends string) Content {
	return BuildBillingTrialLang(appBaseURL, publicBaseURL, supportEmail, "cs", daysLeft, ends)
}

// BuildBillingTrialLang builds the trial-ending reminder in cs, en, or vi.
func BuildBillingTrialLang(appBaseURL, publicBaseURL, supportEmail, lang string, daysLeft int, ends string) Content {
	return BuildBillingTrialWithStatsLang(appBaseURL, publicBaseURL, supportEmail, lang, daysLeft, ends, TrialStats{})
}

// BuildBillingTrialWithStatsLang builds the trial-ending reminder in cs, en, or vi,
// including a proof-of-use panel when stats has guests, filings, or a selected plan.
func BuildBillingTrialWithStatsLang(appBaseURL, publicBaseURL, supportEmail, lang string, daysLeft int, ends string, stats TrialStats) Content {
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
	rows := trialStatRows(cp, stats)
	content := billingServiceContentLang(appBaseURL, publicBaseURL, supportEmail, lang,
		pill, pillTone, subject, body, cp.action, rows)
	if len(rows) > 0 {
		footerSupport := strings.NewReplacer("%(support)s", supportEmail).Replace(billingInvoiceByLang[lang].footerSupport)
		link := strings.TrimRight(appBaseURL, "/") + "/predplatne"
		lines := []string{body, ""}
		for _, row := range rows {
			lines = append(lines, row.Label+": "+row.Value)
		}
		lines = append(lines, "", cp.action+": "+link, "", "--", "UbyHost", footerSupport)
		content.Text = strings.Join(lines, "\n")
	}
	return content
}

func trialStatRows(cp billingTrialCopy, stats TrialStats) []mailnotify.PanelRow {
	var rows []mailnotify.PanelRow
	if stats.Guests > 0 {
		rows = append(rows, mailnotify.PanelRow{Label: cp.labelGuests, Value: strconv.Itoa(stats.Guests)})
	}
	if stats.Filed > 0 {
		rows = append(rows, mailnotify.PanelRow{Label: cp.labelFiled, Value: strconv.Itoa(stats.Filed)})
	}
	if planLabel := formatTrialPlan(cp, stats.SelectedPlan, stats.SelectedInterval); planLabel != "" {
		rows = append(rows, mailnotify.PanelRow{Label: cp.labelPlan, Value: planLabel})
	}
	return rows
}

func formatTrialPlan(cp billingTrialCopy, plan, interval string) string {
	plan = strings.ToLower(strings.TrimSpace(plan))
	if plan == "" {
		return ""
	}
	var planName string
	switch plan {
	case "standard":
		planName = cp.planStandard
	case "max":
		planName = cp.planMax
	default:
		planName = plan
	}
	var intervalName string
	switch strings.ToLower(strings.TrimSpace(interval)) {
	case "month":
		intervalName = cp.intervalMonth
	case "year":
		intervalName = cp.intervalYear
	}
	if intervalName != "" {
		return planName + " (" + intervalName + ")"
	}
	return planName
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

	html := mailnotify.RenderShell(mailnotify.RenderShellParams{
		PublicBaseURL: publicBaseURL,
		Lang:          lang,
		Title:         subject,
		Preheader:     body,
		Blocks:        blocks,
		FooterLines:   []any{"UbyHost", footerSupport},
		FallbackURL:   link,
		FallbackLabel: mailnotify.HostLinkFallback(lang),
	})
	return Content{Subject: subject, Text: text, HTML: html}
}
