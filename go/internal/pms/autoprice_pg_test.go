package pms

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestAutopriceMigrationAndEnqueueARIPG(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	var ownerID, aptID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('autoprice-pg@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Zizkov Loft', 1, 'ap-tok', '123456', '2026-01-01T00:00:00Z') RETURNING id`,
		ownerID,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}

	// Verify pms_autoprice_config & pms_autoprice_snapshot constraints from migration 00048.
	if _, err := pool.Exec(ctx, `INSERT INTO pms_autoprice_config (apartment_id, tenant_id, enabled, floor_czk, base_czk, ceiling_czk, preset)
		VALUES ($1, $2, true, 1800, 2500, 4500, 'balanced')`, aptID, ownerID); err != nil {
		t.Fatalf("insert pms_autoprice_config: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO pms_autoprice_snapshot (tenant_id, apartment_id, stay_date, price_czk, min_stay, reasons)
		VALUES ($1, $2, '2026-12-10', 2250, 1, '["Base 2,500","Last-minute <=7d -10%","Floor OK"]'::jsonb)`,
		ownerID, aptID); err != nil {
		t.Fatalf("insert pms_autoprice_snapshot: %v", err)
	}

	// EnqueueAutopriceARI writes compressed restrictions into pms_ari_outbox inside a tx.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	days := []DayPriceResult{
		{StayDate: "2026-12-10", PriceCZK: 2250, MinStay: 1},
		{StayDate: "2026-12-11", PriceCZK: 2250, MinStay: 1},
		{StayDate: "2026-12-12", PriceCZK: 2750, MinStay: 2},
	}
	err = EnqueueAutopriceARI(ctx, tx, ownerID, aptID, AutopriceARITarget{PropertyID: "chx-p1", RatePlanID: "chx-rp1"}, days, now)
	if err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("EnqueueAutopriceARI: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	var kind, payloadJSON string
	if err := pool.QueryRow(ctx, `SELECT kind, payload_json FROM pms_ari_outbox WHERE owner_user_id = $1 AND apartment_id = $2`, ownerID, aptID).Scan(&kind, &payloadJSON); err != nil {
		t.Fatalf("read pms_ari_outbox: %v", err)
	}
	if kind != ariKindRestr {
		t.Fatalf("outbox kind = %q, want %q", kind, ariKindRestr)
	}
	var updates []RestrictionUpdate
	if err := json.Unmarshal([]byte(payloadJSON), &updates); err != nil {
		t.Fatal(err)
	}
	// Adjacent identical days 12-10..12-11 compress into 1 range, plus 12-12 = 2 updates.
	if len(updates) != 2 || updates[0].DateFrom != "2026-12-10" || updates[0].DateTo != "2026-12-11" || *updates[0].Rate != 225000 {
		t.Fatalf("compressed updates = %+v", updates)
	}
}
