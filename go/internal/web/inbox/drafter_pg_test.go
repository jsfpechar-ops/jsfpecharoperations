package inbox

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

func inboxTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	name := fmt.Sprintf("ubyhost_go_inbox_%d", time.Now().UnixNano())
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal("admin connect failed")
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
	files, _ := filepath.Glob("../../../../migrations_pg/*.sql")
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

// TestGatewayDrafterEnforcesGuideVisibilityAndPublication verifies against real
// migrated Postgres 17 that:
//  1. Inquiries receive ONLY 'everyone' cards (never 'booked' or 'host').
//  2. Active confirmed stays receive 'everyone' + 'booked' (never 'host').
//  3. Cancelled stays are NOT eligible for 'booked' cards.
//  4. Unpublished apartments (guide_published = false) return zero property cards.
func TestGatewayDrafterEnforcesGuideVisibilityAndPublication(t *testing.T) {
	pool := inboxTestPool(t)
	ctx := context.Background()
	var ownerID, pubApt, unpubApt, activeRes, cancelRes int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('leon-vis@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, guide_published, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Pub Flat', 1, true, 'tok-p', '111111', '2026-01-01T00:00:00Z') RETURNING id`, ownerID,
	).Scan(&pubApt); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, guide_published, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Unpub Flat', 1, false, 'tok-u', '222222', '2026-01-01T00:00:00Z') RETURNING id`, ownerID,
	).Scan(&unpubApt); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		apt   int64
		kind  string
		vis   string
		title string
	}{
		{pubApt, "parking", "everyone", "Public Parking"},
		{pubApt, "wifi", "booked", "Booked Wi-Fi"},
		{pubApt, "custom", "host", "Host Private Note"},
		{unpubApt, "parking", "everyone", "Hidden Parking"},
	} {
		if _, err := pool.Exec(ctx,
			`INSERT INTO guide_item (apartment_id, owner_user_id, topic, kind, title, location, steps, watch_out, video_url, visibility, state, source, sort_order, created_at, updated_at)
			 VALUES ($1, $2, 'arrival', $3, $4, '', 'Steps', '', '', $5, 'done', 'host', 1, '2026-01-01', '2026-01-01')`,
			c.apt, ownerID, c.kind, c.title, c.vis); err != nil {
			t.Fatal(err)
		}
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, status, created_at, updated_at)
		 VALUES ($1, 'channex', 'bk-act', '2026-12-10', '2026-12-12', 'active', '2026-01-01', '2026-01-01') RETURNING id`, pubApt,
	).Scan(&activeRes); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, status, created_at, updated_at)
		 VALUES ($1, 'channex', 'bk-can', '2026-12-10', '2026-12-12', 'cancelled', '2026-01-01', '2026-01-01') RETURNING id`, pubApt,
	).Scan(&cancelRes); err != nil {
		t.Fatal(err)
	}

	d := GatewayDrafter{Pool: pool}

	// 1. Inquiry -> only 'everyone' card.
	_, propInq, _, err := d.loadContext(ctx, ownerID, &pubApt, false)
	if err != nil || len(propInq) != 1 || propInq[0].Title != "Public Parking" {
		t.Fatalf("inquiry cards = %+v, err=%v; want only Public Parking", propInq, err)
	}
	// 2. Active reservation -> eligible -> 'everyone' + 'booked' (never 'host').
	okAct, err := d.isEligibleBooking(ctx, ownerID, Thread{ApartmentID: &pubApt, ReservationID: &activeRes, IsInquiry: false})
	if err != nil || !okAct {
		t.Fatalf("active reservation eligibility = %v, err=%v", okAct, err)
	}
	_, propBooked, _, err := d.loadContext(ctx, ownerID, &pubApt, okAct)
	if err != nil || len(propBooked) != 2 {
		t.Fatalf("booked cards = %+v, err=%v; want 2 (everyone + booked, no host)", propBooked, err)
	}
	// 3. Cancelled reservation -> NOT eligible!
	okCan, err := d.isEligibleBooking(ctx, ownerID, Thread{ApartmentID: &pubApt, ReservationID: &cancelRes, IsInquiry: false})
	if err != nil || okCan {
		t.Fatalf("cancelled reservation eligibility = %v, err=%v; want false", okCan, err)
	}
	// 4. Unpublished apartment -> 0 property cards!
	_, propUnpub, _, err := d.loadContext(ctx, ownerID, &unpubApt, true)
	if err != nil || len(propUnpub) != 0 {
		t.Fatalf("unpublished apt cards = %+v, err=%v; want 0", propUnpub, err)
	}
}
