package stayfees

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPreviewPDFRouteRegisteredAndGuarded(t *testing.T) {
	mux := http.NewServeMux()
	for _, r := range PageRoutes(nil, goldenEnv(), time.Now) {
		mux.Handle(r.Pattern, r.Handler)
	}
	for _, r := range DownloadRoutes(nil, goldenEnv(), time.Now) {
		mux.Handle(r.Pattern, r.Handler)
	}
	_, pattern := mux.Handler(httptest.NewRequest(http.MethodGet, "/stay-fees/12/preview.pdf?month=2026-10", nil))
	if pattern != "GET /stay-fees/{apartment_id}/preview.pdf" {
		t.Fatalf("pattern %q, want GET /stay-fees/{apartment_id}/preview.pdf", pattern)
	}
	head := httptest.NewRecorder()
	mux.ServeHTTP(head, httptest.NewRequest(http.MethodHead, "/stay-fees/12/preview.pdf", nil))
	if head.Code != http.StatusMethodNotAllowed || head.Header().Get("Allow") != "GET" {
		t.Errorf("HEAD preview.pdf: status %d allow %q", head.Code, head.Header().Get("Allow"))
	}
	badID := httptest.NewRecorder()
	mux.ServeHTTP(badID, httptest.NewRequest(http.MethodGet, "/stay-fees/abc/preview.pdf", nil))
	if badID.Code != http.StatusUnprocessableEntity {
		t.Errorf("bad apartment id: status %d, want 422", badID.Code)
	}
}
