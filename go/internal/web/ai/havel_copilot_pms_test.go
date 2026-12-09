package ai

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

func TestHavelCreateAndCancelStayEnqueuePMSAvailability(t *testing.T) {
	pool := havelExecFixtures(t)
	ctx := context.Background()
	ts := time.Now().UTC().Format(time.RFC3339)
	if _, err := pool.Exec(ctx,
		`INSERT INTO pms_property_map (apartment_id, owner_user_id, provider, external_property_id,
		   external_room_type_id, external_rate_plan_id, status, created_at, updated_at)
		 VALUES (11, 1, 'channex', 'ext-havel-p', 'ext-havel-rt', 'ext-havel-rp', 'active', $1, $1)`, ts,
	); err != nil {
		t.Fatal(err)
	}

	d1 := time.Now().UTC().AddDate(0, 0, 20).Format(time.DateOnly)
	d2 := time.Now().UTC().AddDate(0, 0, 22).Format(time.DateOnly)
	created := executeOneStep(ctx, pool, 1, "prop-pms", "create_stay",
		map[string]any{"property_id": int64(11), "date_from": d1, "date_to": d2, "summary": "PMS guest"},
		"", ts)
	if !created.OK {
		t.Fatalf("create_stay failed: %+v", created)
	}

	var createPayload string
	if err := pool.QueryRow(ctx,
		`SELECT payload_json FROM pms_ari_outbox WHERE owner_user_id = 1 AND apartment_id = 11 AND kind = 'availability' ORDER BY id DESC LIMIT 1`,
	).Scan(&createPayload); err != nil {
		t.Fatalf("expected outbox row after Havel create_stay, got err=%v", err)
	}
	var createdUpdates []pms.AvailabilityUpdate
	if err := json.Unmarshal([]byte(createPayload), &createdUpdates); err != nil || len(createdUpdates) != 1 || createdUpdates[0].Availability != 0 {
		t.Fatalf("create_stay left nights open: %s", createPayload)
	}

	rid, _ := created.Data["reservation_id"].(int64)
	if rid <= 0 {
		t.Fatalf("create_stay missing reservation_id: %+v", created.Data)
	}
	cancelled := executeOneStep(ctx, pool, 1, "prop-pms", "cancel_stay",
		map[string]any{"reservation_id": rid}, "", ts)
	if !cancelled.OK {
		t.Fatalf("cancel_stay failed: %+v", cancelled)
	}

	var cancelPayload string
	if err := pool.QueryRow(ctx,
		`SELECT payload_json FROM pms_ari_outbox WHERE owner_user_id = 1 AND apartment_id = 11 AND kind = 'availability' ORDER BY id DESC LIMIT 1`,
	).Scan(&cancelPayload); err != nil {
		t.Fatalf("expected outbox row after Havel cancel_stay, got err=%v", err)
	}
	var cancelledUpdates []pms.AvailabilityUpdate
	if err := json.Unmarshal([]byte(cancelPayload), &cancelledUpdates); err != nil || len(cancelledUpdates) != 1 || cancelledUpdates[0].Availability != 1 {
		t.Fatalf("cancel_stay left nights blocked: %s", cancelPayload)
	}
}
