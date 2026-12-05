package briefing

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func briefingTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	name := fmt.Sprintf("ubyhost_go_briefing_%d", time.Now().UnixNano())
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		admin.Close(ctx)
		t.Fatal(err)
	}
	admin.Close(ctx)
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), base)
		if err != nil {
			return
		}
		defer c.Close(context.Background())
		_, _ = c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	})
	cfg, err := pgxpool.ParseConfig(base)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	files, _ := filepath.Glob("../../../App/migrations_pg/*.sql")
	sort.Strings(files)
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		up := string(raw)
		if i := strings.Index(up, "-- +goose Up"); i >= 0 {
			up = up[i+len("-- +goose Up"):]
		}
		if i := strings.Index(up, "-- +goose Down"); i >= 0 {
			up = up[:i]
		}
		if _, err := pool.Exec(ctx, up); err != nil {
			t.Fatalf("%s: %v", filepath.Base(f), err)
		}
	}
	return pool
}

func TestBuildDailyBriefingArrivalReservationURL(t *testing.T) {
	pool := briefingTestPool(t)
	ctx := context.Background()
	stamp := "2026-12-03T09:00:00+00:00"
	now := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)

	var ownerID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at, email)
VALUES ('brief-host', 'x', 'host', 1, 1, $1, 'brief@example.test') RETURNING id`, stamp).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	var entityID int64
	if err := pool.QueryRow(ctx, `INSERT INTO legal_entity (name, owner_user_id, created_at, contact_email)
VALUES ('Brief Entity', $1, $2, 'brief@example.test') RETURNING id`, ownerID, stamp).Scan(&entityID); err != nil {
		t.Fatal(err)
	}
	var aptID int64
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, legal_entity_id, internal_name, created_at)
VALUES ($1, $2, 'Brief flat', $3) RETURNING id`, ownerID, entityID, stamp).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	var resID int64
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, uid, date_from, date_to, status, created_at, updated_at)
VALUES ($1, 'brief-res-1', '2026-12-04', '2026-12-06', 'active', $2, $2) RETURNING id`, aptID, stamp).Scan(&resID); err != nil {
		t.Fatal(err)
	}

	brief, err := BuildDailyBriefing(ctx, pool, ownerID, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(brief.ArrivalsNext48h) == 0 {
		t.Fatal("expected at least one arrival in the next 48h window")
	}
	wantURL := fmt.Sprintf("/reservations/%d", resID)
	if brief.ArrivalsNext48h[0].URL != wantURL {
		t.Errorf("arrival URL = %q, want %q", brief.ArrivalsNext48h[0].URL, wantURL)
	}
	if brief.ArrivalsNext48h[0].ReservationID != resID {
		t.Errorf("ReservationID = %d, want %d", brief.ArrivalsNext48h[0].ReservationID, resID)
	}
}
