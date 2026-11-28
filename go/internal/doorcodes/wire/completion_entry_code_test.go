package doorwire

import (
	"context"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/doorcodes"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mail"
)

func TestCompletionEntryPayloadUsesEncryptedMarkers(t *testing.T) {
	ctx := context.Background()
	c, _ := newConfirmations(t, fakeDoors{res: doorcodes.CompletionResult{Action: doorcodes.CompletionWithout}},
		fakeBilling{filled: 1, expected: intPtr(1)})
	exec(t, c.Pool, claimedRow)
	pool := c.Pool
	exec(t, pool, `UPDATE apartment SET lock_id = 'lock1', guide_external_url = 'https://www.notion.so/page' WHERE id = 21`)
	enc, err := keys(t).EncryptField("GATE01")
	if err != nil {
		t.Fatal(err)
	}
	exec(t, pool, `INSERT INTO apartment_entry_code (apartment_id, position, code_type, custom_label, code_enc, created_at, updated_at)
		VALUES (21, 1, 'gate', '', $1, NOW(), NOW())`, enc)
	if err := c.MaybeNotifyCompletion(ctx, 501, 21, false); err != nil {
		t.Fatal(err)
	}
	var payload string
	if err := pool.QueryRow(ctx, `SELECT payload::text FROM email_outbox WHERE idempotency_key = 'completion:501:1'`).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if !containsAll(payload, mail.EntryCodePayloadKey(1), "entry_code_enc_1") {
		t.Fatalf("payload %s", payload)
	}
	for _, bad := range []string{"GATE01", "{{entry_code_1}}"} {
		if contains(payload, bad) {
			t.Fatalf("outbox must not contain %q", bad)
		}
	}
	var body string
	if err := pool.QueryRow(ctx, `SELECT payload->>'html' FROM email_outbox WHERE idempotency_key = 'completion:501:1'`).Scan(&body); err != nil {
		t.Fatal(err)
	}
	if !contains(body, "{{entry_code_1}}") {
		t.Fatalf("marker in html body %s", body)
	}
}

func contains(s, sub string) bool { return len(sub) > 0 && len(s) >= len(sub) && index(s, sub) >= 0 }
func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !contains(s, sub) {
			return false
		}
	}
	return true
}
func index(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
