package exports

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	KindWorkspaceExport = "workspace_export"

	StatusQueued  = "queued"
	StatusRunning = "running"
	StatusReady   = "ready"
	StatusFailed  = "failed"
	StatusExpired = "expired"
	StatusDeleted = "deleted"

	// ArtifactTTL is the maximum lifetime of a ready export artifact (24 hours).
	ArtifactTTL = 24 * time.Hour

	// StaleLease is how long a running export_artifact is leased before another
	// worker may reclaim it.
	StaleLease = 30 * time.Minute

	jobKindWorkspaceExport = "workspace_export"
	maxExportsPerJobRun    = 20
	cleanupBatchSize       = 100
)

// Transitions defines the explicit state machine for export_artifact.status.
var Transitions = map[string][]string{
	"":            {StatusQueued},
	StatusQueued:  {StatusRunning, StatusDeleted},
	StatusRunning: {StatusRunning, StatusReady, StatusFailed, StatusDeleted},
	StatusReady:   {StatusExpired, StatusDeleted},
	StatusFailed:  {StatusDeleted},
	StatusExpired: {StatusDeleted},
	StatusDeleted: {},
}

// CanTransition reports whether moving from -> to is permitted.
func CanTransition(from, to string) bool {
	return slices.Contains(Transitions[from], to)
}

// Artifact mirrors a row in export_artifact.
type Artifact struct {
	ID           int64   `json:"id"`
	OwnerUserID  int64   `json:"-"`
	Kind         string  `json:"kind"`
	Status       string  `json:"status"`
	StorageKey   string  `json:"-"`
	Filename     string  `json:"filename,omitempty"`
	ContentType  string  `json:"content_type,omitempty"`
	ByteSize     *int64  `json:"byte_size,omitempty"`
	SHA256       *string `json:"sha256,omitempty"`
	ErrorCode    *string `json:"error_code,omitempty"`
	CreatedAt    string  `json:"created_at"`
	StartedAt    *string `json:"started_at,omitempty"`
	CompletedAt  *string `json:"completed_at,omitempty"`
	ExpiresAt    *string `json:"expires_at,omitempty"`
	DownloadedAt *string `json:"downloaded_at,omitempty"`
	DeletedAt    *string `json:"deleted_at,omitempty"`
}

// WriteWorkspaceExportFunc streams a workspace export ZIP into w.
type WriteWorkspaceExportFunc func(ctx context.Context, ownerUserID int64, now time.Time, w io.Writer) error

func utcStamp(t time.Time) string {
	return t.UTC().Truncate(time.Second).Format("2006-01-02T15:04:05") + "+00:00"
}

const artifactCols = `id, owner_user_id, kind, status, storage_key, filename, content_type,
	byte_size, sha256, error_code, created_at, started_at, completed_at, expires_at, downloaded_at, deleted_at`

func scanArtifact(row pgx.Row) (Artifact, error) {
	var a Artifact
	err := row.Scan(
		&a.ID, &a.OwnerUserID, &a.Kind, &a.Status, &a.StorageKey, &a.Filename, &a.ContentType,
		&a.ByteSize, &a.SHA256, &a.ErrorCode, &a.CreatedAt, &a.StartedAt, &a.CompletedAt,
		&a.ExpiresAt, &a.DownloadedAt, &a.DeletedAt,
	)
	return a, err
}

// EnqueueWorkspaceExport creates a queued export_artifact for ownerUserID, or
// returns the existing active (queued/running) artifact if one already exists.
// It also ensures a workspace_export job is queued on the Postgres job table.
func EnqueueWorkspaceExport(ctx context.Context, pool *pgxpool.Pool, ownerUserID int64, now time.Time) (Artifact, bool, error) {
	stamp := utcStamp(now)
	filename := fmt.Sprintf("workspace-%d.zip", ownerUserID)
	var art Artifact
	created := false

	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var err error
		art, err = scanArtifact(tx.QueryRow(ctx, `
			INSERT INTO export_artifact (owner_user_id, kind, status, filename, content_type, created_at)
			VALUES ($1, $2, $3, $4, 'application/zip', $5)
			ON CONFLICT (owner_user_id, kind) WHERE status IN ('queued', 'running') DO NOTHING
			RETURNING `+artifactCols,
			ownerUserID, KindWorkspaceExport, StatusQueued, filename, stamp,
		))
		if errors.Is(err, pgx.ErrNoRows) {
			art, err = scanArtifact(tx.QueryRow(ctx, `
				SELECT `+artifactCols+`
				FROM export_artifact
				WHERE owner_user_id = $1 AND kind = $2 AND status IN ('queued', 'running')
				ORDER BY id DESC LIMIT 1`,
				ownerUserID, KindWorkspaceExport,
			))
			if err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else {
			created = true
		}

		_, err = tx.Exec(ctx, `
			INSERT INTO job (kind, run_at, payload, created_at)
			VALUES ($1, $2, '{}', $2)
			ON CONFLICT (kind) WHERE done_at IS NULL AND dead_at IS NULL DO NOTHING`,
			jobKindWorkspaceExport, stamp,
		)
		return err
	})
	return art, created, err
}

// GetArtifact loads an export_artifact row by id.
func GetArtifact(ctx context.Context, pool *pgxpool.Pool, id int64) (Artifact, error) {
	return scanArtifact(pool.QueryRow(ctx, `SELECT `+artifactCols+` FROM export_artifact WHERE id = $1`, id))
}

// MarkDownloaded records downloaded_at on the artifact.
func MarkDownloaded(ctx context.Context, pool *pgxpool.Pool, id int64, now time.Time) error {
	_, err := pool.Exec(ctx,
		`UPDATE export_artifact SET downloaded_at = $2 WHERE id = $1`,
		id, utcStamp(now),
	)
	return err
}

// RunWorkspaceExportJob drains queued or stale-leased workspace_export artifacts
// into store. Running rows are only reclaimed once started_at <= now - StaleLease,
// and completion/failure updates are fenced with status = 'running' AND started_at = $claimedStamp.
func RunWorkspaceExportJob(
	ctx context.Context,
	pool *pgxpool.Pool,
	store ArtifactStore,
	writeExport WriteWorkspaceExportFunc,
	now func() time.Time,
) (int, error) {
	processed := 0
	for i := 0; i < maxExportsPerJobRun && ctx.Err() == nil; i++ {
		at := now()
		stamp := utcStamp(at)
		staleCutoff := utcStamp(at.Add(-StaleLease))

		art, err := scanArtifact(pool.QueryRow(ctx, `
			UPDATE export_artifact
			SET status = 'running', started_at = $1
			WHERE id = (
				SELECT id FROM export_artifact
				WHERE kind = $2
				  AND (status = 'queued' OR (status = 'running' AND (started_at IS NULL OR started_at <= $3)))
				ORDER BY created_at ASC, id ASC
				LIMIT 1
				FOR UPDATE SKIP LOCKED
			)
			RETURNING `+artifactCols,
			stamp, KindWorkspaceExport, staleCutoff,
		))
		if errors.Is(err, pgx.ErrNoRows) {
			break
		}
		if err != nil {
			return processed, err
		}

		// Generate a fresh storageKey per attempt so a slow fenced-out worker
		// cannot overwrite or delete a newer worker's artifact file.
		storageKey := fmt.Sprintf("workspace-%d-%d-%d.zip", art.OwnerUserID, art.ID, at.UTC().UnixNano())

		meta, putErr := store.Put(ctx, storageKey, func(w io.Writer) error {
			return writeExport(ctx, art.OwnerUserID, at, w)
		})
		if putErr != nil {
			if ctx.Err() != nil {
				return processed, putErr
			}
			errCode := "export_failed"
			if errors.Is(putErr, context.DeadlineExceeded) {
				errCode = "timeout"
			}
			_, _ = pool.Exec(ctx, `
				UPDATE export_artifact
				SET status = 'failed', error_code = $2, completed_at = $3
				WHERE id = $1 AND status = 'running' AND started_at = $4`,
				art.ID, errCode, utcStamp(now()), stamp,
			)
			slog.Error("workspace export failed", "artifact_id", art.ID, "owner_user_id", art.OwnerUserID, "error", putErr)
			continue
		}

		doneAt := now()
		expiresAt := utcStamp(doneAt.Add(ArtifactTTL))
		tag, err := pool.Exec(ctx, `
			UPDATE export_artifact
			SET status = 'ready',
			    storage_key = $2,
			    byte_size = $3,
			    sha256 = $4,
			    completed_at = $5,
			    expires_at = $6,
			    error_code = NULL
			WHERE id = $1 AND status = 'running' AND started_at = $7`,
			art.ID, meta.Key, meta.ByteSize, meta.SHA256, utcStamp(doneAt), expiresAt, stamp,
		)
		if err != nil {
			_ = store.Delete(context.Background(), meta.Key)
			return processed, err
		}
		if tag.RowsAffected() == 0 {
			// Workspace deleted or lease reclaimed by a newer worker while in flight.
			_ = store.Delete(context.Background(), meta.Key)
			continue
		}
		processed++
	}
	return processed, nil
}

// CleanupExpired deletes expired ready artifacts from store and marks their DB
// rows expired.
func CleanupExpired(ctx context.Context, pool *pgxpool.Pool, store ArtifactStore, now time.Time) (int, error) {
	stamp := utcStamp(now)
	rows, err := pool.Query(ctx, `
		SELECT id, storage_key
		FROM export_artifact
		WHERE status = 'ready' AND expires_at IS NOT NULL AND expires_at <= $1
		ORDER BY expires_at ASC, id ASC
		LIMIT $2`,
		stamp, cleanupBatchSize,
	)
	if err != nil {
		return 0, err
	}
	type item struct {
		id  int64
		key string
	}
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.key); err != nil {
			rows.Close()
			return 0, err
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	cleaned := 0
	for _, it := range items {
		if ctx.Err() != nil {
			return cleaned, ctx.Err()
		}
		if it.key != "" {
			if err := store.Delete(ctx, it.key); err != nil {
				slog.Warn("export artifact delete failed", "artifact_id", it.id, "error", err)
				continue
			}
		}
		tag, err := pool.Exec(ctx, `
			UPDATE export_artifact
			SET status = 'expired', deleted_at = $2
			WHERE id = $1 AND status = 'ready'`,
			it.id, stamp,
		)
		if err != nil {
			return cleaned, err
		}
		if tag.RowsAffected() > 0 {
			cleaned++
		}
	}
	return cleaned, nil
}

// DeleteKeys removes a list of storage keys from $UBYHOST_DATA_DIR/exports/.
// Used by workspace deletion after the DB transaction commits; one failing file
// does not stop the rest.
func DeleteKeys(dataDir string, keys []string) {
	if dataDir == "" || len(keys) == 0 {
		return
	}
	store, err := NewLocalDiskStore(dataDir)
	if err != nil {
		slog.Warn("workspace deletion: export store init failed", "error", err)
		return
	}
	for _, k := range keys {
		if k == "" {
			continue
		}
		if err := store.Delete(context.Background(), k); err != nil {
			slog.Warn("workspace deletion: export artifact not removed", "key", k, "error", err)
		}
	}
}
