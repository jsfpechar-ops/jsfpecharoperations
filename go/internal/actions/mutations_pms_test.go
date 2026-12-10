package actions

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

// TestCancelStayEnqueuesPMSAvailability: MCP/Havel cancel_stay must reopen
// occupied nights on Channex-mapped apartments (mutations.CancelStay, #1451).
func TestCancelStayEnqueuesPMSAvailability(t *testing.T) {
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
	d1 := now.AddDate(0, 0, 20).Format(time.DateOnly)
	d2 := now.AddDate(0, 0, 23).Format(time.DateOnly)
	if _, err := pool.Exec(ctx,
		`UPDATE reservation SET date_from = $1, date_to = $2, status = 'active' WHERE id = 101`, d1, d2,
	); err != nil {
		t.Fatal(err)
	}

	_, err := CancelStay(ctx, pool, Actor{Type: ActorMCP, OwnerUserID: 1, GrantID: "grant-pms"}, 101, false)
	if err != nil {
		t.Fatalf("CancelStay: %v", err)
	}

	var payloadJSON string
	if err := pool.QueryRow(ctx,
		`SELECT payload_json FROM pms_ari_outbox WHERE owner_user_id = 1 AND apartment_id = 11 AND kind = 'availability' ORDER BY id DESC LIMIT 1`,
	).Scan(&payloadJSON); err != nil {
		t.Fatalf("expected pms_ari_outbox row after CancelStay, got err=%v", err)
	}
	var updates []pms.AvailabilityUpdate
	if err := json.Unmarshal([]byte(payloadJSON), &updates); err != nil || len(updates) != 1 || updates[0].Availability != 1 {
		t.Fatalf("expected availability=1 after cancel %s..%s, got %s", d1, d2, payloadJSON)
	}
}

// TestUpdateStayDateChangeEnqueuesPMSAvailability: shifting stay dates must
// sync both freed and newly occupied nights (#1451 UpdateStay path).
func TestUpdateStayDateChangeEnqueuesPMSAvailability(t *testing.T) {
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
	d1 := now.AddDate(0, 0, 25).Format(time.DateOnly)
	d2 := now.AddDate(0, 0, 28).Format(time.DateOnly)
	if _, err := pool.Exec(ctx,
		`UPDATE reservation SET date_from = $1, date_to = $2, status = 'active' WHERE id = 101`, d1, d2,
	); err != nil {
		t.Fatal(err)
	}

	newFrom := now.AddDate(0, 0, 26).Format(time.DateOnly)
	newTo := now.AddDate(0, 0, 29).Format(time.DateOnly)
	if _, err := UpdateStay(ctx, pool, Actor{Type: ActorHost, OwnerUserID: 1, ActorUsername: "host-a"},
		UpdateStayInput{ReservationID: 101, DateFrom: newFrom, DateTo: newTo}, false); err != nil {
		t.Fatalf("UpdateStay: %v", err)
	}

	var payloadJSON string
	if err := pool.QueryRow(ctx,
		`SELECT payload_json FROM pms_ari_outbox WHERE owner_user_id = 1 AND apartment_id = 11 AND kind = 'availability' ORDER BY id DESC LIMIT 1`,
	).Scan(&payloadJSON); err != nil {
		t.Fatalf("expected pms_ari_outbox row after UpdateStay, got err=%v", err)
	}
	var updates []pms.AvailabilityUpdate
	if err := json.Unmarshal([]byte(payloadJSON), &updates); err != nil || len(updates) == 0 {
		t.Fatalf("expected availability payload after date change, got %s", payloadJSON)
	}
	foundBlocked := false
	for _, u := range updates {
		if u.Availability == 0 {
			foundBlocked = true
		}
	}
	if !foundBlocked {
		t.Fatalf("date change should keep at least one night at availability=0, got %s", payloadJSON)
	}
}
