// Package pgtestdb creates a throwaway, fully migrated Postgres database for
// tests. Tests skip when UBYHOST_TEST_DATABASE_URL is unset.
package pgtestdb

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const templateLockKey = 84291731

var (
	templateMu sync.Mutex
	readyTpl   string
	dbSeq      atomic.Int64
)

// Open returns a pool on a fresh database cloned from the migrated template.
func Open(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	tpl, err := ensureTemplate(ctx, base)
	if err != nil {
		t.Fatalf("template: %v", err)
	}
	name := fmt.Sprintf("ubyhost_t_%d_%d", os.Getpid(), dbSeq.Add(1))
	if err := cloneDatabase(ctx, base, name, tpl); err != nil {
		t.Fatal(err)
	}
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
	return pool
}

func ensureTemplate(ctx context.Context, base string) (string, error) {
	templateMu.Lock()
	defer templateMu.Unlock()
	if readyTpl != "" {
		return readyTpl, nil
	}
	files, err := migrationFiles()
	if err != nil {
		return "", err
	}
	name, err := templateName(files)
	if err != nil {
		return "", err
	}
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		return "", err
	}
	defer admin.Close(ctx)
	if _, err := admin.Exec(ctx, "SELECT pg_advisory_lock($1)", templateLockKey); err != nil {
		return "", err
	}
	defer func() { _, _ = admin.Exec(ctx, "SELECT pg_advisory_unlock($1)", templateLockKey) }()
	var exists bool
	if err := admin.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)", name).Scan(&exists); err != nil {
		return "", err
	}
	if !exists {
		if err := buildTemplate(ctx, base, admin, name, files); err != nil {
			return "", err
		}
	}
	readyTpl = name
	return name, nil
}

func buildTemplate(ctx context.Context, base string, admin *pgx.Conn, name string, files []string) error {
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		return err
	}
	cfg, err := pgx.ParseConfig(base)
	if err != nil {
		return err
	}
	cfg.Database = name
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err == nil {
		err = applyMigrations(ctx, conn, files)
		conn.Close(ctx)
	}
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		return err
	}
	return waitNoSessions(ctx, admin, name)
}

func waitNoSessions(ctx context.Context, admin *pgx.Conn, name string) error {
	for i := 0; i < 100; i++ {
		var n int
		if err := admin.QueryRow(ctx, "SELECT count(*) FROM pg_stat_activity WHERE datname = $1", name).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("template %s still has open sessions", name)
}

func cloneDatabase(ctx context.Context, base, name, tpl string) error {
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		return err
	}
	defer admin.Close(ctx)
	var lastErr error
	for attempt := 0; attempt < 20; attempt++ {
		_, lastErr = admin.Exec(ctx, "CREATE DATABASE "+name+" TEMPLATE "+tpl)
		var pgErr *pgconn.PgError
		if lastErr == nil || !errors.As(lastErr, &pgErr) || pgErr.Code != "55006" {
			return lastErr
		}
		time.Sleep(100 * time.Millisecond)
	}
	return lastErr
}

func migrationFiles() ([]string, error) {
	_, self, _, _ := runtime.Caller(0)
	files, err := filepath.Glob(filepath.Join(filepath.Dir(self), "..", "..", "..", "migrations_pg", "*.sql"))
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, errors.New("no migrations_pg/*.sql files found")
	}
	sort.Strings(files)
	return files, nil
}

func templateName(files []string) (string, error) {
	h := sha256.New()
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return "", err
		}
		h.Write([]byte(filepath.Base(f)))
		h.Write([]byte{0})
		h.Write(raw)
		h.Write([]byte{0})
	}
	return "ubyhost_tpl_" + hex.EncodeToString(h.Sum(nil))[:12], nil
}

func applyMigrations(ctx context.Context, conn *pgx.Conn, files []string) error {
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		up := string(raw)
		if i := strings.Index(up, "-- +goose Up"); i >= 0 {
			up = up[i+len("-- +goose Up"):]
		}
		if j := strings.Index(up, "-- +goose Down"); j >= 0 {
			up = up[:j]
		}
		if _, err := conn.Exec(ctx, up); err != nil {
			return fmt.Errorf("migrate %s: %w", filepath.Base(f), err)
		}
	}
	return nil
}
