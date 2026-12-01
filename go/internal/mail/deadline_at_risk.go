package mail

import (
	"strconv"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
)

const (
	strDigestSubject        = "Filing watchdog: stays at risk (%(count)s)"
	strDigestSubjectUnknown = "Filing watchdog: stays at risk (%(count)s), without guest details (%(unknown)s)"
	strDigestHeading        = "Stays that may miss the police deadline"
	strDigestIntro          = "Each stay below has foreign guests that UbyPort has not accepted yet, and its deadline is less than 24 hours away or has passed. This digest is sent at most every 3 days while any stay is at risk."
	strDigestColWorkspace   = "Workspace"
	strDigestColProperty    = "Property"
	strDigestColArrival     = "Arrival"
	strDigestColDeadline    = "Deadline"
	strDigestColUnfiled     = "Not filed"
	strDigestMore           = "And %(count)s more stays."
	strDigestFooter         = "Sent to UBYHOST_OPERATOR_EMAIL by the deadline job. It contains no guest names."
	strDigestUnknownHeading = "Stays without guest details (status unknown)"
	strDigestUnknownIntro   = "No guest is entered for these stays. The arrival has passed and the deadline is less than 24 hours away or has passed. If the guests are Czech citizens nothing has to be reported, so these stays do not set the filing heartbeat to failed."

	// DeadlineDigestMaxRows is DEADLINE_DIGEST_MAX_ROWS: the rest are counted.
	DeadlineDigestMaxRows = 50
)

type riskCopy struct {
	pill              string
	subject           string
	preheader         string
	heading           string
	intro             string
	propertyLabel     string
	arrivalLabel      string
	unfiledLabel      string
	deadlineLabel     string
	nextLabel         string
	nextSteps         string
	manualLabel       string
	manual            string
	action            string
	footer            string
	noGuestsSubject   string
	noGuestsPreheader string
	noGuestsHeading   string
	noGuestsIntro     string
	noGuestsNext      string
	noGuestsFooter    string
}

var riskByLang = map[string]riskCopy{
	"en": {
		pill:              "Deadline at risk",
		subject:           "Not reported to the police yet: %(property)s, deadline %(deadline)s",
		preheader:         "Guests not filed with UbyPort yet: %(count)s",
		heading:           "This stay may miss its police deadline",
		intro:             "%(property)s, arrival %(arrival)s: foreign guests of this stay are not reported to the police yet. The deadline is %(deadline)s.",
		propertyLabel:     "Property",
		arrivalLabel:      "Arrival",
		unfiledLabel:      "Guests not filed yet",
		deadlineLabel:     "Deadline",
		nextLabel:         "What to do next",
		nextSteps:         "Open the stay, complete what is missing and send it.",
		manualLabel:       "If UbyHost cannot file in time",
		manual:            "Sign in to the UbyPort web application with your own access, enter the guests by hand and keep the receipt. Then open the stay in UbyHost and choose \"I filed this stay by hand in UbyPort\", so UbyHost never sends it again. The duty to report stays with you as the host.",
		action:            "Open the stay",
		footer:            "You get this e-mail once per stay, when its police deadline is less than 24 hours away or has passed and the stay is still not reported.",
		noGuestsSubject:   "No guest details yet: %(property)s, police deadline %(deadline)s",
		noGuestsPreheader: "UbyHost cannot tell whether this stay must be reported.",
		noGuestsHeading:   "No guest details for this stay yet",
		noGuestsIntro:     "%(property)s, arrival %(arrival)s: no guest details are entered yet, so UbyHost cannot tell whether the stay must be reported to the police. If any guest is not a Czech citizen, the deadline is %(deadline)s.",
		noGuestsNext:      "Open the stay and enter the guests, or send the guest link again. If all guests are Czech citizens, enter them for the house book; nothing has to be reported.",
		noGuestsFooter:    "You get this e-mail once per stay, when the guests have arrived, the police deadline is less than 24 hours away or has passed, and no guest details are entered yet.",
	},
	"cs": {
		pill:              "Blíží se lhůta hlášení",
		subject:           "Ještě nenahlášeno policii: %(property)s, lhůta %(deadline)s",
		preheader:         "Hosté ještě nejsou odeslaní do UbyPortu: %(count)s",
		heading:           "U tohoto pobytu hrozí promeškání lhůty pro hlášení policii",
		intro:             "%(property)s, příjezd %(arrival)s: zahraniční hosté z tohoto pobytu zatím nejsou nahlášeni policii. Lhůta končí %(deadline)s.",
		propertyLabel:     "Ubytování",
		arrivalLabel:      "Příjezd",
		unfiledLabel:      "Nenahlášení hosté",
		deadlineLabel:     "Lhůta",
		nextLabel:         "Co udělat dál",
		nextSteps:         "Otevřete pobyt, doplňte chybějící údaje a hlášení odešlete.",
		manualLabel:       "Pokud UbyHost nestihne hlášení odeslat včas",
		manual:            "Přihlaste se do webové aplikace UbyPort svým přístupem, zadejte hosty ručně a uložte si potvrzení. Pak pobyt otevřete v UbyHostu a zvolte „Tento pobyt jsem nahlásil(a) ručně v UbyPortu“, aby ho UbyHost znovu neodesílal. Povinnost hlášení zůstává na vás jako na ubytovateli.",
		action:            "Otevřít pobyt",
		footer:            "Tento e-mail posíláme jednou za pobyt, když do zákonné lhůty zbývá méně než 24 hodin nebo už uplynula a pobyt stále není nahlášený.",
		noGuestsSubject:   "Chybí údaje o hostech: %(property)s, lhůta %(deadline)s",
		noGuestsPreheader: "UbyHost neví, jestli se tento pobyt musí hlásit policii.",
		noGuestsHeading:   "U tohoto pobytu zatím nejsou žádné údaje o hostech",
		noGuestsIntro:     "%(property)s, příjezd %(arrival)s: u pobytu nejsou zadaní žádní hosté, takže UbyHost neví, zda je nutné ho hlásit policii. Pokud je některý z hostů cizinec, lhůta končí %(deadline)s.",
		noGuestsNext:      "Otevřete pobyt a zadejte hosty, nebo jim znovu pošlete registrační odkaz. Pokud jsou všichni hosté občané ČR, zapište je pro domovní knihu; policii se nic nehlásí.",
		noGuestsFooter:    "Tento e-mail posíláme jednou za pobyt, když hosté už dorazili, do zákonné lhůty zbývá méně než 24 hodin nebo už uplynula a chybí údaje o hostech.",
	},
	"vi": {
		pill:              "Sắp quá hạn khai báo",
		subject:           "Chưa khai báo công an: %(property)s, hạn %(deadline)s",
		preheader:         "Số khách chưa gửi tới UbyPort: %(count)s",
		heading:           "Lượt lưu trú này có thể quá hạn khai báo công an",
		intro:             "%(property)s, nhận phòng %(arrival)s: khách nước ngoài của lượt này chưa được khai báo công an. Hạn chót là %(deadline)s.",
		propertyLabel:     "Chỗ nghỉ",
		arrivalLabel:      "Ngày đến",
		unfiledLabel:      "Khách chưa khai báo",
		deadlineLabel:     "Hạn khai báo",
		nextLabel:         "Bước tiếp theo",
		nextSteps:         "Mở lượt lưu trú, bổ sung thông tin còn thiếu và gửi khai báo.",
		manualLabel:       "Nếu UbyHost không kịp gửi đúng hạn",
		manual:            "Hãy đăng nhập trực tiếp ứng dụng web UbyPort bằng tài khoản của bạn, nhập thông tin khách thủ công và lưu biên nhận. Sau đó mở lượt lưu trú trong UbyHost và chọn \"Tôi đã khai báo thủ công trong UbyPort\" để tránh gửi trùng. Trách nhiệm khai báo vẫn thuộc về chủ chỗ nghỉ.",
		action:            "Mở lượt lưu trú",
		footer:            "Bạn nhận e-mail này một lần cho mỗi lượt lưu trú khi còn dưới 24 giờ trước hạn khai báo công an hoặc đã quá hạn mà vẫn chưa khai báo.",
		noGuestsSubject:   "Chưa có thông tin khách: %(property)s, hạn %(deadline)s",
		noGuestsPreheader: "UbyHost chưa xác định được lượt này có cần khai báo hay không.",
		noGuestsHeading:   "Chưa có thông tin khách cho lượt lưu trú này",
		noGuestsIntro:     "%(property)s, nhận phòng %(arrival)s: chưa có thông tin khách nào nên UbyHost chưa biết lượt này có cần khai báo công an không. Nếu có khách nước ngoài, hạn chót là %(deadline)s.",
		noGuestsNext:      "Mở lượt lưu trú để nhập thông tin khách hoặc gửi lại liên kết đăng ký cho khách. Nếu tất cả khách là công dân Séc, hãy ghi vào sổ lưu trú; không cần khai báo công an.",
		noGuestsFooter:    "Bạn nhận e-mail này một lần cho mỗi lượt lưu trú khi khách đã nhận phòng, hạn khai báo còn dưới 24 giờ hoặc đã qua mà vẫn chưa có thông tin khách.",
	},
}

// DigestRow is one stay of the operator digest, already formatted: Arrival is
// DD.MM.YYYY and Deadline is "DD.MM.YYYY HH:MM".
type DigestRow struct {
	Workspace string
	Property  string
	Arrival   string
	Deadline  string
	Unfiled   int
}

func sub(tmpl string, pairs ...string) string {
	return strings.NewReplacer(pairs...).Replace(tmpl)
}

// blockFact is _block_fact.
func blockFact(label, value string) string {
	return `<tr><td style="padding:20px 24px 0 24px;"><div style="font:600 14px/1.4 ` + fontStack +
		`;color:` + colInk + `;padding:0 0 6px 0;">` + esc(label) + `</div>` +
		`<div style="font:400 15px/1.5 ` + fontStack + `;color:` + colInk + `;">` + esc(value) + `</div>` +
		`</td></tr>`
}

// blockLink is _block_link: the full address under a button.
func blockLink(url, label string) string {
	return `<tr><td style="padding:14px 24px 0 24px;"><div style="font:400 13px/1.6 ` + fontStack +
		`;color:` + colInkMuted + `;">` + esc(label) + `</div>` +
		`<div style="font:400 13px/1.6 ` + fontStack + `;color:` + colInkSecondary +
		`;word-break:break-all;"><a href="` + esc(url) + `" style="color:` + colBrandAction +
		`;text-decoration:underline;">` + esc(url) + `</a></div></td></tr>`
}

// blockTable is _block_table.
func blockTable(header []string, rows [][]string) string {
	cell := "padding:6px 8px;border-bottom:1px solid " + colLine + ";text-align:left;"
	var head, body strings.Builder
	for _, h := range header {
		head.WriteString(`<th style="` + cell + `font:600 13px/1.4 ` + fontStack + `;color:` + colInk + `;">` + esc(h) + `</th>`)
	}
	for _, row := range rows {
		body.WriteString("<tr>")
		for _, v := range row {
			body.WriteString(`<td style="` + cell + `font:400 13px/1.4 ` + fontStack + `;color:` + colInkSecondary + `;">` + esc(v) + `</td>`)
		}
		body.WriteString("</tr>")
	}
	return `<tr><td style="padding:20px 24px 0 24px;">` +
		`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" ` +
		`border="0" style="border-collapse:collapse;">` +
		`<tr>` + head.String() + `</tr>` + body.String() + `</table></td></tr>`
}

// BuildDeadlineAtRisk keeps Python golden parity for the existing English-only
// filing watchdog callers/tests; localized callers should use BuildDeadlineAtRiskLang.
func BuildDeadlineAtRisk(publicBaseURL, lang, propertyName, arrival, deadline string, unfiled int, stayURL string, noGuests bool) (Content, error) {
	if normaliseLanguage(lang) != "en" {
		return Content{}, ErrLanguage
	}
	cp := riskByLang["en"]
	subject, preheader, heading, intro := cp.subject, cp.preheader, cp.heading, cp.intro
	nextSteps, footer := cp.nextSteps, cp.footer
	if noGuests {
		subject, preheader, heading, intro = cp.noGuestsSubject, cp.noGuestsPreheader, cp.noGuestsHeading, cp.noGuestsIntro
		nextSteps, footer = cp.noGuestsNext, cp.noGuestsFooter
	}
	count := strconv.Itoa(unfiled)
	subject = sub(subject, "%(property)s", propertyName, "%(deadline)s", deadline)
	preheader = sub(preheader, "%(count)s", count)
	intro = sub(intro, "%(property)s", propertyName, "%(arrival)s", arrival, "%(deadline)s", deadline)
	facts := [][2]string{{cp.propertyLabel, propertyName}, {cp.arrivalLabel, arrival}}
	if !noGuests {
		facts = append(facts, [2]string{cp.unfiledLabel, count})
	}
	facts = append(facts, [2]string{cp.deadlineLabel, deadline})

	blocks := []string{
		blockHeading(heading),
		blockParagraph(intro, false),
		blockButton(stayURL, cp.action),
		blockLink(stayURL, mailnotify.HostLinkFallback("en")),
	}
	for _, f := range facts {
		blocks = append(blocks, blockFact(f[0], f[1]))
	}
	blocks = append(blocks, blockSection(cp.nextLabel, nextSteps), blockNote(cp.manualLabel, cp.manual))

	lines := []string{intro, ""}
	for _, f := range facts {
		lines = append(lines, f[0]+": "+f[1])
	}
	lines = append(lines,
		"",
		cp.nextLabel+": "+nextSteps,
		"",
		cp.manualLabel+": "+cp.manual,
		"",
		cp.action+": "+stayURL,
		"",
		"--",
		"UbyHost",
		footer,
	)
	return Content{
		Subject: subject,
		Text:    strings.Join(lines, "\n"),
		HTML:    shell(publicBaseURL, propertyName, preheader, blocks, []string{"UbyHost", footer}),
	}, nil
}

// BuildDeadlineAtRiskLang builds the host's warning that a stay may miss its
// police deadline, localized in cs, en, or vi via the unified mailnotify.RenderShell.
func BuildDeadlineAtRiskLang(publicBaseURL, lang, propertyName, arrival, deadline string, unfiled int, stayURL string, noGuests bool) (Content, error) {
	lang = mailnotify.NormaliseHostMailLanguage(lang)
	cp := riskByLang[lang]
	subject, preheader, heading, intro := cp.subject, cp.preheader, cp.heading, cp.intro
	nextSteps, footer := cp.nextSteps, cp.footer
	if noGuests {
		subject, preheader, heading, intro = cp.noGuestsSubject, cp.noGuestsPreheader, cp.noGuestsHeading, cp.noGuestsIntro
		nextSteps, footer = cp.noGuestsNext, cp.noGuestsFooter
	}
	count := strconv.Itoa(unfiled)
	subject = sub(subject, "%(property)s", propertyName, "%(deadline)s", deadline)
	preheader = sub(preheader, "%(count)s", count)
	intro = sub(intro, "%(property)s", propertyName, "%(arrival)s", arrival, "%(deadline)s", deadline)
	facts := []mailnotify.PanelRow{{Label: cp.propertyLabel, Value: propertyName}, {Label: cp.arrivalLabel, Value: arrival}}
	if !noGuests {
		facts = append(facts, mailnotify.PanelRow{Label: cp.unfiledLabel, Value: count})
	}
	facts = append(facts, mailnotify.PanelRow{Label: cp.deadlineLabel, Value: deadline})

	blocks := []string{
		mailnotify.BlockStatusPill(cp.pill, "urgent"),
		mailnotify.BlockHeading(heading),
		mailnotify.BlockParagraph(intro, false),
		mailnotify.BlockActionPanel("", facts, &mailnotify.PanelAction{URL: stayURL, Label: cp.action}, ""),
		blockSection(cp.nextLabel, nextSteps),
		mailnotify.BlockFinePrint(cp.manualLabel + ": " + cp.manual),
	}

	lines := []string{intro, ""}
	for _, f := range facts {
		lines = append(lines, f.Label+": "+f.Value)
	}
	lines = append(lines,
		"",
		cp.nextLabel+": "+nextSteps,
		"",
		cp.manualLabel+": "+cp.manual,
		"",
		cp.action+": "+stayURL,
		"",
		"--",
		"UbyHost",
		footer,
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
			FooterLines:   []any{"UbyHost", footer},
			FallbackURL:   stayURL,
			FallbackLabel: mailnotify.HostLinkFallback(lang),
		}),
	}, nil
}

func digestSection(rows []DigestRow, withUnfiled bool) ([]string, [][]string, string) {
	header := []string{strDigestColWorkspace, strDigestColProperty, strDigestColArrival, strDigestColDeadline}
	if withUnfiled {
		header = append(header, strDigestColUnfiled)
	}
	shown := rows
	if len(shown) > DeadlineDigestMaxRows {
		shown = shown[:DeadlineDigestMaxRows]
	}
	var out [][]string
	for _, r := range shown {
		values := []string{r.Workspace, r.Property, r.Arrival, r.Deadline}
		if withUnfiled {
			values = append(values, strconv.Itoa(r.Unfiled))
		}
		out = append(out, values)
	}
	more := ""
	if hidden := len(rows) - len(shown); hidden > 0 {
		more = sub(strDigestMore, "%(count)s", strconv.Itoa(hidden))
	}
	return header, out, more
}

// BuildDeadlineDigest is the operator's English digest of every stay at risk
// across all workspaces, without guest names.
func BuildDeadlineDigest(publicBaseURL, lang string, stays, unknown []DigestRow) (Content, error) {
	if normaliseLanguage(lang) != "en" {
		return Content{}, ErrLanguage
	}
	var subject string
	if len(unknown) > 0 {
		subject = sub(strDigestSubjectUnknown, "%(count)s", strconv.Itoa(len(stays)), "%(unknown)s", strconv.Itoa(len(unknown)))
	} else {
		subject = sub(strDigestSubject, "%(count)s", strconv.Itoa(len(stays)))
	}
	blocks := []string{blockHeading(strDigestHeading)}
	var lines []string
	if len(stays) > 0 {
		header, rows, more := digestSection(stays, true)
		blocks = append(blocks, blockParagraph(strDigestIntro, false), blockTable(header, rows))
		if more != "" {
			blocks = append(blocks, blockParagraph(more, true))
		}
		lines = append(lines, strDigestIntro, "", strings.Join(header, " | "))
		for _, r := range rows {
			lines = append(lines, strings.Join(r, " | "))
		}
		if more != "" {
			lines = append(lines, "", more)
		}
	}
	if len(unknown) > 0 {
		header, rows, more := digestSection(unknown, false)
		blocks = append(blocks,
			blockHeading(strDigestUnknownHeading),
			blockParagraph(strDigestUnknownIntro, false),
			blockTable(header, rows))
		if more != "" {
			blocks = append(blocks, blockParagraph(more, true))
		}
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, strDigestUnknownHeading, strDigestUnknownIntro, "", strings.Join(header, " | "))
		for _, r := range rows {
			lines = append(lines, strings.Join(r, " | "))
		}
		if more != "" {
			lines = append(lines, "", more)
		}
	}
	lines = append(lines, "", "--", "UbyHost", strDigestFooter)
	preheader := strDigestUnknownIntro
	if len(stays) > 0 {
		preheader = strDigestIntro
	}
	return Content{
		Subject: subject,
		Text:    strings.Join(lines, "\n"),
		HTML:    shell(publicBaseURL, strDigestHeading, preheader, blocks, []string{"UbyHost", strDigestFooter}),
	}, nil
}
