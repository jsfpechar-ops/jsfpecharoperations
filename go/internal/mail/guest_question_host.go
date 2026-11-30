package mail

import (
	"fmt"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
)

// GuestQuestionHostMail is guest_handoff.build_mail in the host's language.
type GuestQuestionHostMail struct {
	Subject string
	Text    string
	HTML    string
}

type guestQuestionCopy struct {
	pill    string
	subject string
	heading string
	intro   string
	action  string
	footer  string
}

var guestQuestionByLang = map[string]guestQuestionCopy{
	"en": {
		pill:    "Guest question",
		subject: "A guest at %s has a question for you",
		heading: "A guest has a question",
		intro:   "A guest at %s asked something your guest guide does not answer yet. Leon (AI) told the guest you will reply. Answer in UbyHost; the guest sees it on the guide page.",
		action:  "Answer the question",
		footer:  "You get this mail once per batch of open questions. Further questions wait for you in the app.",
	},
	"cs": {
		pill:    "Dotaz hosta",
		subject: "Host v ubytování %s má pro vás dotaz",
		heading: "Host má dotaz",
		intro:   "Host v ubytování %s se zeptal na něco, co zatím není v průvodci ubytováním. Leon (AI) hostovi napsal, že odpovíte. Odpovězte v UbyHostu a host uvidí odpověď přímo na stránce průvodce.",
		action:  "Odpovědět na dotaz",
		footer:  "Tento e-mail posíláme jednou za sadu otevřených dotazů. Další dotazy na vás čekají v aplikaci.",
	},
	"vi": {
		pill:    "Câu hỏi từ khách",
		subject: "Khách tại %s có câu hỏi cho bạn",
		heading: "Khách có một câu hỏi",
		intro:   "Một vị khách tại %s đã hỏi điều mà cẩm nang khách của bạn chưa trả lời. Leon (AI) đã báo khách rằng bạn sẽ phản hồi. Hãy trả lời trong UbyHost để khách thấy ngay trên trang hướng dẫn.",
		action:  "Trả lời câu hỏi",
		footer:  "Bạn nhận e-mail này một lần cho mỗi nhóm câu hỏi đang mở. Các câu hỏi tiếp theo sẽ hiển thị trong ứng dụng.",
	},
}

// BuildGuestQuestionHostMail renders the guest-question notice in English
// (kept for backwards compatibility with existing callers/tests).
func BuildGuestQuestionHostMail(publicBaseURL, propertyName, questionsURL string) GuestQuestionHostMail {
	return BuildGuestQuestionHostMailLang(publicBaseURL, "en", propertyName, questionsURL)
}

// BuildGuestQuestionHostMailLang renders the guest-question notice in the host's language (cs, en, vi).
func BuildGuestQuestionHostMailLang(publicBaseURL, lang, propertyName, questionsURL string) GuestQuestionHostMail {
	lang = mailnotify.NormaliseHostMailLanguage(lang)
	cp := guestQuestionByLang[lang]
	intro := fmt.Sprintf(cp.intro, propertyName)
	subject := fmt.Sprintf(cp.subject, propertyName)
	text := strings.Join([]string{
		intro,
		"",
		cp.action + ": " + questionsURL,
		"",
		"--",
		"UbyHost",
		cp.footer,
	}, "\n")
	blocks := []string{
		mailnotify.BlockStatusPill(cp.pill, "warning"),
		mailnotify.BlockHeading(cp.heading),
		mailnotify.BlockParagraph(intro, false),
		mailnotify.BlockActionButton(questionsURL, cp.action),
		mailnotify.BlockLink(questionsURL, mailnotify.HostLinkFallback(lang)),
	}
	html := mailnotify.RenderShell(mailnotify.RenderShellParams{
		Lang:          lang,
		Title:         propertyName,
		Preheader:     intro,
		PublicBaseURL: publicBaseURL,
		Blocks:        blocks,
		FooterLines:   []any{"UbyHost", cp.footer},
	})
	return GuestQuestionHostMail{Subject: subject, Text: text, HTML: html}
}
