package mail

import (
	"strconv"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
)

type doubleBookingCopy struct {
	pill          string
	subject       string
	title         string
	intro         string
	booking1      string
	booking2      string
	after         string
	action        string
	footerSupport string
}

var doubleBookingByLang = map[string]doubleBookingCopy{
	"en": {
		pill:          "Double booking",
		subject:       "Double booking: %(property)s, %(dates)s",
		title:         "%(property)s: two bookings overlap on %(dates)s.",
		intro:         "Two bookings now cover the same nights:",
		booking1:      "Booking 1",
		booking2:      "Booking 2",
		after:         "Only one of them can happen. Check both portals and cancel or move one of the bookings.",
		action:        "Open stay",
		footerSupport: "Questions: support@ubyhost.com",
	},
	"cs": {
		pill:          "Dvojitá rezervace",
		subject:       "Dvojitá rezervace: %(property)s, %(dates)s",
		title:         "%(property)s: dvě rezervace se překrývají v termínu %(dates)s.",
		intro:         "Dvě rezervace nyní pokrývají stejné noci:",
		booking1:      "Rezervace 1",
		booking2:      "Rezervace 2",
		after:         "Proběhnout může jen jedna z nich. Zkontrolujte oba portály a jednu z rezervací zrušte nebo přesuňte.",
		action:        "Otevřít pobyt",
		footerSupport: "Dotazy: support@ubyhost.com",
	},
	"vi": {
		pill:          "Trùng đặt phòng",
		subject:       "Trùng đặt phòng: %(property)s, %(dates)s",
		title:         "%(property)s: có hai đặt phòng trùng ngày %(dates)s.",
		intro:         "Hai đặt phòng hiện đang trùng các đêm sau:",
		booking1:      "Đặt phòng 1",
		booking2:      "Đặt phòng 2",
		after:         "Chỉ một đặt phòng có thể diễn ra. Hãy kiểm tra cả hai kênh và hủy hoặc dời một trong hai đặt phòng.",
		action:        "Mở lượt lưu trú",
		footerSupport: "Hỗ trợ: support@ubyhost.com",
	},
}

// StaySpan is one booking in the mail: its dates and where it came from.
type StaySpan struct {
	From, To, Source string
}

// BuildDoubleBooking composes the double-booking alert in English (kept for
// backwards compatibility with existing callers/tests).
func BuildDoubleBooking(appBaseURL, publicBaseURL, propertyName string, first, second StaySpan, openID int64) Content {
	return BuildDoubleBookingLang(appBaseURL, publicBaseURL, "en", propertyName, first, second, openID)
}

// BuildDoubleBookingLang composes the double-booking alert in cs, en, or vi.
func BuildDoubleBookingLang(appBaseURL, publicBaseURL, lang, propertyName string, first, second StaySpan, openID int64) Content {
	lang = mailnotify.NormaliseHostMailLanguage(lang)
	cp := doubleBookingByLang[lang]
	rangeOf := func(s StaySpan) string {
		return mailnotify.FormatDateRangeLocale(lang, s.From, s.To)
	}
	sourceOf := func(s StaySpan) string {
		if s.Source == "" {
			return "ical"
		}
		return s.Source
	}
	dates := rangeOf(first)
	title := strings.NewReplacer("%(property)s", propertyName, "%(dates)s", dates).Replace(cp.title)
	subject := strings.NewReplacer("%(property)s", propertyName, "%(dates)s", dates).Replace(cp.subject)
	line := func(s StaySpan) string { return rangeOf(s) + " (" + sourceOf(s) + ")" }
	stayURL := strings.TrimRight(appBaseURL, "/") + "/reservations/" + strconv.FormatInt(openID, 10)
	text := strings.Join([]string{
		title, "", cp.intro,
		"- " + line(first),
		"- " + line(second),
		"", cp.after, "", cp.action + ": " + stayURL, "", "--", "UbyHost", cp.footerSupport,
	}, "\n")
	html := mailnotify.RenderShell(mailnotify.RenderShellParams{
		PublicBaseURL: publicBaseURL,
		Lang:          lang,
		Title:         propertyName,
		Preheader:     title,
		Blocks: []string{
			mailnotify.BlockStatusPill(cp.pill, "urgent"),
			mailnotify.BlockHeading(title),
			mailnotify.BlockParagraph(cp.intro, false),
			mailnotify.BlockActionPanel(
				"",
				[]mailnotify.PanelRow{
					{Label: cp.booking1, Value: line(first)},
					{Label: cp.booking2, Value: line(second)},
				},
				&mailnotify.PanelAction{URL: stayURL, Label: cp.action},
				"",
			),
			mailnotify.BlockFinePrint(cp.after),
		},
		FooterLines:   []any{"UbyHost", cp.footerSupport},
		FallbackURL:   stayURL,
		FallbackLabel: mailnotify.HostLinkFallback(lang),
	})
	return Content{Subject: subject, Text: text, HTML: html}
}
