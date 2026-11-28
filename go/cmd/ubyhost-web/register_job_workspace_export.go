package main

// Background workers for async workspace exports (Step 2 of the scalable Go
// export pipeline):
//  1. workspace_export: drains the Postgres job queue (kind = "workspace_export")
//     using jobs.Run (FOR UPDATE SKIP LOCKED, leases, retries, dead-lettering).
//  2. export_artifact_cleanup: sweeps expired ready artifacts from ArtifactStore
//     and marks them expired in PostgreSQL.

import (
	"context"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/exports"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/jobs"
	webexports "github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/exports"
)

func init() {
	registerBackground("workspace_export", workspaceExportWorkerTask)
	registerBackground("export_artifact_cleanup", exportArtifactCleanupTask)
}

func workspaceExportJobHandler(pool *pgxpool.Pool) jobs.Handler {
	return func(ctx context.Context) (int, error) {
		store, err := exports.NewLocalDiskStore(os.Getenv("UBYHOST_DATA_DIR"))
		if err != nil {
			return 0, err
		}
		writeFn := func(ctx context.Context, ownerUserID int64, now time.Time, w io.Writer) error {
			return webexports.WriteWorkspaceExport(ctx, pool, os.Getenv, ownerUserID, now, w)
		}
		return exports.RunWorkspaceExportJob(ctx, pool, store, writeFn, time.Now)
	}
}

func workspaceExportWorkerTask(pool *pgxpool.Pool) (func(context.Context), error) {
	kinds := []string{"workspace_export"}
	handlers := map[string]jobs.Handler{"workspace_export": workspaceExportJobHandler(pool)}
	// jobs.Run polls job via SELECT every 15s (never inserts rows when idle);
	// intervals["workspace_export"] = 5 only caps retry backoff minutes on Fail.
	intervals := map[string]int{"workspace_export": 5}
	return func(ctx context.Context) {
		jobs.Run(ctx, pool, kinds, handlers, intervals)
	}, nil
}

func exportArtifactCleanupTask(pool *pgxpool.Pool) (func(context.Context), error) {
	return func(ctx context.Context) {
		wait := time.Minute
		for {
			t := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
			store, err := exports.NewLocalDiskStore(os.Getenv("UBYHOST_DATA_DIR"))
			if err != nil {
				slog.Warn("export artifact cleanup skipped", "error", err.Error())
			} else if n, err := exports.CleanupExpired(ctx, pool, store, time.Now()); err != nil && ctx.Err() == nil {
				slog.Warn("export artifact cleanup failed", "error", err.Error())
			} else if n > 0 {
				slog.Info("export artifact cleanup", "expired", n)
			}
			wait = 15 * time.Minute
		}
	}, nil
}
