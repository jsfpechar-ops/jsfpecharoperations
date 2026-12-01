package doorwire

import (
	"context"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/doorcodes"
)

func TestLiveConfirmationsBlocksDemoStayOutbox(t *testing.T) {
	ctx := context.Background()
	c, count := newConfirmations(t,
		fakeDoors{res: doorcodes.CompletionResult{Action: doorcodes.CompletionWithout}},
		fakeBilling{filled: 1, expected: intPtr(1)})
	exec(t, c.Pool, `UPDATE reservation SET source = 'demo' WHERE id = 501`)
	exec(t, c.Pool, claimedRow)

	if err := c.MaybeNotifyCompletion(ctx, 501, 21, false); err != nil {
		t.Fatalf("MaybeNotifyCompletion(demo): %v", err)
	}
	if n := count("completion:501:1"); n != 0 {
		t.Fatalf("demo stay enqueued %d completion mails, want 0", n)
	}

	// Direct enqueue call on a demo reservation must also refuse outbox insert.
	id, ok, err := c.enqueue(ctx, doorcodes.OutboxMail{
		Kind:           "completion",
		IdempotencyKey: "completion:demo:direct",
		ToEmail:        "guest@example.test",
		Subject:        "Demo",
		Payload:        map[string]any{"text": "hi"},
		ReservationID:  501,
		ApartmentID:    21,
		OwnerUserID:    1,
	})
	if err != nil {
		t.Fatalf("enqueue(demo): %v", err)
	}
	if ok || id != 0 {
		t.Fatalf("enqueue(demo) = (%d, %v), want (0, false)", id, ok)
	}
	if n := count("completion:demo:direct"); n != 0 {
		t.Fatalf("direct demo enqueue inserted %d rows, want 0", n)
	}
}
