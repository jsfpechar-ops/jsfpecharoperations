package mail

import (
	"context"
	"log/slog"
	"strings"
)

// SendDirect sends a plain-text operational email directly via SES v2 (or logs
// in console mode), bypassing email_outbox and the background job queue.
// Designed for the in-process deadline/queue-stall watchdog (T4) so a stalled
// queue cannot suppress an emergency escalation. Enforces the same fail-closed
// deployment allowlist as obSendSES.
func (c Config) SendDirect(ctx context.Context, to, subject, body string) (string, error) {
	addr := obNormaliseEmail(to)
	if addr == "" {
		return "", obConfigErr("direct send recipient address is invalid")
	}
	subj := strings.TrimSpace(subject)
	if subj == "" {
		return "", obConfigErr("direct send subject is empty")
	}
	switch c.Backend {
	case BackendDisabled:
		return "", obConfigErr("mail backend is disabled")
	case BackendConsole:
		slog.Info("direct mail (console)", "to", MaskEmail(addr), "subject", subj)
		return "console-direct", nil
	case BackendSES:
		if c.From == "" {
			return "", obConfigErr("UBYHOST_MAIL_FROM is required for SES sending.")
		}
		if c.Deployment != "production" && !c.AllowsRecipient(addr) {
			return "", obConfigErr("SES recipient is not in UBYHOST_MAIL_ALLOWLIST")
		}
		req := sesRequest{
			FromEmailAddress: c.DisplayFrom(),
			Destination:      sesDestination{ToAddresses: []string{addr}},
			Content: sesContent{
				Simple: &sesSimple{
					Subject: sesData{Data: subj, Charset: "UTF-8"},
					Body:    sesBody{Text: sesData{Data: body, Charset: "UTF-8"}},
				},
			},
		}
		return c.sesSend(ctx, req)
	default:
		return "", obConfigErr("unsupported mail backend")
	}
}
