package exports

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	exportstore "github.com/jsfpechar-ops/jsfpecharoperations/go/internal/exports"
)

func TestAsyncWorkspaceExportHeadersAndAuthGuards(t *testing.T) {
	t.Parallel()
	now := func() time.Time { return time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC) }
	getenv := func(k string) string {
		if k == "UBYHOST_SECRET_KEY" {
			return "0123456789abcdef0123456789abcdef"
		}
		return ""
	}
	cases := []struct {
		name    string
		method  string
		path    string
		handler http.HandlerFunc
		want    int
	}{
		{"async_get_405", http.MethodGet, "/settings/workspace-export/async", AsyncWorkspaceExportHandler(nil, getenv, now), http.StatusMethodNotAllowed},
		{"async_csrf_303", http.MethodPost, "/settings/workspace-export/async", AsyncWorkspaceExportHandler(nil, getenv, now), http.StatusSeeOther},
		{"status_unauth_303", http.MethodGet, "/settings/workspace-export/1", WorkspaceExportStatusHandler(nil, getenv, now), http.StatusSeeOther},
		{"download_unauth_303", http.MethodGet, "/settings/workspace-export/1/download", WorkspaceExportDownloadHandler(nil, getenv, now), http.StatusSeeOther},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, nil)
			tc.handler.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Errorf("status = %d, want %d", rec.Code, tc.want)
			}
			if got := rec.Header().Get("Cache-Control"); got != "no-store, private" {
				t.Errorf("Cache-Control = %q, want no-store, private", got)
			}
		})
	}
}

func TestAsyncWorkspaceExportLifecycleAndOwnership(t *testing.T) {
	w, _ := newRoutesWorld(t)
	ctx := t.Context()

	// Schedule deletion for owner (user 1). User 2 is not scheduled.
	dueAt := w.at.Add(14 * 24 * time.Hour).UTC().Format("2006-01-02T15:04:05") + "+00:00"
	if _, err := w.pool.Exec(ctx, `UPDATE user_account SET deletion_due_at = $1 WHERE id = 1`, dueAt); err != nil {
		t.Fatal(err)
	}

	// Not scheduled user gets 409.
	recNotSched := w.do("POST", "/settings/workspace-export/async", asOther, nil, false)
	if recNotSched.Code != http.StatusConflict {
		t.Fatalf("not scheduled status = %d, want 409", recNotSched.Code)
	}

	// Stale session gets 403.
	recStale := w.do("POST", "/settings/workspace-export/async", asStale, nil, false)
	if recStale.Code != http.StatusForbidden {
		t.Fatalf("stale session status = %d, want 403", recStale.Code)
	}

	// Owner enqueues -> 202 Accepted.
	recEnqueue := w.do("POST", "/settings/workspace-export/async", asOwner, nil, false)
	if recEnqueue.Code != http.StatusAccepted {
		t.Fatalf("enqueue status = %d, want 202: %s", recEnqueue.Code, recEnqueue.Body.String())
	}
	var enq struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(recEnqueue.Body.Bytes(), &enq); err != nil {
		t.Fatal(err)
	}
	if enq.ID == 0 || enq.Status != exportstore.StatusQueued {
		t.Fatalf("unexpected enqueue body: %+v", enq)
	}

	// Duplicate enqueue while active -> 200 OK with same ID.
	recDedup := w.do("POST", "/settings/workspace-export/async", asOwner, nil, false)
	if recDedup.Code != http.StatusOK {
		t.Fatalf("dedup status = %d, want 200", recDedup.Code)
	}

	// Other user gets 403 on status and download; missing ID gets 404.
	idStr := strconv.FormatInt(enq.ID, 10)
	if rec := w.do("GET", "/settings/workspace-export/"+idStr, asOther, nil, false); rec.Code != http.StatusForbidden {
		t.Errorf("other user status = %d, want 403", rec.Code)
	}
	if rec := w.do("GET", "/settings/workspace-export/"+idStr+"/download", asOther, nil, false); rec.Code != http.StatusForbidden {
		t.Errorf("other user download = %d, want 403", rec.Code)
	}
	if rec := w.do("GET", "/settings/workspace-export/999999/download", asOwner, nil, false); rec.Code != http.StatusNotFound {
		t.Errorf("missing download = %d, want 404", rec.Code)
	}

	// Run the Go export worker.
	store, err := exportstore.NewLocalDiskStore(w.getenv("UBYHOST_DATA_DIR"))
	if err != nil {
		t.Fatal(err)
	}
	n, err := exportstore.RunWorkspaceExportJob(ctx, w.pool, store, func(ctx context.Context, ownerID int64, now time.Time, out io.Writer) error {
		return WriteWorkspaceExport(ctx, w.pool, w.getenv, ownerID, now, out)
	}, func() time.Time { return w.at })
	if err != nil || n != 1 {
		t.Fatalf("RunWorkspaceExportJob = (%d, %v), want (1, nil)", n, err)
	}

	// Owner downloads the ZIP.
	recDL := w.do("GET", "/settings/workspace-export/"+idStr+"/download", asOwner, nil, false)
	if recDL.Code != http.StatusOK {
		t.Fatalf("download status = %d, want 200: %s", recDL.Code, recDL.Body.String())
	}
	if got := recDL.Header().Get("Cache-Control"); got != "no-store, private" {
		t.Errorf("Cache-Control = %q, want no-store, private", got)
	}
	if got := recDL.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	zr, err := zip.NewReader(bytes.NewReader(recDL.Body.Bytes()), int64(recDL.Body.Len()))
	if err != nil || len(zr.File) == 0 {
		t.Fatalf("invalid zip from async download: err=%v files=%d", err, len(zr.File))
	}

	// Verify downloaded_at and workspace_exported audit row.
	var downloadedAt *string
	if err := w.pool.QueryRow(ctx, `SELECT downloaded_at FROM export_artifact WHERE id = $1`, enq.ID).Scan(&downloadedAt); err != nil {
		t.Fatal(err)
	}
	if downloadedAt == nil || *downloadedAt == "" {
		t.Error("downloaded_at was not recorded")
	}
	var auditCount int
	if err := w.pool.QueryRow(ctx, `SELECT COUNT(*) FROM audit WHERE owner_user_id = 1 AND action = 'workspace_exported'`).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount == 0 {
		t.Error("workspace_exported audit row was not recorded")
	}

	// Stale session cannot download.
	if rec := w.do("GET", "/settings/workspace-export/"+idStr+"/download", asStale, nil, false); rec.Code != http.StatusForbidden {
		t.Errorf("stale download = %d, want 403", rec.Code)
	}

	// Expired artifact returns 410 Gone.
	if _, err := exportstore.CleanupExpired(ctx, w.pool, store, w.at.Add(25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if rec := w.do("GET", "/settings/workspace-export/"+idStr+"/download", asOwner, nil, false); rec.Code != http.StatusGone {
		t.Errorf("expired download = %d, want 410", rec.Code)
	}
}
