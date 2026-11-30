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
		intro:   "A guest at %s asked something not in your guide yet. Reply in UbyHost and they will see it right away.",
		action:  "Answer the question",
		footer:  "Sent once per batch of open questions.",
	},
	"cs": {
		pill:    "Dotaz hosta",
		subject: "Host v ubytování %s má pro vás dotaz",
		heading: "Host má dotaz",
		intro:   "Host v ubytování %s se zeptal na něco, co zatím není v průvodci. Odpovězte v UbyHostu a uvidí to hned na stránce.",
		action:  "Odpovědět na dotaz",
		footer:  "Posíláme jednou za sadu otevřených dotazů.",
	},
	"vi": {
		pill:    "Câu hỏi từ khách",
		subject: "Khách tại %s có câu hỏi cho bạn",
		heading: "Khách có một câu hỏi",
		intro:   "Khách tại %s vừa hỏi điều chưa có trong cẩm nang. Trả lời trong UbyHost để khách thấy ngay trên trang hướng dẫn.",
		action:  "Trả lời câu hỏi",
		footer:  "Gửi một lần cho mỗi nhóm câu hỏi đang mở.",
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
	}
	html := mailnotify.RenderShell(mailnotify.RenderShellParams{
		Lang:          lang,
		Title:         propertyName,
		Preheader:     intro,
		PublicBaseURL: publicBaseURL,
		Blocks:        blocks,
		FooterLines:   []any{"UbyHost", cp.footer},
		FallbackURL:   questionsURL,
		FallbackLabel: mailnotify.HostLinkFallback(lang),
	})
	return GuestQuestionHostMail{Subject: subject, Text: text, HTML: html}
}
