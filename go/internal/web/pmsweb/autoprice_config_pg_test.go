package pmsweb

import (
	"context"
	"testing"
	"time"
)

func TestPGAutopriceConfigStoreRoundTripAndIsolationPG(t *testing.T) {
	pool := adminActionsPool(t)
	ctx := context.Background()
	store := PGAutopriceConfigStore{Pool: pool}

	var ownerID, otherID, aptID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('ap-owner@example.test', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('ap-other@example.test', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&otherID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Letna Flat', 1, 'letna-ap', '123456', '2026-01-01T00:00:00Z') RETURNING id`,
		ownerID,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}

	// Default when unconfigured.
	def, err := store.GetAutopriceConfig(ctx, aptID, ownerID)
	if err != nil || def.Enabled || def.Preset != AutopricePresetBalanced {
		t.Fatalf("default config = %+v err=%v", def, err)
	}

	// Save + overwrite upsert.
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	want := AutopriceConfig{Enabled: true, FloorCZK: 1600, BaseCZK: 2400, CeilingCZK: 4200, Preset: AutopricePresetMaxOccupancy}
	if err := store.SaveAutopriceConfig(ctx, aptID, ownerID, want, now); err != nil {
		t.Fatalf("save 1: %v", err)
	}
	want.Preset = AutopricePresetMaxRate
	want.CeilingCZK = 5000
	if err := store.SaveAutopriceConfig(ctx, aptID, ownerID, want, now.Add(time.Minute)); err != nil {
		t.Fatalf("save 2: %v", err)
	}
	got, err := store.GetAutopriceConfig(ctx, aptID, ownerID)
	if err != nil || got != want {
		t.Fatalf("loaded = %+v err=%v, want %+v", got, err, want)
	}

	// Cross-tenant write must fail and leave owner's config untouched.
	if err := store.SaveAutopriceConfig(ctx, aptID, otherID, DefaultAutopriceConfig(), now); err == nil {
		t.Fatal("cross-tenant SaveAutopriceConfig succeeded, want error")
	}
	still, err := store.GetAutopriceConfig(ctx, aptID, ownerID)
	if err != nil || still != want {
		t.Fatalf("config after cross-tenant attempt = %+v, want %+v", still, want)
	}
}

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
	if _, err := pool.Exec(ctx,
		`INSERT INTO inbox_message (thread_id, owner_user_id, external_message_id, sender, body, state, created_at, sent_at)
		 VALUES ($1, $2, 'm-ac', 'leon', 'Secret Body', 'sent', $3, $3)`, threadID, owner, recent); err != nil {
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

	rows, err := (pgAdminHealthSource{Pool: pool}).Rows(ctx, now)
	if err != nil {
		t.Fatalf("pgAdminHealthSource.Rows: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows len = %d, want 1", len(rows))
	}
	r := rows[0]
	if r.LeonAutoSent7d != 1 || r.LeonEscalated7d != 1 || r.LeonCorrected7d != 1 || r.OTAOAuthErrors != 1 {
		t.Fatalf("counters = %+v, want all 1", r)
	}
}
