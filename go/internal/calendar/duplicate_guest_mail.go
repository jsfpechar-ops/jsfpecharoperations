package calendar

import (
	"fmt"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
)

type duplicateGuestCopy struct {
	pill    string
	subject string
	heading string
	intro   string
	detail  string
	action  string
	footer  string
}

var duplicateGuestByLang = map[string]duplicateGuestCopy{
	"en": {
		pill:    "Possible duplicate",
		subject: "Possible duplicate guest on stay (%s): %s",
		heading: "Two guest records look like the same person",
		intro:   "Two guest records on the stay at %s (%s) look like the same person.",
		detail:  "Automatic filing will send only the first record and hold the duplicate so UbyPort does not return an error. Open the stay to check the guest list and remove or update the duplicate record.",
		action:  "Open the stay",
		footer:  "You receive this e-mail once per duplicate set on an active stay. It contains no guest names.",
	},
	"cs": {
		pill:    "Možný duplicitní host",
		subject: "Možný duplicitní host u pobytu (%s): %s",
		heading: "Dva záznamy hostů vypadají jako stejná osoba",
		intro:   "U pobytu v ubytování %s (%s) vypadají dva záznamy hostů jako stejná osoba.",
		detail:  "Automatické hlášení odešle jen první záznam a duplicitní pozdrží, aby UbyPort nevrátil chybu. Otevřete pobyt, zkontrolujte seznam hostů a duplicitní záznam smažte nebo upravte.",
		action:  "Otevřít pobyt",
		footer:  "Tento e-mail posíláme jednou za každou sadu možných duplicit u aktivního pobytu. Neobsahuje jména hostů.",
	},
	"vi": {
		pill:    "Nghi trùng thông tin khách",
		subject: "Có thể trùng thông tin khách (%s): %s",
		heading: "Hai hồ sơ khách có vẻ là cùng một người",
		intro:   "Hai hồ sơ khách trong lượt lưu trú tại %s (%s) có vẻ là cùng một người.",
		detail:  "Hệ thống khai báo tự động sẽ chỉ gửi hồ sơ đầu tiên và giữ lại hồ sơ trùng để UbyPort không báo lỗi. Hãy mở lượt lưu trú để kiểm tra danh sách khách và xóa hoặc sửa hồ sơ trùng.",
		action:  "Mở lượt lưu trú",
		footer:  "Bạn nhận e-mail này một lần cho mỗi nhóm hồ sơ nghi trùng trong lượt lưu trú đang hoạt động. E-mail không chứa tên khách.",
	},
}

func buildDuplicateGuestMail(publicBase, lang, propName, dateFrom, dateTo, stayURL string) (string, string, string) {
	lang = mailnotify.NormaliseHostMailLanguage(lang)
	cp := duplicateGuestByLang[lang]
	dateRange := mailnotify.FormatDateRangeLocale(lang, dateFrom, dateTo)
	subject := fmt.Sprintf(cp.subject, dateRange, propName)
	intro := fmt.Sprintf(cp.intro, propName, dateRange)
	text := strings.Join([]string{
		intro,
		"",
		cp.detail,
		"",
		cp.action + ": " + stayURL,
		"",
		"--",
		"UbyHost",
		cp.footer,
	}, "\n")
	html := mailnotify.RenderShell(mailnotify.RenderShellParams{
		PublicBaseURL: publicBase,
		Lang:          lang,
		Title:         propName,
		Preheader:     intro,
		Blocks: []string{
			mailnotify.BlockStatusPill(cp.pill, "warning"),
			mailnotify.BlockHeading(cp.heading),
			mailnotify.BlockParagraph(intro, false),
			mailnotify.BlockParagraph(cp.detail, false),
			mailnotify.BlockActionButton(stayURL, cp.action),
			mailnotify.BlockLink(stayURL, mailnotify.HostLinkFallback(lang)),
		},
		FooterLines: []any{"UbyHost", cp.footer},
	})
	return subject, text, html
}
