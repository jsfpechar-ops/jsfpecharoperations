package pmsweb

import (
	"context"
	"testing"
	"time"
)

func TestPGAdminHealthSourceLoadsLeonAndOTACountersPG(t *testing.T) {
	pool := adminActionsPool(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	recent := now.Add(-24 * time.Hour).Format(time.RFC3339)
	owner := adminActionsUser(t, pool, "admin-counters-host")

	var aptID, threadID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Admin Counter Flat', 1, 'ac-tok', '123456', $2) RETURNING id`, owner, recent,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO pms_workspace (owner_user_id, provider, external_group_id, created_at, updated_at)
		 VALUES ($1, 'channex', 'grp-ac', $2, $2)`, owner, recent); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO pms_property_map (apartment_id, owner_user_id, provider, external_property_id, external_room_type_id, external_rate_plan_id, status, created_at, updated_at)
		 VALUES ($1, $2, 'channex', 'p-ac', 'rt-ac', 'rp-ac', 'error', $3, $3)`, aptID, owner, recent); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO inbox_thread (owner_user_id, apartment_id, provider, external_thread_id, channel_name, guest_display_name, last_message_at, created_at, updated_at)
		 VALUES ($1, $2, 'channex', 'thr-ac', 'Airbnb', 'Secret Name', $3, $3, $3) RETURNING id`, owner, aptID, recent,
	).Scan(&threadID); err != nil {
		t.Fatal(err)
	}
	// F14: admin counters read send_actor recorded at dispatch, not today's policy.
	if _, err := pool.Exec(ctx,
		`INSERT INTO inbox_message (thread_id, owner_user_id, external_message_id, sender, body, state, send_actor, created_at, sent_at)
		 VALUES ($1, $2, 'm-ac', 'leon', 'Secret Body', 'sent', 'leon_auto', $3, $3)`, threadID, owner, recent); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO agent_exception (owner_user_id, apartment_id, code, dedupe_key, severity, created_at, updated_at)
		 VALUES ($1, $2, 'pms_channel_reconnect', 'dk-ac', 'critical', $3, $3)`, owner, aptID, recent); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO leon_correction_log (owner_user_id, apartment_id, topic, action, created_at)
		 VALUES ($1, $2, 'wifi_checkin', 'guide_saved', $3)`, owner, aptID, recent); err != nil {
		t.Fatal(err)
	}

	if _, err := pool.Exec(ctx,
		`INSERT INTO inbox_message (thread_id, owner_user_id, external_message_id, sender, body, state, leon_kind, leon_sources_json, leon_upset, leon_host_summary, last_error, created_at, sent_at)
		 VALUES ($1, $2, '', 'leon', '', 'draft', 'ask_host', '[]', false, 'Host summary', '', $3, NULL),
		        ($1, $2, '', 'leon', 'Secret Body', 'draft', 'answer', '[]', false, '', '', $3, NULL)`, threadID, owner, recent); err != nil {
		t.Fatal(err)
	}

	rows, err := (pgAdminHealthSource{Pool: pool}).Rows(ctx, now)
	if err != nil {
		t.Fatalf("pgAdminHealthSource.Rows: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows len = %d, want 1", len(rows))
	}
	r := rows[0]
	if r.LeonAutoSent7d != 1 || r.LeonEscalated7d != 1 || r.LeonCorrected7d != 1 || r.OTAOAuthErrors != 1 || r.AgentExceptions7d != 1 {
		t.Fatalf("counters = %+v, want auto=1 escalated=1 corrected=1 reconnect=1 agent_exceptions=1", r)
	}
}
