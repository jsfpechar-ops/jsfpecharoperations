package exports

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	exportstore "github.com/jsfpechar-ops/jsfpecharoperations/go/internal/exports"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store, private")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func checkArtifactAccess(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, h *session.Host, owner int64, requireFresh bool, at time.Time) (int64, exportstore.Artifact, bool) {
	if requireFresh && !sessionIsFresh(h, at) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "recent_login_required"})
		return 0, exportstore.Artifact{}, false
	}
	if requireFresh && !identityVisible(h, nil) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "identity_hidden"})
		return 0, exportstore.Artifact{}, false
	}
	id, ok := pathID(w, r, "id")
	if !ok {
		return 0, exportstore.Artifact{}, false
	}
	art, err := exportstore.GetArtifact(r.Context(), pool, id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return 0, exportstore.Artifact{}, false
	}
	if err != nil {
		serverError(w, err)
		return 0, exportstore.Artifact{}, false
	}
	if art.OwnerUserID != owner {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
		return 0, exportstore.Artifact{}, false
	}
	return id, art, true
}

// AsyncWorkspaceExportHandler handles POST /settings/workspace-export/async:
// validates session + fresh login + scheduled deletion, deduplicates any active
// (queued/running) artifact for the owner, and enqueues a workspace_export job.
func AsyncWorkspaceExportHandler(pool *pgxpool.Pool, getenv func(string) string, now func() time.Time) http.HandlerFunc {
	d := deps{pool, getenv, now}
	return func(w http.ResponseWriter, r *http.Request) {
		h, at, ok := d.beginPost(w, r)
		if !ok {
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if !sessionIsFresh(h, at) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "recent_login_required"})
			return
		}
		if !identityVisible(h, nil) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "identity_hidden"})
			return
		}
		if _, ok := requireOwner(w, h); !ok {
			return
		}
		ctx := r.Context()
		owner := h.Workspace.ID
		var due *string
		err := pool.QueryRow(ctx, `SELECT deletion_due_at FROM user_account WHERE id = $1`, owner).Scan(&due)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && (due == nil || *due == "")) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "workspace_export_not_scheduled"})
			return
		}
		if err != nil {
			serverError(w, err)
			return
		}

		art, created, err := exportstore.EnqueueWorkspaceExport(ctx, pool, owner, at)
		if err != nil {
			serverError(w, err)
			return
		}
		status := http.StatusOK
		if created {
			status = http.StatusAccepted
		}
		writeJSON(w, status, map[string]any{
			"id":           art.ID,
			"kind":         art.Kind,
			"status":       art.Status,
			"created_at":   art.CreatedAt,
			"status_url":   fmt.Sprintf("/settings/workspace-export/%d", art.ID),
			"download_url": fmt.Sprintf("/settings/workspace-export/%d/download", art.ID),
		})
	}
}

// WorkspaceExportStatusHandler handles GET /settings/workspace-export/{id}.
func WorkspaceExportStatusHandler(pool *pgxpool.Pool, getenv func(string) string, now func() time.Time) http.HandlerFunc {
	d := deps{pool, getenv, now}
	return func(w http.ResponseWriter, r *http.Request) {
		h, at, ok := d.begin(w, r, http.MethodGet)
		if !ok {
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if _, ok := requireOwner(w, h); !ok {
			return
		}
		_, art, ok := checkArtifactAccess(w, r, pool, h, h.Workspace.ID, false, at)
		if !ok {
			return
		}
		writeJSON(w, http.StatusOK, art)
	}
}

// WorkspaceExportDownloadHandler handles GET /settings/workspace-export/{id}/download,
// streaming the ZIP directly from ArtifactStore via http.ServeContent.
func WorkspaceExportDownloadHandler(pool *pgxpool.Pool, getenv func(string) string, now func() time.Time) http.HandlerFunc {
	d := deps{pool, getenv, now}
	return func(w http.ResponseWriter, r *http.Request) {
		h, at, ok := d.begin(w, r, http.MethodGet)
		if !ok {
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if _, ok := requireOwner(w, h); !ok {
			return
		}
		owner := h.Workspace.ID
		id, art, ok := checkArtifactAccess(w, r, pool, h, owner, true, at)
		if !ok {
			return
		}

		if art.Status == exportstore.StatusExpired || art.Status == exportstore.StatusDeleted {
			writeJSON(w, http.StatusGone, map[string]string{"error": "expired"})
			return
		}
		if art.ExpiresAt != nil && *art.ExpiresAt != "" {
			if exp, err := time.Parse(time.RFC3339, *art.ExpiresAt); err == nil && !exp.After(at) {
				writeJSON(w, http.StatusGone, map[string]string{"error": "expired"})
				return
			}
		}
		if art.Status != exportstore.StatusReady {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "not_ready", "status": art.Status})
			return
		}

		store, err := exportstore.NewLocalDiskStore(getenv("UBYHOST_DATA_DIR"))
		if err != nil {
			serverError(w, err)
			return
		}
		ctx := r.Context()
		rc, _, modTime, err := store.Open(ctx, art.StorageKey)
		if errors.Is(err, os.ErrNotExist) {
			writeJSON(w, http.StatusGone, map[string]string{"error": "expired"})
			return
		}
		if err != nil {
			serverError(w, err)
			return
		}
		defer rc.Close()

		var username string
		if err := pool.QueryRow(ctx, `SELECT username FROM user_account WHERE id = $1`, owner).Scan(&username); err != nil {
			username = h.Account.Username
		}
		if err := exportstore.MarkDownloaded(ctx, pool, id, at); err != nil {
			serverError(w, err)
			return
		}
		var impersonator any
		if h.Impersonating {
			impersonator = h.Account.ID
		}
		if _, err := pool.Exec(ctx, auditSQL, utcStamp(at), username, "workspace_exported",
			fmt.Sprintf("user=%d artifact=%d", owner, id), owner, h.Account.ID, impersonator); err != nil {
			serverError(w, err)
			return
		}

		filename := fmt.Sprintf("workspace-%d.zip", owner)
		ct := art.ContentType
		if ct == "" {
			ct = "application/zip"
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
		w.Header().Set("Cache-Control", "no-store, private")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, filename, modTime, rc)
	}
}
