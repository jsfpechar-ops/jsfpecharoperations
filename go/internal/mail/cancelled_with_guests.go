package mail

import (
	"errors"
	"strconv"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
)

// ErrCancelledVariant is returned for a variant other than cancelled or disappeared.
var ErrCancelledVariant = errors.New("mail: unknown cancelled_with_guests variant")

const strCancelledFooterSupport = "Questions: support@ubyhost.com"

type cancelledCopy struct {
	pill             string
	titleCancelled   string
	titleDisappeared string
	detail           string
	subject          string
	action           string
	footerSupport    string
}

var cancelledByLang = map[string]cancelledCopy{
	"en": {
		pill:             "Stay cancelled",
		titleCancelled:   "Stay from %(date)s with guest forms was cancelled.",
		titleDisappeared: "Stay from %(date)s with guest forms left the calendar.",
		detail:           "Nothing will be reported for it. If the booking only moved, set the stay back to Active.",
		subject:          "%(property)s: stay from %(date)s cancelled in the calendar",
		action:           "Open stay",
		footerSupport:    "Questions: support@ubyhost.com",
	},
	"cs": {
		pill:             "Pobyt zrušen",
		titleCancelled:   "Pobyt od %(date)s s vyplněnými formuláři byl zrušen.",
		titleDisappeared: "Pobyt od %(date)s s vyplněnými formuláři zmizel z kalendáře.",
		detail:           "Nic za něj nebudeme hlásit policii. Pokud se rezervace jen přesunula, přepněte pobyt zpět na Aktivní.",
		subject:          "%(property)s: pobyt od %(date)s byl zrušen v kalendáři",
		action:           "Otevřít pobyt",
		footerSupport:    "Dotazy: support@ubyhost.com",
	},
	"vi": {
		pill:             "Đặt phòng đã hủy",
		titleCancelled:   "Lượt lưu trú từ %(date)s đã có phiếu khách vừa bị hủy.",
		titleDisappeared: "Lượt lưu trú từ %(date)s đã có phiếu khách không còn trên lịch.",
		detail:           "Hệ thống sẽ không khai báo lượt này. Nếu đặt phòng chỉ đổi ngày, hãy chuyển lại trạng thái Đang hoạt động.",
		subject:          "%(property)s: lượt lưu trú từ %(date)s đã bị hủy trên lịch",
		action:           "Mở lượt lưu trú",
		footerSupport:    "Hỗ trợ: support@ubyhost.com",
	},
}

// BuildCancelledWithGuests composes subject, text and HTML of the host mail
// in cs, en, or vi using the unified mailnotify.RenderShell.
func BuildCancelledWithGuests(appBaseURL, publicBaseURL, lang, propertyName, dateFrom, variant string, reservationID int64) (Content, error) {
	lang = mailnotify.NormaliseHostMailLanguage(lang)
	cp := cancelledByLang[lang]
	var titleTmpl string
	switch variant {
	case "cancelled":
		titleTmpl = cp.titleCancelled
	case "disappeared":
		titleTmpl = cp.titleDisappeared
	default:
		return Content{}, ErrCancelledVariant
	}
	date := mailnotify.FormatDateLocale(lang, dateFrom)
	title := strings.ReplaceAll(titleTmpl, "%(date)s", date)
	stayURL := strings.TrimRight(appBaseURL, "/") + "/reservations/" + strconv.FormatInt(reservationID, 10)
	text := strings.Join([]string{title, "", cp.detail, "", cp.action + ": " + stayURL, "", "--", "UbyHost", cp.footerSupport}, "\n")
	html := mailnotify.RenderShell(mailnotify.RenderShellParams{
		PublicBaseURL: publicBaseURL,
		Lang:          lang,
		Title:         propertyName,
		Preheader:     title,
		Blocks: []string{
			mailnotify.BlockStatusPill(cp.pill, "warning"),
			mailnotify.BlockHeading(title),
			mailnotify.BlockParagraph(cp.detail, false),
			mailnotify.BlockActionButton(stayURL, cp.action),
		},
		FooterLines:   []any{"UbyHost", cp.footerSupport},
		FallbackURL:   stayURL,
		FallbackLabel: mailnotify.HostLinkFallback(lang),
	})
	subject := strings.NewReplacer("%(property)s", propertyName, "%(date)s", date).Replace(cp.subject)
	return Content{Subject: subject, Text: text, HTML: html}, nil
}
