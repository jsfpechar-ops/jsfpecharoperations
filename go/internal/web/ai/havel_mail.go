package ai

// havel_mail.go: the support mail Havel sends to UbyHost, the port of
// mail_notify.build_havel_support and mail_notify.havel_support (lines
// 2972-3014). The markup is the shell of go/internal/mail/submission_problem.go
// (mail_notify._shell), copied here because that package keeps it private.
//
// The mail carries what the host typed into the support form and the host's
// last four messages, so the operator can answer. It is queued in email_outbox
// and sent by the mail job; nothing is sent from the request.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ubyport"
)

// HavelSupportInput is what havel_support is given.
type HavelSupportInput struct {
	UserID       int64
	AccountEmail string
	Workspace    string
	Lang         string
	Page         string
	Summary      string
	Note         string
	Turns        []string
}

// havelOperatorEmail is config.OPERATOR_EMAIL.
func havelOperatorEmail(env HavelEnv) string {
	if v := strings.TrimSpace(env.Get("UBYHOST_OPERATOR_EMAIL", "")); v != "" {
		return v
	}
	return "support@ubyhost.com"
}

func havelOneLine(s string) string { return strings.Join(havelFields(s), " ") }

// HavelBuildSupportMail is mail_notify.build_havel_support. The mail is in
// English (HOST_MAIL_LANGUAGE): the operator reads it.
func HavelBuildSupportMail(env HavelEnv, in HavelSupportInput) (subject, text, html string) {
	t := func(key string, params map[string]any) string { return havelCatalog.T("en", key, params) }
	name := in.Workspace
	if name == "" {
		name = in.AccountEmail
	}
	subject = t("mail.havel_support.subject", map[string]any{"workspace": havelClip(havelOneLine(name), 80)})
	heading := t("mail.havel_support.heading", nil)
	intro := t("mail.havel_support.intro", nil)
	dash := func(s string) string {
		if s == "" {
			return "-"
		}
		return s
	}
	type fact struct{ label, value string }
	facts := []fact{
		{t("mail.havel_support.account", nil), dash(in.AccountEmail)},
		{t("mail.havel_support.workspace", nil), dash(in.Workspace)},
		{t("mail.havel_support.language", nil), in.Lang},
		{t("mail.havel_support.page", nil), dash(in.Page)},
		{t("mail.havel_support.summary", nil), dash(in.Summary)},
		{t("mail.havel_support.note", nil), dash(in.Note)},
	}
	for i, turn := range in.Turns {
		facts = append(facts, fact{t("mail.havel_support.turn", map[string]any{"n": i + 1}), turn})
	}
	footer := []string{"UbyHost", t("mail.workspace_deletion.footer", map[string]any{"support": havelOperatorEmail(env)})}
	lines := []string{intro, ""}
	for _, f := range facts {
		lines = append(lines, f.label+": "+f.value)
	}
	lines = append(lines, "", "--")
	lines = append(lines, footer...)
	text = strings.Join(lines, "\n")

	metaRows := []mailnotify.PanelRow{
		{Label: facts[0].label, Value: facts[0].value},
		{Label: facts[1].label, Value: facts[1].value},
		{Label: facts[2].label, Value: facts[2].value},
		{Label: facts[3].label, Value: facts[3].value},
	}
	blocks := []string{
		mailnotify.BlockStatusPill("Host support", "info"),
		mailnotify.BlockHeading(heading),
		mailnotify.BlockParagraph(intro, false),
		mailnotify.BlockActionPanel("", metaRows, nil, ""),
		mailnotify.BlockCallout(facts[4].label, facts[4].value, "info"),
		mailnotify.BlockCallout(facts[5].label, facts[5].value, "info"),
	}
	for _, f := range facts[6:] {
		blocks = append(blocks, mailnotify.BlockFact(f.label, f.value))
	}
	footerAny := make([]any, len(footer))
	for i, s := range footer {
		footerAny[i] = s
	}
	html = mailnotify.RenderShell(mailnotify.RenderShellParams{
		PublicBaseURL: hostweb.PublicBase(env.Getenv),
		Lang:          "en",
		Title:         heading,
		Preheader:     intro,
		CategoryLabel: "Support",
		Blocks:        blocks,
		FooterLines:   footerAny,
	})
	return subject, text, html
}

// havelMailOn is mail.mail_enabled: the backend is console or ses.
func havelMailOn(env HavelEnv) bool {
	switch strings.ToLower(strings.TrimSpace(env.Get("UBYHOST_MAIL_BACKEND", ""))) {
	case "console", "ses":
		return true
	}
	return false
}

// HavelSupportKey is the idempotency key of mail_notify.havel_support: the
// same text twice in one ISO week is one mail.
func HavelSupportKey(userID int64, summary, note string, at time.Time) string {
	sum := sha256.Sum256([]byte(summary + "\n" + note))
	year, week := at.ISOWeek()
	return fmt.Sprintf("havel-support-%d-%d-%02d-%s", userID, year, week, hex.EncodeToString(sum[:])[:16])
}

// EnqueueSupport is mail_notify.havel_support: the mail to the operator goes
// into email_outbox (kind havel_support). It reports whether a row exists; mail
// switched off or an address that does not normalise queue nothing.
func (s HavelStore) EnqueueSupport(ctx context.Context, in HavelSupportInput, at time.Time) (bool, error) {
	subject, text, html := HavelBuildSupportMail(s.Env, in)
	if !havelMailOn(s.Env) {
		return false, nil
	}
	to := ubyport.NormaliseEmail(havelOperatorEmail(s.Env))
	if to == "" {
		return false, nil
	}
	payload := `{"text": ` + ubyport.PyString(text) + `, "html": ` + ubyport.PyString(html) + `, "lang": "en"}`
	id, err := ubyport.EnqueueMail(ctx, s.Pool, ubyport.OutboxMail{
		Kind: "havel_support", Key: HavelSupportKey(in.UserID, in.Summary, in.Note, at), To: to, Subject: subject, Payload: payload,
	})
	return id != 0, err
}
