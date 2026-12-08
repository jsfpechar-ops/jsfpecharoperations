package inbox

import (
	"context"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

// TestUpsertFromProviderDoesNotReconcileHistoricalIdenticalTextMessage verifies
// against real migrated Postgres 17 that:
//  1. A historical provider message with identical text (sent 1h earlier) NEVER
//     falsely marks a newer unresolved unknown_outcome send as sent.
//  2. An already-stored external_message_id cannot reconcile a second send.
//  3. A genuinely new provider host message (timestamp >= local attempt, unused
//     external_message_id) DOES reconcile the unknown_outcome row cleanly.
func TestUpsertFromProviderDoesNotReconcileHistoricalIdenticalTextMessage(t *testing.T) {
	pool := inboxTestPool(t)
	ctx := context.Background()
	var ownerID, aptID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('rec-test@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Rec Flat', 1, 'tok-rec', '111111', '2026-01-01T00:00:00Z') RETURNING id`, ownerID,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}

	store := PGStore{Pool: pool}
	thread := pms.MessageThread{ID: "ext-thr-1", PropertyID: "ext-p1", OTAName: "Airbnb", Title: "Guest"}

	// Seed an initial sync with historical host message "Check-in is at 15:00" at 10:00 UTC.
	thrID, err := store.UpsertFromProvider(ctx, ownerID, &aptID, "channex", thread, []pms.Message{
		{ID: "ext-old-1", Sender: "host", Body: "Check-in is at 15:00", CreatedAt: "2026-12-08T10:00:00Z"},
	}, "2026-12-08T10:00:05Z")
	if err != nil {
		t.Fatal(err)
	}

	// Simulate a new outbound send at 11:00 UTC with the EXACT SAME text that ended in unknown_outcome.
	var uncertainID int64
	if err := pool.QueryRow(ctx, `INSERT INTO inbox_message (
		thread_id, owner_user_id, external_message_id, sender, body, state,
		leon_kind, leon_sources_json, leon_upset, leon_host_summary, last_error, created_at, sent_at
	) VALUES ($1, $2, '', 'leon', 'Check-in is at 15:00', 'unknown_outcome', 'answer', '[]', false, '', '', '2026-12-08T11:00:00Z', NULL)
	RETURNING id`, thrID, ownerID).Scan(&uncertainID); err != nil {
		t.Fatal(err)
	}

	// 1. Re-syncing the older historical message (ext-old-1 at 10:00Z) or another older message
	//    (ext-old-2 at 10:30Z) MUST NOT mark uncertainID (11:00Z) as sent!
	if _, err := store.UpsertFromProvider(ctx, ownerID, &aptID, "channex", thread, []pms.Message{
		{ID: "ext-old-1", Sender: "host", Body: "Check-in is at 15:00", CreatedAt: "2026-12-08T10:00:00Z"},
		{ID: "ext-old-2", Sender: "host", Body: "Check-in is at 15:00", CreatedAt: "2026-12-08T10:30:00Z"},
	}, "2026-12-08T11:01:00Z"); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := pool.QueryRow(ctx, `SELECT state FROM inbox_message WHERE id = $1`, uncertainID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "unknown_outcome" {
		t.Fatalf("historical identical-text message falsely resolved newer send: state=%q, want unknown_outcome", state)
	}

	// 2. A genuinely new provider host message at 11:00:02Z with unused external_message_id DOES reconcile it!
	if _, err := store.UpsertFromProvider(ctx, ownerID, &aptID, "channex", thread, []pms.Message{
		{ID: "ext-new-3", Sender: "host", Body: "Check-in is at 15:00", CreatedAt: "2026-12-08T11:00:02Z"},
	}, "2026-12-08T11:02:00Z"); err != nil {
		t.Fatal(err)
	}
	var extID string
	if err := pool.QueryRow(ctx, `SELECT state, external_message_id FROM inbox_message WHERE id = $1`, uncertainID).Scan(&state, &extID); err != nil {
		t.Fatal(err)
	}
	if state != "sent" || extID != "ext-new-3" {
		t.Fatalf("matching new provider message did not reconcile: state=%q extID=%q, want sent/ext-new-3", state, extID)
	}
}
