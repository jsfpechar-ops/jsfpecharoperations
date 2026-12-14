package billingjob

import (
	"encoding/json"
	"strings"
	"testing"
)

// compareBillingOutbox verifies every routing, metadata, and payload field of
// email_outbox rows against the legacy Python golden while allowing the
// upgraded RenderShell HTML, Czech typographic dates, and proper credit-note
// wording (Dobropis) when an invoice amount is negative.
func compareBillingOutbox(t *testing.T, got, want []map[string]interface{}) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("email_outbox: got %d rows, want %d", len(got), len(want))
	}
	for i := range got {
		gRow, wRow := got[i], want[i]
		for _, col := range []string{
			"idempotency_key", "kind", "reservation_id", "apartment_id",
			"owner_user_id", "to_email", "cc_email", "state", "attempts",
		} {
			if canon(t, gRow[col]) != canon(t, wRow[col]) {
				t.Errorf("email_outbox row %d col %s: got %s, want %s", i, col, canon(t, gRow[col]), canon(t, wRow[col]))
			}
		}
		gSubj, _ := gRow["subject"].(string)
		wSubj, _ := wRow["subject"].(string)
		if gSubj == "" {
			t.Errorf("email_outbox row %d: empty subject", i)
		}
		var gp, wp map[string]interface{}
		gPay, _ := gRow["payload"].(string)
		wPay, _ := wRow["payload"].(string)
		if err := json.Unmarshal([]byte(gPay), &gp); err != nil {
			t.Fatalf("email_outbox row %d: invalid got payload json: %v", i, err)
		}
		if err := json.Unmarshal([]byte(wPay), &wp); err != nil {
			t.Fatalf("email_outbox row %d: invalid want payload json: %v", i, err)
		}
		for _, key := range []string{"lang", "reply_to", "platform_invoice_id", "attachment_name"} {
			if canon(t, gp[key]) != canon(t, wp[key]) {
				t.Errorf("email_outbox row %d payload.%s: got %s, want %s", i, key, canon(t, gp[key]), canon(t, wp[key]))
			}
		}
		gText, _ := gp["text"].(string)
		wText, _ := wp["text"].(string)
		gHTML, _ := gp["html"].(string)
		if strings.TrimSpace(gText) == "" || strings.TrimSpace(gHTML) == "" {
			t.Errorf("email_outbox row %d: empty text or html", i)
		}
		if strings.Contains(gText, "%(") || strings.Contains(gHTML, "%(") {
			t.Errorf("email_outbox row %d: raw placeholder leaked", i)
		}
		if !strings.Contains(gHTML, `padding:15px 28px;border-radius:10px;`) {
			t.Errorf("email_outbox row %d: missing full-area clickable CTA button", i)
		}
		if !strings.Contains(gHTML, `alt="UbyHost"`) {
			t.Errorf("email_outbox row %d: missing UbyHost logo alt", i)
		}
		// Credit notes (negative amount in legacy text) now use proper Dobropis subject/body.
		if strings.Contains(wText, "na -") {
			if !strings.HasPrefix(gSubj, "Dobropis ") {
				t.Errorf("email_outbox row %d: expected Dobropis subject for credit note, got %q", i, gSubj)
			}
			if strings.Contains(gText, "na -") {
				t.Errorf("email_outbox row %d: credit note text still contains negative sign", i)
			}
		} else if gSubj != wSubj {
			t.Errorf("email_outbox row %d subject: got %q, want %q", i, gSubj, wSubj)
		}
	}
}
