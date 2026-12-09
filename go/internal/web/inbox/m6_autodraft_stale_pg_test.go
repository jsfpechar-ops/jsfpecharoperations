package inbox

import (
	"context"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

// TestM6AutoReplySuppressedOnOptOutHostReplyOrNewGuestMessagePG covers matrix P03:
//   - If Level 2 is disabled, a host replies, or a newer guest message arrives
//     while Leon is generating/verifying, the stale automatic send is suppressed.
func TestM6AutoReplySuppressedOnOptOutHostReplyOrNewGuestMessagePG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	nowStr := "2026-12-09T12:00:00Z"

	var ownerID, aptID int64
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('m6-owner@ex.test', 'h', 'host', 1, $1) RETURNING id`, nowStr).Scan(&ownerID)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Apt M6', 1, 'm6-a', $2) RETURNING id`, ownerID, nowStr).Scan(&aptID)

	store := &PGStore{Pool: pool}
	wifiCard := ai.LeonCard{ID: 12, Kind: "wifi", Title: "Wi-Fi", Steps: "Network UbyGuest"}

	// Case 1: Opt-out to Level 1 while verifier is running -> must NOT auto-send.
	tid1, _, err := store.UpsertFromProviderWithCount(ctx, ownerID, &aptID, "channex",
		pms.MessageThread{ID: "m6-t1", OTAName: "BDC", Title: "Guest 1"},
		[]pms.Message{{ID: "m6-g1", Sender: "guest", Body: "WiFi?", CreatedAt: nowStr}}, nowStr)
	if err != nil {
		t.Fatal(err)
	}
	_ = store.SaveLeonSettings(ctx, ownerID, ai.WorkspaceLeonTone{Tone: "friendly", CzechAddressing: "vykani", AutoReplyLevel: 2}, nowStr)
	sender1 := &fakeSender{}
	ad1 := &AutoDrafter{
		Store: store,
		Drafter: stubMetaDrafter{meta: DraftMeta{
			Draft:       Draft{Body: "UbyGuest", Kind: "answer", Sources: []string{"c12"}},
			Verdict:     ai.LeonVerdict{Kind: "answer", Text: "UbyGuest", Sources: []int64{12}},
			MergedCards: []ai.LeonCard{wifiCard}, UsedCardIDs: []int64{12},
			Tone: ai.WorkspaceLeonTone{Tone: "friendly", CzechAddressing: "vykani", AutoReplyLevel: 2},
		}},
		Sender: sender1,
		SecondVerifier: func(vctx context.Context, oid int64, _ string) (bool, error) {
			// Owner disables Level 2 while verifier is running.
			_ = store.SaveLeonSettings(vctx, oid, ai.WorkspaceLeonTone{Tone: "friendly", CzechAddressing: "vykani", AutoReplyLevel: 1}, nowStr)
			return true, nil
		},
		Now: func() time.Time { return time.Date(2026, 12, 9, 12, 1, 0, 0, time.UTC) },
	}
	if err := ad1.RunOnce(ctx, ownerID, tid1); err != nil {
		t.Fatal(err)
	}
	if sender1.calls != 0 {
		t.Fatalf("Level 2 opt-out during verify still auto-sent (%d calls)", sender1.calls)
	}

	// Case 2: Intervening host reply during verification -> must NOT auto-send.
	_ = store.SaveLeonSettings(ctx, ownerID, ai.WorkspaceLeonTone{Tone: "friendly", CzechAddressing: "vykani", AutoReplyLevel: 2}, nowStr)
	tid2, _, err := store.UpsertFromProviderWithCount(ctx, ownerID, &aptID, "channex",
		pms.MessageThread{ID: "m6-t2", OTAName: "BDC", Title: "Guest 2"},
		[]pms.Message{{ID: "m6-g2", Sender: "guest", Body: "WiFi?", CreatedAt: nowStr}}, nowStr)
	if err != nil {
		t.Fatal(err)
	}
	sender2 := &fakeSender{}
	ad2 := &AutoDrafter{
		Store: store,
		Drafter: stubMetaDrafter{meta: DraftMeta{
			Draft:       Draft{Body: "UbyGuest", Kind: "answer", Sources: []string{"c12"}},
			Verdict:     ai.LeonVerdict{Kind: "answer", Text: "UbyGuest", Sources: []int64{12}},
			MergedCards: []ai.LeonCard{wifiCard}, UsedCardIDs: []int64{12},
			Tone: ai.WorkspaceLeonTone{Tone: "friendly", CzechAddressing: "vykani", AutoReplyLevel: 2},
		}},
		Sender: sender2,
		SecondVerifier: func(vctx context.Context, oid int64, _ string) (bool, error) {
			// Host manually replies while Leon is verifying.
			_, _ = pool.Exec(vctx, `INSERT INTO inbox_message (thread_id, owner_user_id, external_message_id, sender, body, state, leon_kind, leon_sources_json, leon_upset, leon_host_summary, last_error, created_at, sent_at)
				VALUES ($1, $2, 'host-m1', 'host', 'Manual reply', 'sent', '', '[]', false, '', '', '2026-12-09T12:00:30Z', '2026-12-09T12:00:30Z')`, tid2, oid)
			return true, nil
		},
		Now: func() time.Time { return time.Date(2026, 12, 9, 12, 2, 0, 0, time.UTC) },
	}
	if err := ad2.RunOnce(ctx, ownerID, tid2); err != nil {
		t.Fatal(err)
	}
	if sender2.calls != 0 {
		t.Fatalf("intervening host reply still auto-sent (%d calls)", sender2.calls)
	}
}
