package ical

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

// TestSyncICalPMSAvailabilityEnqueuesOutbox verifies against real migrated
// Postgres 17 that iCal stay creation pushes effective availability=0 into
// pms_ari_outbox for a Channex-mapped apartment.
func TestSyncICalPMSAvailabilityEnqueuesOutbox(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	var ownerID, aptID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('ical-pms@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'iCal PMS Flat', 1, 'tok-ical-pms', '111111', '2026-01-01T00:00:00Z') RETURNING id`, ownerID,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)
	if _, err := pool.Exec(ctx,
		`INSERT INTO pms_property_map (apartment_id, owner_user_id, provider, external_property_id,
		   external_room_type_id, external_rate_plan_id, status, created_at, updated_at)
		 VALUES ($1, $2, 'channex', 'ext-ical-p1', 'ext-ical-rt1', 'ext-ical-rp1', 'active', $3, $3)`,
		aptID, ownerID, ts,
	); err != nil {
		t.Fatal(err)
	}

	d1 := now.AddDate(0, 0, 12).Format(time.DateOnly)
	d2 := now.AddDate(0, 0, 14).Format(time.DateOnly)
	if _, err := pool.Exec(ctx,
		`INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, status, created_at, updated_at)
		 VALUES ($1, 'ical', 'ical-uid-1', $2, $3, 'active', $4, $4)`,
		aptID, d1, d2, ts,
	); err != nil {
		t.Fatal(err)
	}

	syncICalPMSAvailability(ctx, pool, aptID, [][2]string{{d1, d2}})

	var payloadJSON string
	if err := pool.QueryRow(ctx,
		`SELECT payload_json FROM pms_ari_outbox WHERE owner_user_id = $1 AND apartment_id = $2 AND kind = 'availability' ORDER BY id DESC LIMIT 1`,
		ownerID, aptID,
	).Scan(&payloadJSON); err != nil {
		t.Fatalf("expected pms_ari_outbox row after iCal sync, got err=%v", err)
	}
	var updates []pms.AvailabilityUpdate
	if err := json.Unmarshal([]byte(payloadJSON), &updates); err != nil || len(updates) != 1 || updates[0].Availability != 0 {
		t.Fatalf("expected compressed availability=0 for %s..%s, got %s", d1, d2, payloadJSON)
	}
}
