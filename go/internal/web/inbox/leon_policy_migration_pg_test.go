package inbox

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigration00049DownHandlesFlatWithoutWorkspaceRowPG(t *testing.T) {
	pool := inboxTestPool(t)
	ctx := context.Background()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "migrations_pg", "00049_leon_policy_topic_inherit.sql"))
	if err != nil {
		t.Fatal(err)
	}
	_, down, ok := strings.Cut(string(raw), "-- +goose Down")
	if !ok {
		t.Fatal("00049 has no Down section")
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)

	var ownerID, aptID int64
	if err := tx.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('leon-down-owner@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Down flat', 1, 'leon-down-tok', '123456', '2026-01-01T00:00:00Z') RETURNING id`,
		ownerID,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO leon_autonomy_policy (owner_user_id, apartment_id, mode, wifi_checkin, house_rules,
			early_late, extensions_pricing, cleaner_maintenance, complaints_refunds, confidence, quiet_start, quiet_end, updated_at)
		 VALUES ($1, $2, 'suggest', 'inherit', 'inherit', 'inherit', 'inherit', 'inherit', 'escalate', 'inherit', '22:00', '07:30', '2026-12-11T00:00:00Z')`,
		ownerID, aptID,
	); err != nil {
		t.Fatal(err)
	}

	if _, err := tx.Exec(ctx, down); err != nil {
		t.Fatalf("00049 down with a flat that has no workspace row: %v", err)
	}

	var wifi, rules, early, ext, clean, confidence string
	if err := tx.QueryRow(ctx,
		`SELECT wifi_checkin, house_rules, early_late, extensions_pricing, cleaner_maintenance, confidence
		   FROM leon_autonomy_policy WHERE owner_user_id = $1 AND apartment_id = $2`,
		ownerID, aptID,
	).Scan(&wifi, &rules, &early, &ext, &clean, &confidence); err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string]string{
		"wifi_checkin": wifi, "house_rules": rules, "early_late": early,
		"extensions_pricing": ext, "cleaner_maintenance": clean, "confidence": confidence,
	} {
		if got == "inherit" {
			t.Fatalf("%s still inherit after down", name)
		}
	}
	if wifi != "suggest" || confidence != "strict" {
		t.Fatalf("fallback values wifi_checkin=%q confidence=%q, want suggest and strict", wifi, confidence)
	}
}
