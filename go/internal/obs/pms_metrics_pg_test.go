package obs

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

func pmsObsTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	name := fmt.Sprintf("ubyhost_go_obs_pms_%d", time.Now().UnixNano())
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
		t.Fatal("bad UBYHOST_TEST_DATABASE_URL")
	}
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	files, _ := filepath.Glob("../../../migrations_pg/*.sql")
	if len(files) == 0 {
		t.Fatal("no migrations found")
	}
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
			t.Fatalf("migrate %s: %v", filepath.Base(f), err)
		}
	}
	return pool
}

func TestPMSMetricsMatchPostgresCountsPG(t *testing.T) {
	pool := pmsObsTestPool(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

	var ownerID, aptID, threadID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('metrics@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		VALUES ($1, 'Metrics Flat', 1, 'metrics-tok', '111111', '2026-01-01T00:00:00Z') RETURNING id`, ownerID).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	outbox := []string{"pending", "pending", "failed", "synced"}
	for i, st := range outbox {
		if _, err := pool.Exec(ctx, `INSERT INTO pms_ari_outbox (owner_user_id, apartment_id, kind, payload_json, state, available_at, created_at)
			VALUES ($1, $2, 'availability', '{}', $3, '2026-12-09T12:00:00Z', '2026-12-09T12:00:00Z')`, ownerID, aptID, st); err != nil {
			t.Fatalf("outbox %d: %v", i, err)
		}
	}
	inbox := []struct{ key, state string }{{"k1", "pending"}, {"k2", "failed"}, {"k3", "failed"}, {"k4", "done"}}
	for _, row := range inbox {
		if _, err := pool.Exec(ctx, `INSERT INTO pms_webhook_inbox (provider, event_type, payload_json, dedupe_key, state, available_at, received_at)
			VALUES ('channex', 'booking', '{}', $1, $2, '2026-12-09T12:00:00Z', '2026-12-09T12:00:00Z')`, row.key, row.state); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO pms_unmapped_revision (revision_id, provider, external_property_id, received_at, resolved_at)
		VALUES ('rev-open', 'channex', 'ext-1', '2026-12-09T11:00:00Z', NULL),
		       ('rev-done', 'channex', 'ext-1', '2026-12-09T11:00:00Z', '2026-12-09T11:30:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO pms_revision_log (revision_id, owner_user_id, provider, external_booking_id, status, received_at, acked_at)
		VALUES ('log-old-unacked', $1, 'channex', 'b1', 'new', '2026-12-09T11:45:00Z', NULL),
		       ('log-new-unacked', $1, 'channex', 'b2', 'new', '2026-12-09T11:55:00Z', NULL),
		       ('log-acked', $1, 'channex', 'b3', 'new', '2026-12-09T09:00:00Z', '2026-12-09T09:01:00Z')`, ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO inbox_thread (owner_user_id, apartment_id, provider, external_thread_id, last_message_at, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'thr-1', '2026-12-09T11:00:00Z', '2026-12-09T11:00:00Z', '2026-12-09T11:00:00Z') RETURNING id`, ownerID, aptID).Scan(&threadID); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		state   string
		created string
	}{
		{"unknown_outcome", "2026-12-09T11:00:00Z"},
		{"sending", "2026-12-09T11:50:00Z"}, // stale (>2m): MUST be surfaced
		{"sending", "2026-12-09T11:59:30Z"}, // fresh (<2m): in-flight, NOT stale
		{"sent", "2026-12-09T11:00:00Z"},
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO inbox_message (thread_id, owner_user_id, sender, body, state, created_at)
			VALUES ($1, $2, 'leon', 'hi', $3, $4)`, threadID, ownerID, row.state, row.created); err != nil {
			t.Fatal(err)
		}
	}

	snap, err := CollectPMSSnapshot(ctx, pool, now)
	if err != nil {
		t.Fatal(err)
	}
	// Oldest unresolved revision is rev-open (11:00:00Z -> 3600s), older than log-old-unacked (11:45:00Z -> 900s).
	want := PMSSnapshot{
		ARIOutboxPending:                2,
		ARIOutboxFailed:                 1,
		WebhookInboxPending:             1,
		WebhookInboxFailed:              2,
		OldestUnackedRevisionAgeSeconds: 3600,
		UnmappedRevisionsOpen:           1,
		InboxUnknownOutcome:             2,
	}
	if snap != want {
		t.Fatalf("snapshot %+v, want %+v", snap, want)
	}

	var b strings.Builder
	WritePMSMetrics(&b, snap)
	out := b.String()
	for _, line := range []string{
		"ubyhost_pms_ari_outbox_pending 2\n",
		"ubyhost_pms_ari_outbox_failed 1\n",
		"ubyhost_pms_webhook_inbox_pending 1\n",
		"ubyhost_pms_webhook_inbox_failed 2\n",
		"ubyhost_pms_oldest_unacked_revision_age_seconds 3600\n",
		"ubyhost_pms_unmapped_revisions_open 1\n",
		"ubyhost_pms_inbox_unknown_outcome_total 2\n",
	} {
		if !strings.Contains(out, line) {
			t.Errorf("metrics missing %q in:\n%s", line, out)
		}
	}

	// Resolving rev-open falls back cleanly to mapped log-old-unacked (900s), and acking all drops to 0.
	if _, err := pool.Exec(ctx, `UPDATE pms_unmapped_revision SET resolved_at = '2026-12-09T11:59:00Z' WHERE revision_id = 'rev-open'`); err != nil {
		t.Fatal(err)
	}
	snap2, err := CollectPMSSnapshot(ctx, pool, now)
	if err != nil || snap2.OldestUnackedRevisionAgeSeconds != 900 || snap2.UnmappedRevisionsOpen != 0 {
		t.Fatalf("after resolving unmapped: snap=%+v err=%v, want age=900 open=0", snap2, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE pms_revision_log SET acked_at = '2026-12-09T11:59:00Z' WHERE acked_at IS NULL`); err != nil {
		t.Fatal(err)
	}
	snap3, err := CollectPMSSnapshot(ctx, pool, now)
	if err != nil || snap3.OldestUnackedRevisionAgeSeconds != 0 {
		t.Fatalf("after acking all revisions: snap=%+v err=%v, want age=0", snap3, err)
	}
}

func TestPMSMetricsEmptyDatabaseReportsZeroAge(t *testing.T) {
	pool := pmsObsTestPool(t)
	snap, err := CollectPMSSnapshot(context.Background(), pool, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if snap != (PMSSnapshot{}) {
		t.Fatalf("empty database snapshot %+v, want zero", snap)
	}
	var b strings.Builder
	WritePMSMetrics(&b, snap)
	if !strings.Contains(b.String(), "ubyhost_pms_oldest_unacked_revision_age_seconds 0\n") {
		t.Errorf("zero age not emitted:\n%s", b.String())
	}
}
