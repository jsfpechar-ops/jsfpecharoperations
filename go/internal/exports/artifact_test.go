package exports

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	name := fmt.Sprintf("ubyhost_go_exports_%d", time.Now().UnixNano())
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("admin connect: %v", err)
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
		t.Fatalf("parse db url: %v", err)
	}
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	files, err := filepath.Glob("../../../App/migrations_pg/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("migrations not found: %v", err)
	}
	sort.Strings(files)
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		up := strings.SplitN(string(raw), "-- +goose Down", 2)[0]
		if _, err := pool.Exec(ctx, up); err != nil {
			t.Fatalf("migration %s: %v", f, err)
		}
	}
	return pool
}

func seedUser(t *testing.T, pool *pgxpool.Pool, username string) int64 {
	t.Helper()
	var id int64
	err := pool.QueryRow(t.Context(), `
		INSERT INTO user_account (username, display_name, password_hash, role, active, created_at, email)
		VALUES ($1, $1, 'x', 'host', 1, '2026-11-01T00:00:00+00:00', $2)
		RETURNING id`,
		username, username+"@example.test",
	).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestEnqueueDedupRunAndCleanup(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	owner := seedUser(t, pool, "export-owner")
	store, err := NewLocalDiskStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	t0 := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	art1, created1, err := EnqueueWorkspaceExport(ctx, pool, owner, t0)
	if err != nil {
		t.Fatalf("EnqueueWorkspaceExport 1: %v", err)
	}
	if !created1 || art1.Status != StatusQueued {
		t.Fatalf("got created=%v status=%q, want true/queued", created1, art1.Status)
	}

	// Second enqueue while queued deduplicates to the same artifact.
	art2, created2, err := EnqueueWorkspaceExport(ctx, pool, owner, t0.Add(time.Minute))
	if err != nil {
		t.Fatalf("EnqueueWorkspaceExport 2: %v", err)
	}
	if created2 || art2.ID != art1.ID {
		t.Fatalf("dedup failed: created=%v id=%d, want false/%d", created2, art2.ID, art1.ID)
	}

	// Worker processes the queued artifact into LocalDiskStore.
	t1 := t0.Add(2 * time.Minute)
	n, err := RunWorkspaceExportJob(ctx, pool, store, func(_ context.Context, uid int64, _ time.Time, w io.Writer) error {
		if uid != owner {
			return fmt.Errorf("unexpected owner %d", uid)
		}
		_, err := w.Write([]byte("PK\x03\x04zip-bytes"))
		return err
	}, func() time.Time { return t1 })
	if err != nil || n != 1 {
		t.Fatalf("RunWorkspaceExportJob = (%d, %v), want (1, nil)", n, err)
	}

	got, err := GetArtifact(ctx, pool, art1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusReady {
		t.Fatalf("status = %q, want ready", got.Status)
	}
	if got.ByteSize == nil || *got.ByteSize != int64(len("PK\x03\x04zip-bytes")) {
		t.Fatalf("byte_size = %v", got.ByteSize)
	}
	if got.ExpiresAt == nil || *got.ExpiresAt != utcStamp(t1.Add(ArtifactTTL)) {
		t.Fatalf("expires_at = %v, want %s", got.ExpiresAt, utcStamp(t1.Add(ArtifactTTL)))
	}

	// Duplicate job run is idempotent (0 processed).
	n2, err := RunWorkspaceExportJob(ctx, pool, store, func(_ context.Context, _ int64, _ time.Time, _ io.Writer) error {
		return errors.New("should not run")
	}, func() time.Time { return t1 })
	if err != nil || n2 != 0 {
		t.Fatalf("second RunWorkspaceExportJob = (%d, %v), want (0, nil)", n2, err)
	}

	// Cleanup before 24h removes nothing.
	cleaned, err := CleanupExpired(ctx, pool, store, t1.Add(23*time.Hour))
	if err != nil || cleaned != 0 {
		t.Fatalf("CleanupExpired before TTL = (%d, %v), want (0, nil)", cleaned, err)
	}

	// Cleanup at/after 24h deletes file and marks expired.
	cleaned, err = CleanupExpired(ctx, pool, store, t1.Add(24*time.Hour))
	if err != nil || cleaned != 1 {
		t.Fatalf("CleanupExpired after TTL = (%d, %v), want (1, nil)", cleaned, err)
	}
	after, err := GetArtifact(ctx, pool, art1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != StatusExpired || after.DeletedAt == nil {
		t.Fatalf("after cleanup: status=%q deleted_at=%v", after.Status, after.DeletedAt)
	}
	if _, _, _, err := store.Open(ctx, after.StorageKey); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("file still exists after cleanup: %v", err)
	}
}

func TestRunWorkspaceExportJobFailureMarksFailed(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	owner := seedUser(t, pool, "export-fail-owner")
	store, err := NewLocalDiskStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	t0 := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	art, _, err := EnqueueWorkspaceExport(ctx, pool, owner, t0)
	if err != nil {
		t.Fatal(err)
	}

	n, err := RunWorkspaceExportJob(ctx, pool, store, func(_ context.Context, _ int64, _ time.Time, _ io.Writer) error {
		return errors.New("db glitch")
	}, func() time.Time { return t0 })
	if err != nil || n != 0 {
		t.Fatalf("RunWorkspaceExportJob = (%d, %v), want (0, nil)", n, err)
	}

	got, err := GetArtifact(ctx, pool, art.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusFailed {
		t.Fatalf("status = %q, want failed", got.Status)
	}
	if got.ErrorCode == nil || *got.ErrorCode != "export_failed" {
		t.Fatalf("error_code = %v, want export_failed", got.ErrorCode)
	}
}

func TestRunWorkspaceExportJobLeaseReclaimAndFence(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	owner := seedUser(t, pool, "export-lease-owner")
	store, err := NewLocalDiskStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	t0 := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	art, _, err := EnqueueWorkspaceExport(ctx, pool, owner, t0)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate an active running artifact claimed at t0.
	if _, err := pool.Exec(ctx, `UPDATE export_artifact SET status = 'running', started_at = $2 WHERE id = $1`, art.ID, utcStamp(t0)); err != nil {
		t.Fatal(err)
	}

	// Before StaleLease (29m), a concurrent worker must NOT reclaim it.
	nBefore, err := RunWorkspaceExportJob(ctx, pool, store, func(_ context.Context, _ int64, _ time.Time, _ io.Writer) error {
		return errors.New("must not run while lease is active")
	}, func() time.Time { return t0.Add(29 * time.Minute) })
	if err != nil || nBefore != 0 {
		t.Fatalf("before StaleLease: got (%d, %v), want (0, nil)", nBefore, err)
	}

	// At StaleLease (30m), a worker reclaims it and marks it ready.
	tReclaim := t0.Add(StaleLease)
	nAfter, err := RunWorkspaceExportJob(ctx, pool, store, func(_ context.Context, _ int64, _ time.Time, w io.Writer) error {
		_, err := w.Write([]byte("PK\x03\x04reclaimed"))
		return err
	}, func() time.Time { return tReclaim })
	if err != nil || nAfter != 1 {
		t.Fatalf("at StaleLease: got (%d, %v), want (1, nil)", nAfter, err)
	}

	got, err := GetArtifact(ctx, pool, art.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusReady {
		t.Fatalf("status = %q, want ready", got.Status)
	}

	// Optimistic fence: a slow attempt from t0 cannot overwrite the reclaimed row.
	tag, err := pool.Exec(ctx, `
		UPDATE export_artifact
		SET status = 'failed', error_code = 'stale_attempt'
		WHERE id = $1 AND status = 'running' AND started_at = $2`,
		art.ID, utcStamp(t0),
	)
	if err != nil {
		t.Fatal(err)
	}
	if tag.RowsAffected() != 0 {
		t.Fatalf("fenced update affected %d rows, want 0", tag.RowsAffected())
	}
}
