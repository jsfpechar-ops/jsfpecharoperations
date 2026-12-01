package mail

import (
	"strconv"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
)

type stalledCopy struct {
	pill            string
	subject         string
	subjectOperator string
	preheader       string
	heading         string
	intro           string
	propertyLabel   string
	countLabel      string
	workspaceLabel  string
	causeLabel      string
	causes          map[string]string
	manualLabel     string
	manualBody      string
	actionStays     string
	actionSetup     string
	footer          string
}

var stalledByLang = map[string]stalledCopy{
	"en": {
		pill:            "Action required",
		subject:         "Guests not reported to the police: %(property)s",
		subjectOperator: "[Operator] Guests not reported: %(property)s (%(workspace)s)",
		preheader:       "UbyHost cannot report %(count)s guests automatically right now.",
		heading:         "Guests are not reported to the police",
		intro:           "%(property)s: %(count)s foreign guests are not reported to the police yet, and UbyHost cannot send them automatically right now.",
		propertyLabel:   "Property",
		countLabel:      "Guests not reported",
		workspaceLabel:  "Workspace",
		causeLabel:      "Why",
		causes: map[string]string{
			"setup":  "The police (UbyPort) settings of this property are not finished. As soon as they are complete, UbyHost sends every waiting guest in one go, also for stays that are already over.",
			"auth":   "UbyPort refused the web-service login. Enter the UBY-WS password again in the property's police settings, then press Save and test connection. UbyHost then sends every waiting guest by itself.",
			"manual": "Automatic sending is off for this property, so UbyHost sends nothing by itself. Send the stays yourself, or switch automatic sending on in the police settings.",
			"failed": "Sending to UbyPort failed. The alert in UbyHost says what went wrong. UbyHost keeps trying where it can; if this e-mail comes again tomorrow, send the stays by hand.",
			"":       "These guests are past the time UbyHost sends them, and no error explains why. Often a guest form is not complete or the guest's dates lie outside the booking. Open the stays and check what is missing.",
		},
		manualLabel: "If UbyHost cannot file in time",
		manualBody:  "Sign in to the UbyPort web application with your own access, enter the guests by hand and keep the receipt. Then open the stay in UbyHost and choose \"I filed this stay by hand in UbyPort\", so UbyHost never sends it again. The duty to report stays with you as the host.",
		actionStays: "Open the stays",
		actionSetup: "Finish police setup",
		footer:      "You get this e-mail at most once a day per property while guests wait. It contains no guest names.",
	},
	"cs": {
		pill:            "Vyžaduje zásah",
		subject:         "Hosté nejsou nahlášeni policii: %(property)s",
		subjectOperator: "[Operator] Guests not reported: %(property)s (%(workspace)s)",
		preheader:       "UbyHost teď nemůže automaticky nahlásit %(count)s hostů.",
		heading:         "Hosté nejsou nahlášeni policii",
		intro:           "%(property)s: %(count)s zahraničních hostů zatím není nahlášeno policii a UbyHost je teď nedokáže odeslat automaticky.",
		propertyLabel:   "Ubytování",
		countLabel:      "Nenahlášení hosté",
		workspaceLabel:  "Workspace",
		causeLabel:      "Důvod",
		causes: map[string]string{
			"setup":  "Nastavení UbyPortu pro toto ubytování není dokončeno. Jakmile ho dokončíte, UbyHost odešle všechny čekající hosty najednou, včetně již skončených pobytů.",
			"auth":   "UbyPort odmítl přihlášení webové služby. Zadejte znovu heslo UBY-WS v nastavení policie u ubytování a klikněte na Uložit a otestovat připojení. UbyHost pak všechny čekající hosty odešle sám.",
			"manual": "U tohoto ubytování je vypnuté automatické odesílání, takže UbyHost nic neposílá sám. Odešlete pobyty ručně, nebo zapněte automatické odesílání v nastavení policie.",
			"failed": "Odeslání do UbyPortu selhalo. Detail chyby najdete v upozornění v UbyHostu. UbyHost to dál zkouší tam, kde to jde; pokud tento e-mail přijde i zítra, odešlete pobyty ručně.",
			"":       "U těchto hostů už uplynul čas automatického odeslání a není u nich zaznamenána konkrétní chyba. Často jde o neúplný formulář nebo datum mimo rozsah rezervace. Otevřete pobyty a zkontrolujte, co chybí.",
		},
		manualLabel: "Pokud UbyHost nestihne hlášení odeslat včas",
		manualBody:  "Přihlaste se do webové aplikace UbyPort svým přístupem, zadejte hosty ručně a uložte si potvrzení. Pak pobyt otevřete v UbyHostu a zvolte „Tento pobyt jsem nahlásil(a) ručně v UbyPortu“, aby ho UbyHost znovu neodesílal. Povinnost hlášení zůstává na vás jako na ubytovateli.",
		actionStays: "Otevřít pobyty",
		actionSetup: "Dokončit nastavení policie",
		footer:      "Tento e-mail dostáváte nejvýše jednou denně za ubytování, dokud hosté čekají na nahlášení. Neobsahuje jména hostů.",
	},
	"vi": {
		pill:            "Cần xử lý ngay",
		subject:         "Khách chưa được khai báo công an: %(property)s",
		subjectOperator: "[Operator] Guests not reported: %(property)s (%(workspace)s)",
		preheader:       "UbyHost hiện không thể tự động khai báo %(count)s khách.",
		heading:         "Khách chưa được khai báo công an",
		intro:           "%(property)s: %(count)s khách nước ngoài chưa được khai báo công an và UbyHost hiện không thể tự động gửi.",
		propertyLabel:   "Chỗ nghỉ",
		countLabel:      "Khách chưa khai báo",
		workspaceLabel:  "Workspace",
		causeLabel:      "Nguyên nhân",
		causes: map[string]string{
			"setup":  "Cấu hình UbyPort của chỗ nghỉ này chưa hoàn tất. Ngay khi bạn hoàn tất, UbyHost sẽ tự gửi toàn bộ khách đang chờ, kể cả các lượt lưu trú đã kết thúc.",
			"auth":   "UbyPort đã từ chối thông tin đăng nhập web-service. Hãy nhập lại mật khẩu UBY-WS trong phần cài đặt công an của chỗ nghỉ rồi bấm Lưu và kiểm tra kết nối. UbyHost sẽ tự động gửi các khách đang chờ.",
			"manual": "Tính năng tự động gửi đang tắt cho chỗ nghỉ này nên UbyHost không tự gửi. Hãy gửi thủ công hoặc bật tự động gửi trong cài đặt công an.",
			"failed": "Gửi tới UbyPort bị lỗi. Cảnh báo trong UbyHost nêu rõ nguyên nhân. UbyHost vẫn sẽ thử lại khi có thể; nếu ngày mai bạn vẫn nhận e-mail này, hãy khai báo thủ công.",
			"":       "Các khách này đã quá giờ gửi tự động mà không có mã lỗi cụ thể. Thường do phiếu khách chưa đủ thông tin hoặc ngày lưu trú nằm ngoài đặt phòng. Hãy mở danh sách lưu trú để kiểm tra.",
		},
		manualLabel: "Nếu UbyHost không kịp gửi đúng hạn",
		manualBody:  "Hãy đăng nhập trực tiếp ứng dụng web UbyPort bằng tài khoản của bạn, nhập thông tin khách thủ công và lưu biên nhận. Sau đó mở lượt lưu trú trong UbyHost và chọn \"Tôi đã khai báo thủ công trong UbyPort\" để tránh gửi trùng. Trách nhiệm khai báo vẫn thuộc về chủ chỗ nghỉ.",
		actionStays: "Mở danh sách lưu trú",
		actionSetup: "Hoàn tất cài đặt công an",
		footer:      "Bạn nhận e-mail này tối đa một lần mỗi ngày cho mỗi chỗ nghỉ khi còn khách chờ khai báo. E-mail không chứa tên khách.",
	},
}

// BuildFilingStalled builds the host mail (workspace "") in cs/en/vi or the
// operator copy (workspace set, always English).
func BuildFilingStalled(publicBaseURL, lang, propertyName string, count int, cause, actionURL, workspace string) (Content, error) {
	if workspace != "" {
		lang = "en"
	} else {
		lang = mailnotify.NormaliseHostMailLanguage(lang)
	}
	cp := stalledByLang[lang]
	reason, ok := cp.causes[cause]
	if !ok {
		reason = cp.causes[""]
	}
	n := strconv.Itoa(count)
	subject := sub(cp.subject, "%(property)s", propertyName)
	if workspace != "" {
		subject = sub(cp.subjectOperator, "%(property)s", propertyName, "%(workspace)s", workspace)
	}
	preheader := sub(cp.preheader, "%(count)s", n)
	intro := sub(cp.intro, "%(property)s", propertyName, "%(count)s", n)
	action := cp.actionStays
	if cause == "setup" || cause == "auth" {
		action = cp.actionSetup
	}
	facts := []mailnotify.PanelRow{{Label: cp.propertyLabel, Value: propertyName}, {Label: cp.countLabel, Value: n}}
	if workspace != "" {
		facts = append(facts, mailnotify.PanelRow{Label: cp.workspaceLabel, Value: workspace})
	}
	blocks := []string{
		mailnotify.BlockStatusPill(cp.pill, "urgent"),
		mailnotify.BlockHeading(cp.heading),
		mailnotify.BlockParagraph(intro, false),
		mailnotify.BlockActionPanel("", facts, &mailnotify.PanelAction{URL: actionURL, Label: action}, ""),
		blockSection(cp.causeLabel, reason),
		mailnotify.BlockFinePrint(cp.manualLabel + ": " + cp.manualBody),
	}
	lines := []string{intro, ""}
	for _, f := range facts {
		lines = append(lines, f.Label+": "+f.Value)
	}
	lines = append(lines,
		"",
		cp.causeLabel+": "+reason,
		"",
		cp.manualLabel+": "+cp.manualBody,
		"",
		action+": "+actionURL,
		"",
		"--",
		"UbyHost",
		cp.footer,
	)
	return Content{
		Subject: subject,
		Text:    strings.Join(lines, "\n"),
		HTML: mailnotify.RenderShell(mailnotify.RenderShellParams{
			PublicBaseURL: publicBaseURL,
			Lang:          lang,
			Title:         propertyName,
			Preheader:     preheader,
			Blocks:        blocks,
			FooterLines:   []any{"UbyHost", cp.footer},
			FallbackURL:   actionURL,
			FallbackLabel: mailnotify.HostLinkFallback(lang),
		}),
	}, nil
}
