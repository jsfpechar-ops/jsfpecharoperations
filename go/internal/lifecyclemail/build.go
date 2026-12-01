package lifecyclemail

import (
	"errors"
	"fmt"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
)

// Content is the subject, text part and HTML part of one message.
type Content struct {
	Subject string
	Text    string
	HTML    string
}

// ErrLanguage is returned by legacy BuildLifecycle for non-English languages.
var ErrLanguage = errors.New("lifecyclemail: unsupported language")

// ErrKind is returned for a kind that is not a lifecycle kind.
var ErrKind = errors.New("lifecyclemail: unknown lifecycle kind")

const hostMailLanguage = "en"

var actions = map[string]string{
	"lifecycle_no_property": "/apartments/new",
	"lifecycle_no_calendar": "/apartments",
	"lifecycle_no_guest":    "/apartments#property-summaries",
}

type tipCopy struct{ subject, heading, intro, next, action string }

var copiesByLang = map[string]map[string]tipCopy{
	"en": {
		"lifecycle_no_property": {
			subject: "Add your first property to UbyHost",
			heading: "Add your first property",
			intro:   "You signed in to UbyHost a few days ago but have not added a property yet.",
			next:    "It takes about five minutes: the address, your UbyPort access and what guests need to know on arrival. After that, UbyHost can collect guest details and file the police reports for you.",
			action:  "Add a property",
		},
		"lifecycle_no_calendar": {
			subject: "Connect your booking calendar",
			heading: "Connect your booking calendar",
			intro:   "Your property is set up, but no booking calendar is connected yet.",
			next:    "Paste the iCal link from Airbnb, Booking.com or your channel manager into the property. UbyHost then picks up every stay on its own, so no guest is missed.",
			action:  "Connect a calendar",
		},
		"lifecycle_no_guest": {
			subject: "Your calendar is syncing quietly, ready when you are",
			heading: "Ready to try your guest registration link?",
			intro:   "Your booking calendar is connected and syncing quietly in the background without nagging reminders while no guests have registered yet.",
			next:    "Whenever you are ready to try it, paste your property's guest registration link into your booking message. Guests fill in their details on their phone, and UbyHost files the report for you.",
			action:  "Open guest links",
		},
	},
	"cs": {
		"lifecycle_no_property": {
			subject: "Přidejte do UbyHostu první ubytování",
			heading: "Přidejte první ubytování",
			intro:   "Před pár dny jste se přihlásili do UbyHostu, ale zatím jste nepřidali žádné ubytování.",
			next:    "Zabere to asi pět minut: adresa, přihlášení do UbyPortu a základní informace pro hosty před příjezdem. Pak už UbyHost sbírá údaje od hostů a odesílá hlášení policii za vás.",
			action:  "Přidat ubytování",
		},
		"lifecycle_no_calendar": {
			subject: "Připojte kalendář rezervací",
			heading: "Připojte kalendář rezervací",
			intro:   "Ubytování už máte nastavené, ale zatím k němu není připojený žádný rezervační kalendář.",
			next:    "Vložte do nastavení ubytování iCal odkaz z Airbnb, Booking.com nebo vašeho channel manageru. UbyHost pak automaticky načte každý pobyt, takže na žádného hosta nezapomenete.",
			action:  "Připojit kalendář",
		},
		"lifecycle_no_guest": {
			subject: "Kalendář se v klidu synchronizuje, stačí poslat odkaz hostům",
			heading: "Připraveni vyzkoušet registrační odkaz pro hosty?",
			intro:   "Váš kalendář rezervací je připojený a tiše se synchronizuje na pozadí bez zbytečných upomínek, dokud se nezaregistruje první host.",
			next:    "Až to budete chtít vyzkoušet, stačí vložit registrační odkaz ubytování do zprávy pro hosty. Hosté vyplní údaje na mobilu a UbyHost za vás podá hlášení.",
			action:  "Otevřít odkazy pro hosty",
		},
	},
	"vi": {
		"lifecycle_no_property": {
			subject: "Thêm chỗ nghỉ đầu tiên vào UbyHost",
			heading: "Thêm chỗ nghỉ đầu tiên",
			intro:   "Bạn đã đăng nhập vào UbyHost vài ngày trước nhưng chưa thêm chỗ nghỉ nào.",
			next:    "Chỉ mất khoảng năm phút: địa chỉ, thông tin đăng nhập UbyPort và hướng dẫn nhận phòng cho khách. Sau đó UbyHost sẽ thu thập thông tin khách và tự động khai báo công an thay bạn.",
			action:  "Thêm chỗ nghỉ",
		},
		"lifecycle_no_calendar": {
			subject: "Kết nối lịch đặt phòng của bạn",
			heading: "Kết nối lịch đặt phòng",
			intro:   "Chỗ nghỉ của bạn đã được tạo nhưng chưa kết nối lịch đặt phòng.",
			next:    "Dán liên kết iCal từ Airbnb, Booking.com hoặc phần mềm quản lý kênh vào cài đặt chỗ nghỉ. UbyHost sẽ tự động đồng bộ mọi lượt đặt phòng để không bỏ sót khách nào.",
			action:  "Kết nối lịch",
		},
		"lifecycle_no_guest": {
			subject: "Lịch của bạn đang đồng bộ yên tĩnh, sẵn sàng bất cứ lúc nào",
			heading: "Sẵn sàng thử liên kết đăng ký cho khách chưa?",
			intro:   "Lịch đặt phòng của bạn đã kết nối và tự động đồng bộ lặng lẽ mà không gửi thông báo làm phiền khi chưa có khách nào đăng ký.",
			next:    "Bất cứ khi nào bạn muốn dùng thử, hãy dán liên kết đăng ký của chỗ nghỉ vào tin nhắn gửi khách. Khách tự điền thông tin trên điện thoại và UbyHost sẽ tự động khai báo thay bạn.",
			action:  "Mở liên kết cho khách",
		},
	},
}

// legacyNoGuestEn preserves the legacy English copy for BuildLifecycle golden parity.
var legacyNoGuestEn = tipCopy{
	subject: "Send your guests the registration link",
	heading: "Send your guests the registration link",
	intro:   "Your calendar is connected, but no guest has completed registration yet.",
	next:    "Put the property's guest link in your booking message. Guests fill in their details on their phone, and UbyHost files the report.",
	action:  "Open guest links",
}

type footerCopy struct {
	signoff     string
	footer      string
	unsubscribe string
}

var footerByLang = map[string]footerCopy{
	"en": {
		signoff:     "Questions? Reply to this e-mail or write to %(support)s.",
		footer:      "You are receiving this because you created a UbyHost account and have not finished setting it up. Don't want these setup tips? %(unsubscribe)s. You will still receive essential account and service e-mails. Sender: %(name)s, IČO %(ico)s, %(address)s. Privacy: %(privacy)s.",
		unsubscribe: "Unsubscribe with one click",
	},
	"cs": {
		signoff:     "Máte dotaz? Odpovězte na tento e-mail nebo napište na %(support)s.",
		footer:      "Tento e-mail dostáváte, protože jste si založili účet UbyHost a ještě jste nedokončili nastavení. Nechcete tyto tipy k nastavení? %(unsubscribe)s. Důležité provozní e-maily k účtu budete dostávat dál. Odesílatel: %(name)s, IČO %(ico)s, %(address)s. Soukromí: %(privacy)s.",
		unsubscribe: "Odhlásit se jedním kliknutím",
	},
	"vi": {
		signoff:     "Có thắc mắc? Trả lời e-mail này hoặc gửi tới %(support)s.",
		footer:      "Bạn nhận được e-mail này vì bạn đã tạo tài khoản UbyHost và chưa hoàn tất thiết lập. Không muốn nhận mẹo thiết lập? %(unsubscribe)s. Bạn vẫn sẽ nhận các e-mail quan trọng về tài khoản và dịch vụ. Người gửi: %(name)s, IČO %(ico)s, %(address)s. Quyền riêng tư: %(privacy)s.",
		unsubscribe: "Hủy đăng ký bằng một lần nhấp",
	},
}

// BuildLifecycleLang renders the onboarding tip in cs, en, or vi using the
// unified mailnotify.RenderShell and full-area clickable action button.
func (c Config) BuildLifecycleLang(kind, unsubscribeURL, lang string) (Content, error) {
	if _, ok := actions[kind]; !ok {
		return Content{}, fmt.Errorf("%w %s", ErrKind, kind)
	}
	lang = mailnotify.NormaliseHostMailLanguage(lang)
	cp := copiesByLang[lang][kind]
	fc := footerByLang[lang]
	actionURL := c.appBaseURL() + actions[kind]
	signoff := strings.NewReplacer("%(support)s", c.OperatorEmail).Replace(fc.signoff)
	privacyLang := lang
	if privacyLang == "vi" {
		privacyLang = "en"
	}
	footerSentence := &mailnotify.FooterSentence{
		Text: strings.NewReplacer(
			"%(name)s", c.OperatorName,
			"%(ico)s", c.OperatorICO,
			"%(address)s", c.OperatorAddress,
		).Replace(fc.footer),
		Links: map[string]mailnotify.FooterLinkRef{
			"unsubscribe": {Label: fc.unsubscribe, Href: unsubscribeURL},
			"privacy":     {Label: "", Href: c.PublicBaseURL + "/privacy?lang=" + privacyLang},
		},
	}
	footerLines := []any{"UbyHost", footerSentence}
	text := strings.Join(append([]string{
		cp.intro,
		"",
		cp.next,
		"",
		cp.action + ": " + actionURL,
		"",
		signoff,
		"",
		"--",
	}, mailnotify.FooterText(footerLines)...), "\n")
	blocks := []string{
		mailnotify.BlockHeading(cp.heading),
		mailnotify.BlockParagraph(cp.intro, false),
		mailnotify.BlockParagraph(cp.next, false),
		mailnotify.BlockActionButton(actionURL, cp.action),
		mailnotify.BlockFinePrint(signoff),
	}
	return Content{
		Subject: cp.subject,
		Text:    text,
		HTML: mailnotify.RenderShell(mailnotify.RenderShellParams{
			PublicBaseURL: c.PublicBaseURL,
			Lang:          lang,
			Title:         cp.heading,
			Preheader:     cp.intro,
			Blocks:        blocks,
			FooterLines:   footerLines,
			FallbackURL:   actionURL,
			FallbackLabel: mailnotify.HostLinkFallback(lang),
		}),
	}, nil
}

// BuildLifecycle keeps Python golden parity for the existing English-only
// callers/tests; new localized callers should use BuildLifecycleLang.
func (c Config) BuildLifecycle(kind, unsubscribeURL, lang string) (Content, error) {
	cp, ok := copiesByLang["en"][kind]
	if !ok {
		return Content{}, fmt.Errorf("%w %s", ErrKind, kind)
	}
	if kind == "lifecycle_no_guest" {
		cp = legacyNoGuestEn
	}
	if lang == "" {
		lang = hostMailLanguage
	}
	if len(lang) > 2 {
		lang = lang[:2]
	}
	if strings.ToLower(lang) != "en" {
		return Content{}, ErrLanguage
	}
	lang = "en"
	fc := footerByLang["en"]
	actionURL := c.appBaseURL() + actions[kind]
	signoff := strings.NewReplacer("%(support)s", c.OperatorEmail).Replace(fc.signoff)
	footer := legacyFooterSentence{
		text: strings.NewReplacer(
			"%(name)s", c.OperatorName,
			"%(ico)s", c.OperatorICO,
			"%(address)s", c.OperatorAddress,
		).Replace(fc.footer),
		links: map[string]legacyLink{
			"unsubscribe": {fc.unsubscribe, unsubscribeURL},
			"privacy":     {"", c.PublicBaseURL + "/privacy?lang=" + lang},
		},
	}
	text := strings.Join([]string{
		cp.intro,
		"",
		cp.next,
		"",
		cp.action + ": " + actionURL,
		"",
		signoff,
		"",
		"--",
		"UbyHost",
		footer.plain(),
	}, "\n")
	blocks := []string{
		legacyBlockHeading(cp.heading),
		legacyBlockParagraph(cp.intro, false),
		legacyBlockParagraph(cp.next, false),
		legacyBlockButton(actionURL, cp.action),
		legacyBlockParagraph(signoff, true),
	}
	footerHTML := `<div>UbyHost</div><div style="padding:4px 0 0 0;">` + footer.html() + `</div>`
	return Content{
		Subject: cp.subject,
		Text:    text,
		HTML:    legacyShell(c.PublicBaseURL, lang, cp.heading, cp.intro, blocks, footerHTML),
	}, nil
}
