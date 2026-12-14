// Package mail renders the host mail sent when UbyPort does not take a batch,
// byte for byte as the Python code does.
//
// Port of App/app/mail_notify.py: build_submission_problem (594-692),
// _build_text (695-721), _button (724-738), _build_html (741-824) and the
// helpers they reach: _clamp_reason (114), _stay_label (208), _reason_text
// (214), the _block_* helpers (240-373), _footer_line_html (471-481), _shell
// (484-542), and validation.py parse_iso_date and fmt_date. The English strings
// are copied from host_i18n.STRINGS["en"]. The golden test in
// submission_problem_test.go compares every byte with App/tests/golden/mail.
package mail

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
)

// Stay is one reservation linked from the mail. PropertyName is the
// apartment's internal name; Python reads it per stay.
type Stay struct {
	ID           int64
	PropertyName string
	DateFrom     string
	DateTo       string
	Summary      string
}

// Content is the subject, text part and HTML part of one message.
type Content struct {
	Subject string
	Text    string
	HTML    string
}

// ErrLanguage is returned for every language except English. Python falls back
// to English for an unknown code; the port refuses instead.
var ErrLanguage = errors.New("mail: only lang en is ported")

const (
	colInk          = mailnotify.Ink
	colInkSecondary = mailnotify.InkSecondary
	colInkMuted     = mailnotify.InkMuted
	colCanvas       = mailnotify.Canvas
	colSurface      = mailnotify.Surface
	colLine         = mailnotify.Line
	colBrandAction  = mailnotify.BrandAction
	colBrandInk     = mailnotify.BrandInk
	colBrandSoft    = mailnotify.BrandSoft
	fontStack       = mailnotify.Font
	maxReasonChars  = 1000
)

// mail.submission_problem.subject
const strSubject = "UbyPort did not accept your report - %(property)s"

// mail.submission_problem.subject_transport
const strSubjectTransport = "Report for %(property)s not delivered yet: retrying automatically"

// mail.submission_problem.intro
const strIntro = "UbyPort did not take the guest report for %(property)s. Nothing from this attempt reached the register, so these guests are not declared yet."

// mail.submission_problem.intro_transport
const strIntroTransport = "UbyHost could not deliver the guest report for %(property)s to UbyPort. Nothing from this attempt reached the register, so these guests are not declared yet."

// mail.submission_problem.footer
const strFooter = "You are receiving this because a guest report for %(property)s was not accepted."

// mail.submission_problem.preheader
const strPreheader = "Nothing reached the register. Open the stay and send the report again."

// mail.submission_problem.preheader_transport
const strPreheaderTransport = "UbyHost will try again automatically. Nothing for you to do yet."

// mail.submission_problem.reason_label
const strReasonLabel = "What UbyPort reported"

// mail.submission_problem.reason_label_transport
const strReasonLabelTransport = "What happened"

// mail.submission_problem.next_label
const strNextLabel = "What to do next"

// mail.submission_problem.next_steps
const strNextSteps = "Open the stay, check the guest's nationality, date of birth and document number against their travel document, then send the report again."

// mail.submission_problem.next_steps_transport
const strNextStepsTransport = "Nothing to do now: UbyHost sends it again on the next run. If you get this e-mail again tomorrow, open the stay and send the report by hand."

// mail.submission_problem.next_transient
const strNextTransient = "An interrupted connection clears itself when the report is sent again. If the same record fails twice, check the data before sending again."

// mail.submission_problem.stays_label
const strStaysLabel = "Stays in this report"

// mail.submission_problem.action_dorucenka
const strActionDorucenka = "Open the report receipt (Doručenka)"

// mail.submission_problem.footer_support
const strFooterSupport = "Questions about UbyHost itself: support@ubyhost.com"

// mail.submission_problem.reason_transport
const strReasonTransport = "The connection to UbyPort failed before the report was delivered."

// mail.submission_problem.heading
const strHeading = "Your report was not accepted"

// mail.submission_problem.action_stay
const strActionStay = "Open the stay"

// mail.submission_problem.subject_answered
const strSubjectAnswered = "UbyPort answered with an error - %(property)s"

// mail.submission_problem.intro_answered
const strIntroAnswered = "UbyPort answered the guest report for %(property)s with an error. Nothing from this attempt was filed, so these guests are not declared yet."

// mail.submission_problem.preheader_answered
const strPreheaderAnswered = "UbyPort answered with an error. Nothing was filed."

// mail.submission_problem.next_steps_answered
const strNextStepsAnswered = "If automatic sending is on for this property, UbyHost sends the report again on its next run. If the same error comes back, contact UbyPort support with the property's IDUB and the time of this e-mail. Do not send them guest details."

// mail.submission_problem.next_steps_auth
const strNextStepsAuth = "Enter the UBY-WS password again in the property's police settings, then press Save and test connection. Automatic sending stays paused until then."

// mail.submission_problem.subject_unanswered (state "unanswered": the final notice)
const strSubjectUnanswered = "UbyPort has not answered your report - %(property)s"

// mail.submission_problem.intro_unanswered
const strIntroUnanswered = "UbyPort did not answer the guest report for %(property)s after 5 tries over about 20 hours. The guests are not confirmed as filed."

// mail.submission_problem.preheader_unanswered
const strPreheaderUnanswered = "UbyPort did not answer. Check whether the guests are there."

// mail.submission_problem.next_unanswered
const strNextUnanswered = "Check UbyPort. If the guests are missing there, file them by hand in UbyPort, or press the normal Send on the stay."

// preheaderSpacer is PREHEADER_SPACER: 40 repeats of a figure space, a
// zero-width no-break space and a combining grapheme joiner.
var preheaderSpacer = strings.Repeat("\u2007\ufeff\u034f", 40)

// isoDateRE is the strptime("%Y-%m-%d") pattern Python uses, anchored at both ends.
var isoDateRE = regexp.MustCompile(`^([0-9]{4})-(1[0-2]|0[1-9]|[1-9])-(3[01]|[12][0-9]|0[1-9]|[1-9]| [1-9])$`)

// esc is HTML escaping delegated to mailnotify.Esc.
func esc(s string) string {
	return mailnotify.Esc(s)
}

// fill is the "%" pass of host_i18n.lookup for the keys that take a property:
// %(property)s is replaced and %% becomes %. The generator refuses any other %.
func fill(tmpl, property string) string {
	parts := strings.Split(tmpl, "%(property)s")
	for i, p := range parts {
		parts[i] = strings.ReplaceAll(p, "%%", "%")
	}
	return strings.Join(parts, property)
}

// normaliseLanguage is host_i18n.normalise_language for the one ported language.
func normaliseLanguage(lang string) string {
	code := []rune(strings.ToLower(lang))
	if len(code) > 2 {
		code = code[:2]
	}
	if len(code) == 0 {
		return "en"
	}
	return string(code)
}

// fmtDate is validation.fmt_date: the first ten characters must parse as
// strptime("%Y-%m-%d"); anything else is returned unchanged.
func fmtDate(value string) string {
	prefix := []rune(value)
	if len(prefix) > 10 {
		prefix = prefix[:10]
	}
	m := isoDateRE.FindStringSubmatch(string(prefix))
	if m == nil {
		return value
	}
	year, _ := strconv.Atoi(m[1])
	month, _ := strconv.Atoi(m[2])
	day, _ := strconv.Atoi(strings.TrimSpace(m[3]))
	if year < 1 {
		return value
	}
	d := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	if d.Year() != year || int(d.Month()) != month || d.Day() != day {
		return value
	}
	return fmt.Sprintf("%02d.%02d.%d", day, month, year)
}

// stayLabel is _stay_label.
func stayLabel(s Stay) string {
	summary := strings.TrimSpace(s.Summary)
	dates := fmtDate(s.DateFrom) + " - " + fmtDate(s.DateTo)
	if summary != "" {
		return summary + " (" + dates + ")"
	}
	return dates
}

// clampReason is _clamp_reason: strip, cut at 1000 characters, rstrip, add an ellipsis.
func clampReason(reason string) string {
	text := strings.TrimSpace(reason)
	runes := []rune(text)
	if len(runes) <= maxReasonChars {
		return text
	}
	return strings.TrimRightFunc(string(runes[:maxReasonChars]), unicode.IsSpace) + "…"
}

// reasonLine is _reason_text.
func reasonLine(state, reason string, transport bool) string {
	if transport {
		return strReasonTransport
	}
	if detail := clampReason(reason); detail != "" {
		return detail
	}
	return state
}

func blockHeading(text string) string           { return mailnotify.BlockHeading(text) }
func blockParagraph(text string, m bool) string { return mailnotify.BlockParagraph(text, m) }
func blockSection(label, body string) string    { return mailnotify.BlockSection(label, body) }
func blockNote(label, body string) string       { return mailnotify.BlockNote(label, body) }
func button(url, label string) string           { return mailnotify.ActionButton(url, label) }
func blockButton(url, label string) string      { return mailnotify.BlockActionButton(url, label) }
func blockQuietLink(url, label string) string   { return mailnotify.BlockQuietLink(url, label) }

func shell(publicBaseURL, pageTitle, preheader string, blocks, footerLines []string) string {
	fl := make([]any, len(footerLines))
	for i, s := range footerLines {
		fl[i] = s
	}
	return mailnotify.RenderShell(mailnotify.RenderShellParams{
		PublicBaseURL: publicBaseURL,
		Lang:          "en",
		Title:         pageTitle,
		Preheader:     preheader,
		Blocks:        blocks,
		FooterLines:   fl,
	})
}

// msg holds the composed pieces both parts are built from.
type msg struct {
	publicBaseURL string
	propertyName  string
	transport     bool
	intro         string
	preheader     string
	reasonLabel   string
	reasonText    string
	nextLabel     string
	nextSteps     string
	nextTransient string
	staysLabel    string
	actionReceipt string
	footer        string
	footerSupport string
	stays         []Stay
	stayURLs      []string
	submissionURL string
}

// text is _build_text.
func (m msg) text() string {
	lines := []string{m.intro, "", m.reasonLabel + ":", m.reasonText, "", m.nextLabel + ":", m.nextSteps, "", m.nextTransient}
	if len(m.stays) > 0 {
		lines = append(lines, "", m.staysLabel+":")
		for i, s := range m.stays {
			lines = append(lines, "- "+stayLabel(s)+": "+m.stayURLs[i])
		}
	}
	if m.submissionURL != "" {
		lines = append(lines, "", m.actionReceipt+": "+m.submissionURL)
	}
	lines = append(lines, "", "--", "UbyHost", m.footer, m.footerSupport)
	return strings.Join(lines, "\n")
}

// html renders the submission-problem mail using the unified mailnotify.RenderShell.
func (m msg) html() string {
	oneStay := len(m.stays) == 1 && !m.transport
	var rows strings.Builder
	for i, s := range m.stays {
		stayLink := ""
		if !oneStay {
			stayLink = `<div style="padding:4px 0 0 0;"><a href="` + mailnotify.Esc(m.stayURLs[i]) +
				`" style="font:600 14px/1.4 ` + mailnotify.Font + `;color:` + mailnotify.BrandAction +
				`;text-decoration:underline;">` + mailnotify.Esc(strActionStay) + `</a></div>`
		}
		border := `border-bottom:1px solid ` + mailnotify.LineSoft + `;`
		if i == len(m.stays)-1 {
			border = ``
		}
		rows.WriteString(`<tr><td style="padding:10px 0;` + border + `">` +
			`<div style="font:700 15.5px/1.35 ` + mailnotify.Font + `;color:` + mailnotify.Ink + `;">` + mailnotify.Esc(stayLabel(s)) + `</div>` +
			`<div style="font:400 14px/1.45 ` + mailnotify.Font + `;color:` + mailnotify.InkSecondary + `;padding:2px 0 0 0;">` + mailnotify.Esc(s.PropertyName) + `</div>` +
			stayLink + `</td></tr>`)
	}

	tone := "urgent"
	pillLabel := "Action needed"
	if m.transport {
		tone = "warning"
		pillLabel = "Retrying automatically"
	}

	blocks := []string{
		mailnotify.BlockStatusPill(pillLabel, tone),
		mailnotify.BlockHeading(strHeading),
		mailnotify.BlockParagraph(m.intro, false),
		mailnotify.BlockCallout(m.reasonLabel, m.reasonText, tone),
		mailnotify.BlockSection(m.nextLabel, m.nextSteps),
	}
	if strings.TrimSpace(m.nextTransient) != "" {
		blocks = append(blocks, mailnotify.BlockFinePrint(m.nextTransient))
	}
	if len(m.stays) > 0 {
		blocks = append(blocks,
			`<tr><td style="padding:18px 28px 0 28px;">`+
				`<div style="font:700 11.5px/1.3 `+mailnotify.Font+`;color:`+mailnotify.InkMuted+`;text-transform:uppercase;letter-spacing:0.07em;border-bottom:1.5px solid `+mailnotify.Line+`;padding:0 0 6px 0;">`+mailnotify.Esc(m.staysLabel)+`</div>`+
				`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="border-collapse:collapse;">`+rows.String()+`</table>`+
				`</td></tr>`)
	}
	fallbackURL := ""
	if oneStay {
		blocks = append(blocks, mailnotify.BlockActionButton(m.stayURLs[0], strActionStay))
		fallbackURL = m.stayURLs[0]
		if m.submissionURL != "" {
			blocks = append(blocks, mailnotify.BlockQuietLink(m.submissionURL, m.actionReceipt))
		}
	} else if m.submissionURL != "" {
		blocks = append(blocks, mailnotify.BlockActionButton(m.submissionURL, m.actionReceipt))
		fallbackURL = m.submissionURL
	}

	return mailnotify.RenderShell(mailnotify.RenderShellParams{
		PublicBaseURL: m.publicBaseURL,
		Lang:          "en",
		Title:         m.propertyName,
		Preheader:     m.preheader,
		CategoryLabel: "UbyPort",
		Blocks:        blocks,
		FooterLines:   []any{m.footer, m.footerSupport},
		FallbackURL:   fallbackURL,
		FallbackLabel: mailnotify.HostLinkFallback("en"),
	})
}

// BuildSubmissionProblem composes the subject, text and HTML of one report.
//
// appBaseURL is UBYHOST_APP_BASE_URL, or UBYHOST_PUBLIC_BASE_URL when that is
// unset; publicBaseURL is UBYHOST_PUBLIC_BASE_URL. Both come without a trailing
// slash. The logo uses publicBaseURL and the links use appBaseURL, as in Python.
// submissionID 0 means no submission link, as in Python.
func BuildSubmissionProblem(appBaseURL, publicBaseURL, lang, propertyName, state, reason string, transport bool, stays []Stay, submissionID int64, cause string) (Content, error) {
	if normaliseLanguage(lang) != "en" {
		return Content{}, ErrLanguage
	}
	if transport {
		reason = faultReason(cause, reason)
	}
	subject, intro, preheader := strSubject, strIntro, strPreheader
	reasonLabel, nextSteps := strReasonLabel, strNextSteps
	if transport {
		subject, intro, preheader = strSubjectTransport, strIntroTransport, strPreheaderTransport
		reasonLabel, nextSteps = strReasonLabelTransport, strNextStepsTransport
	}
	// UbyPort answered (fault, HTTP 4xx, redirect, login refused): the
	// connection worked, so the mail must not say it failed (A1).
	answered := transport && (cause == "fault" || cause == "http4xx" || cause == "redirect" || cause == "auth")
	if answered {
		subject, intro, preheader = strSubjectAnswered, strIntroAnswered, strPreheaderAnswered
		reasonLabel, nextSteps = strReasonLabel, strNextStepsAnswered
		if cause == "auth" {
			nextSteps = strNextStepsAuth
		}
	}
	nextTransient := strNextTransient
	if state == "unanswered" {
		subject, intro, preheader = strSubjectUnanswered, strIntroUnanswered, strPreheaderUnanswered
		nextSteps = strNextUnanswered
		nextTransient = ""
	}
	m := msg{
		publicBaseURL: publicBaseURL,
		propertyName:  propertyName,
		transport:     transport,
		intro:         fill(intro, propertyName),
		preheader:     preheader,
		reasonLabel:   reasonLabel,
		reasonText:    reasonLine(state, reason, transport && !answered),
		nextLabel:     strNextLabel,
		nextSteps:     nextSteps,
		nextTransient: nextTransient,
		staysLabel:    strStaysLabel,
		actionReceipt: strActionDorucenka,
		footer:        fill(strFooter, propertyName),
		footerSupport: strFooterSupport,
		stays:         stays,
	}
	if submissionID != 0 {
		m.submissionURL = appBaseURL + "/submissions/" + strconv.FormatInt(submissionID, 10)
	}
	for _, s := range stays {
		m.stayURLs = append(m.stayURLs, appBaseURL+"/reservations/"+strconv.FormatInt(s.ID, 10))
	}
	return Content{
		Subject: fill(subject, propertyName),
		Text:    m.text(),
		HTML:    m.html(),
	}, nil
}
