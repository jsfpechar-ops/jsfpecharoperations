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
	"lifecycle_no_property": "/welcome",
	"lifecycle_no_calendar": "/apartments",
	"lifecycle_no_guest":    "/apartments",
	"lifecycle_no_ubyport":  "/apartments",
}

func actionPath(kind string, firstAptID int64) (string, bool) {
	fallback, ok := actions[kind]
	if !ok {
		return "", false
	}
	if firstAptID <= 0 {
		return fallback, true
	}
	switch kind {
	case "lifecycle_no_calendar":
		return fmt.Sprintf("/apartments/%d/setup/calendar", firstAptID), true
	case "lifecycle_no_guest":
		return fmt.Sprintf("/apartments/%d/setup/guest_link", firstAptID), true
	case "lifecycle_no_ubyport":
		return fmt.Sprintf("/apartments/%d/setup/police", firstAptID), true
	default:
		return fallback, true
	}
}

type tipCopy struct{ subject, heading, intro, next, action string }

var copiesByLang = map[string]map[string]tipCopy{
	"en": {
		"lifecycle_no_property": {
			subject: "Add your first property to UbyHost",
			heading: "Add your first property",
			intro:   "Set up your first property in 2 minutes. All you need is a name, your Czech company ID (we fill in the rest from ARES), and an address - you do not need UbyPort or a calendar yet.",
			next:    "As soon as you save the property, your guest registration link and house book are ready. You can connect a calendar and UbyPort later.",
			action:  "Finish property setup",
		},
		"lifecycle_no_calendar": {
			subject: "Connect your calendar or add your first stay",
			heading: "Connect a calendar or add a stay",
			intro:   "Your property is ready. Paste an iCal link from Airbnb or Booking.com to sync bookings automatically, or simply add a stay manually.",
			next:    "One quick step and UbyHost tracks every arrival so no guest is missed.",
			action:  "Set up calendar",
		},
		"lifecycle_no_guest": {
			subject: "Your calendar is syncing quietly, ready when you are",
			heading: "Ready to try your guest registration link?",
			intro:   "Your booking calendar is connected and syncing quietly in the background without nagging reminders while no guests have registered yet.",
			next:    "Whenever you are ready to try it, paste your property's guest registration link into your booking message. Guests fill in their details on their phone, and UbyHost files the report for you.",
			action:  "Open guest links",
		},
		"lifecycle_no_ubyport": {
			subject: "Turn on automatic UbyPort reporting",
			heading: "Automatic UbyPort reporting is waiting in Step 4",
			intro:   "Your guest check-in and house book already work in full. If you do not have UBY-WS credentials yet, a ready-to-send request kit is waiting for you in Step 4.",
			next:    "Once you add your UBY-WS login and IDUB, UbyHost will file foreign guest reports with the police automatically.",
			action:  "Set up UbyPort",
		},
	},
	"cs": {
		"lifecycle_no_property": {
			subject: "Přidejte první ubytování do UbyHostu",
			heading: "Přidejte první ubytování",
			intro:   "Dokončete první ubytování za 2 minuty. Stačí název, IČO (údaje doplníme z ARES) a adresa - UbyPort ani kalendář zatím nepotřebujete.",
			next:    "Jakmile ubytování uložíte, hned získáte registrační odkaz pro hosty a domovní knihu. Kalendář i UbyPort můžete připojit kdykoli později.",
			action:  "Dokončit ubytování",
		},
		"lifecycle_no_calendar": {
			subject: "Připojte kalendář nebo přidejte první pobyt",
			heading: "Připojte kalendář nebo zadejte pobyt",
			intro:   "Ubytování už máte připravené. Vložte iCal odkaz z Airbnb nebo Booking.com pro automatické načítání rezervací, nebo jednoduše přidejte pobyt ručně.",
			next:    "Stačí jeden krok a UbyHost bude vědět o každém příjezdu, aby žádný host nechyběl.",
			action:  "Nastavit kalendář",
		},
		"lifecycle_no_guest": {
			subject: "Kalendář se v klidu synchronizuje, stačí poslat odkaz hostům",
			heading: "Připraveni vyzkoušet registrační odkaz pro hosty?",
			intro:   "Váš kalendář rezervací je připojený a tiše se synchronizuje na pozadí bez zbytečných upomínek, dokud se nezaregistruje první host.",
			next:    "Až to budete chtít vyzkoušet, stačí vložit registrační odkaz ubytování do zprávy pro hosty. Hosté vyplní údaje na mobilu a UbyHost za vás podá hlášení.",
			action:  "Otevřít odkazy pro hosty",
		},
		"lifecycle_no_ubyport": {
			subject: "Zapněte automatické hlášení do UbyPortu",
			heading: "Automatické hlášení do UbyPortu čeká v kroku 4",
			intro:   "Online registrace hostů i domovní kniha vám už fungují naplno. Pokud ještě nemáte přístupové údaje UBY-WS, v kroku 4 na vás čeká připravená žádost pro cizineckou policii.",
			next:    "Jakmile údaje UBY-WS a IDUB doplníte, UbyHost začne hlášení za cizince odesílat automaticky za vás.",
			action:  "Nastavit UbyPort",
		},
	},
	"vi": {
		"lifecycle_no_property": {
			subject: "Thêm chỗ nghỉ đầu tiên vào UbyHost",
			heading: "Thêm chỗ nghỉ đầu tiên",
			intro:   "Hoàn tất chỗ nghỉ đầu tiên chỉ trong 2 phút. Bạn chỉ cần tên chỗ nghỉ, mã số doanh nghiệp IČO (chúng tôi tự điền từ ARES) và địa chỉ - chưa cần UbyPort hay lịch đặt phòng.",
			next:    "Ngay khi lưu chỗ nghỉ, bạn sẽ có liên kết đăng ký cho khách và sổ lưu trú. Bạn có thể kết nối lịch và UbyPort bất cứ lúc nào sau đó.",
			action:  "Hoàn tất chỗ nghỉ",
		},
		"lifecycle_no_calendar": {
			subject: "Kết nối lịch đặt phòng hoặc thêm lượt lưu trú đầu tiên",
			heading: "Kết nối lịch hoặc thêm lượt lưu trú",
			intro:   "Chỗ nghỉ của bạn đã sẵn sàng. Dán liên kết iCal từ Airbnb hoặc Booking.com để đồng bộ tự động, hoặc thêm lượt lưu trú thủ công.",
			next:    "Chỉ một bước ngắn để UbyHost theo dõi mọi lượt nhận phòng và không bỏ sót khách nào.",
			action:  "Thiết lập lịch",
		},
		"lifecycle_no_guest": {
			subject: "Lịch của bạn đang đồng bộ yên tĩnh, sẵn sàng bất cứ lúc nào",
			heading: "Sẵn sàng thử liên kết đăng ký cho khách chưa?",
			intro:   "Lịch đặt phòng của bạn đã kết nối và tự động đồng bộ lặng lẽ mà không gửi thông báo làm phiền khi chưa có khách nào đăng ký.",
			next:    "Bất cứ khi nào bạn muốn dùng thử, hãy dán liên kết đăng ký của chỗ nghỉ vào tin nhắn gửi khách. Khách tự điền thông tin trên điện thoại và UbyHost sẽ tự động khai báo thay bạn.",
			action:  "Mở liên kết cho khách",
		},
		"lifecycle_no_ubyport": {
			subject: "Bật tự động khai báo lên UbyPort",
			heading: "Tự động khai báo UbyPort đang chờ ở Bước 4",
			intro:   "Quy trình đăng ký khách và sổ lưu trú của bạn đã hoạt động đầy đủ. Nếu bạn chưa có tài khoản UBY-WS, bộ hồ sơ yêu cầu sẵn sàng đang chờ bạn ở Bước 4.",
			next:    "Ngay khi nhập tài khoản UBY-WS và mã IDUB, UbyHost sẽ tự động gửi khai báo khách nước ngoài thay bạn.",
			action:  "Thiết lập UbyPort",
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
	return c.BuildLifecycleForApartmentLang(kind, unsubscribeURL, lang, 0)
}

// BuildLifecycleForApartmentLang renders the onboarding tip in cs, en, or vi
// using mailnotify.RenderShell, deep-linking into the owner's first apartment
// setup step when firstAptID > 0.
func (c Config) BuildLifecycleForApartmentLang(kind, unsubscribeURL, lang string, firstAptID int64) (Content, error) {
	path, ok := actionPath(kind, firstAptID)
	if !ok {
		return Content{}, fmt.Errorf("%w %s", ErrKind, kind)
	}
	lang = mailnotify.NormaliseHostMailLanguage(lang)
	cp := copiesByLang[lang][kind]
	fc := footerByLang[lang]
	actionURL := c.appBaseURL() + path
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

// BuildLifecycle renders the English onboarding tip through mailnotify.RenderShell.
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
	footerSentence := &mailnotify.FooterSentence{
		Text: strings.NewReplacer(
			"%(name)s", c.OperatorName,
			"%(ico)s", c.OperatorICO,
			"%(address)s", c.OperatorAddress,
		).Replace(fc.footer),
		Links: map[string]mailnotify.FooterLinkRef{
			"unsubscribe": {Label: fc.unsubscribe, Href: unsubscribeURL},
			"privacy":     {Label: "", Href: c.PublicBaseURL + "/privacy?lang=" + lang},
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
