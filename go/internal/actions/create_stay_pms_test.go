package actions

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

// TestCreateStayEnqueuesPMSAvailability verifies against real migrated Postgres
// that creating a manual stay on a Channex-mapped apartment pushes availability=0
// for the occupied nights into pms_ari_outbox.
func TestCreateStayEnqueuesPMSAvailability(t *testing.T) {
	pool := actionsTestPool(t)
	ctx := context.Background()
	actionsSeedOwnersAndStays(t, pool)

	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)
	if _, err := pool.Exec(ctx,
		`INSERT INTO pms_property_map (apartment_id, owner_user_id, provider, external_property_id,
		   external_room_type_id, external_rate_plan_id, status, created_at, updated_at)
		 VALUES (11, 1, 'channex', 'ext-p11', 'ext-rt11', 'ext-rp11', 'active', $1, $1)`, ts,
	); err != nil {
		t.Fatal(err)
	}

	d1 := now.AddDate(0, 0, 15).Format(time.DateOnly)
	d2 := now.AddDate(0, 0, 17).Format(time.DateOnly)
	res, err := CreateStay(ctx, pool, Actor{Type: ActorHost, OwnerUserID: 1}, CreateStayInput{
		ApartmentID: 11,
		DateFrom:    d1,
		DateTo:      d2,
		GuestCount:  2,
	}, false)
	if err != nil {
		t.Fatalf("CreateStay failed: %v", err)
	}
	if res.Data.ReservationID <= 0 {
		t.Fatalf("expected positive reservation id, got %+v", res.Data)
	}

	var payloadJSON string
	if err := pool.QueryRow(ctx,
		`SELECT payload_json FROM pms_ari_outbox WHERE owner_user_id = 1 AND apartment_id = 11 AND kind = 'availability' ORDER BY id DESC LIMIT 1`,
	).Scan(&payloadJSON); err != nil {
		t.Fatalf("expected pms_ari_outbox row after CreateStay, got err=%v", err)
	}
	var updates []pms.AvailabilityUpdate
	if err := json.Unmarshal([]byte(payloadJSON), &updates); err != nil || len(updates) != 1 || updates[0].Availability != 0 {
		t.Fatalf("expected compressed availability=0 for %s..%s, got %s", d1, d2, payloadJSON)
	}
}
