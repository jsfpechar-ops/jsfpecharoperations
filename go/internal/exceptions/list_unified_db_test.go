package exceptions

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

func listUnifiedTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	name := fmt.Sprintf("ubyhost_go_exceptions_%d", time.Now().UnixNano())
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

// Pins list_unified guest_question rows: reservation_id comes from guest_chat, not guest_question.
func TestListUnifiedLeonQuestionReservationFromGuestChat(t *testing.T) {
	pool := listUnifiedTestPool(t)
	ctx := context.Background()
	stamp := "2026-12-03T10:00:00+00:00"

	var ownerID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at, email)
VALUES ('ex-host', 'x', 'host', 1, 1, $1, 'ex@example.test') RETURNING id`, stamp).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	var entityID int64
	if err := pool.QueryRow(ctx, `INSERT INTO legal_entity (name, owner_user_id, created_at, contact_email)
VALUES ('Entity', $1, $2, 'ex@example.test') RETURNING id`, ownerID, stamp).Scan(&entityID); err != nil {
		t.Fatal(err)
	}
	var aptID int64
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, legal_entity_id, internal_name, created_at)
VALUES ($1, $2, 'Test flat', $3) RETURNING id`, ownerID, entityID, stamp).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	var resID int64
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, uid, date_from, date_to, status, created_at, updated_at)
VALUES ($1, 'uid-ex-1', '2026-12-10', '2026-12-12', 'active', $2, $2) RETURNING id`, aptID, stamp).Scan(&resID); err != nil {
		t.Fatal(err)
	}
	var chatID int64
	if err := pool.QueryRow(ctx, `INSERT INTO guest_chat (apartment_id, door, reservation_id, lang, created_at, last_message_at)
VALUES ($1, 'stay', $2, 'en', $3, $3) RETURNING id`, aptID, resID, stamp).Scan(&chatID); err != nil {
		t.Fatal(err)
	}
	var msgID int64
	if err := pool.QueryRow(ctx, `INSERT INTO guest_chat_message (chat_id, role, text, created_at)
VALUES ($1, 'guest', 'Where is parking?', $2) RETURNING id`, chatID, stamp).Scan(&msgID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO guest_question (chat_id, apartment_id, message_id, summary, status, urgent, created_at)
VALUES ($1, $2, $3, 'Parking?', 'open', 0, $4)`, chatID, aptID, msgID, stamp); err != nil {
		t.Fatal(err)
	}

	excs, err := ListUnified(ctx, pool, ownerID, 10)
	if err != nil {
		t.Fatal(err)
	}
	var found *Exception
	for i := range excs {
		if excs[i].Source == "guest_question" && excs[i].Code == CodeLeonQuestionEscalated {
			found = &excs[i]
			break
		}
	}
	if found == nil {
		t.Fatal("expected open guest_question in unified exceptions")
	}
	if found.ReservationID != resID {
		t.Errorf("ReservationID = %d, want %d from guest_chat join", found.ReservationID, resID)
	}
	if found.ApartmentID != aptID {
		t.Errorf("ApartmentID = %d, want %d", found.ApartmentID, aptID)
	}
}
