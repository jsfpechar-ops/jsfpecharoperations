package staydetail

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

// TestSaveCancelEnqueuesPMSAvailability: cancelling from the stay page must
// reopen occupied nights on a Channex-mapped apartment.
func TestSaveCancelEnqueuesPMSAvailability(t *testing.T) {
	pool := saveDBPool(t)
	ctx := context.Background()
	at := saveTestNow()
	stamp := at.UTC().Format("2006-01-02T15:04:05") + "+00:00"
	tag := fmt.Sprintf("save-pms-%d", time.Now().UnixNano())
	var ownerID, aptID, resID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at)
		VALUES ($1, 'x', 'host', 1, 1, $2) RETURNING id`, tag, stamp).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	for j, doc := range []struct{ name, version string }{{"terms", "t1"}, {"privacy", "p1"}, {"dpa", "d1"}} {
		if _, err := pool.Exec(ctx, `INSERT INTO legal_acceptance (id, user_account_id, document, version, accepted_at, method)
			VALUES ($1, $2, $3, $4, $5, 'clickwrap')`, ownerID*10+int64(j), ownerID, doc.name, doc.version, stamp); err != nil {
			t.Fatal(err)
		}
	}
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, permalink_token, automation_mode, submit_after_hours, active, created_at)
		VALUES ($1, 'PMS Flat', $2, 'manual', 24, 1, $3) RETURNING id`, ownerID, tag, stamp).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO pms_property_map (apartment_id, owner_user_id, provider, external_property_id,
		   external_room_type_id, external_rate_plan_id, status, created_at, updated_at)
		 VALUES ($1, $2, 'channex', 'ext-save-p', 'ext-save-rt', 'ext-save-rp', 'active', $3, $3)`,
		aptID, ownerID, stamp); err != nil {
		t.Fatal(err)
	}
	d1 := at.UTC().AddDate(0, 0, 15).Format(time.DateOnly)
	d2 := at.UTC().AddDate(0, 0, 17).Format(time.DateOnly)
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, status, created_at, updated_at)
		VALUES ($1, 'manual', $2, $3, $4, 'active', $5, $5) RETURNING id`, aptID, tag, d1, d2, stamp).Scan(&resID); err != nil {
		t.Fatal(err)
	}

	rec := savePost(t, pool, ownerID, resID, map[string]string{"guest_email": "", "host_note": "", "status": "cancelled"})
	if rec.Code != 303 {
		t.Fatalf("cancel status %d, want 303; body=%s", rec.Code, rec.Body.String())
	}

	var payloadJSON string
	if err := pool.QueryRow(ctx,
		`SELECT payload_json FROM pms_ari_outbox WHERE owner_user_id = $1 AND apartment_id = $2 AND kind = 'availability' ORDER BY id DESC LIMIT 1`,
		ownerID, aptID,
	).Scan(&payloadJSON); err != nil {
		t.Fatalf("expected pms_ari_outbox row after stay cancel, got err=%v", err)
	}
	var updates []pms.AvailabilityUpdate
	if err := json.Unmarshal([]byte(payloadJSON), &updates); err != nil || len(updates) != 1 || updates[0].Availability != 1 {
		t.Fatalf("expected compressed availability=1 for cancelled %s..%s, got %s", d1, d2, payloadJSON)
	}
}
