package hostweb

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func exceptionTestMux(getenv func(string) string) *http.ServeMux {
	now := func() time.Time { return time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC) }
	mux := http.NewServeMux()
	mux.Handle("POST /dashboard/exceptions/{id}/snooze", SnoozeExceptionHandler(nil, getenv, now))
	mux.Handle("POST /dashboard/exceptions/{id}/resolve", ResolveExceptionHandler(nil, getenv, now))
	return mux
}

func noSecretEnv(string) string { return "" }

func TestExceptionActionsRejectInvalidID(t *testing.T) {
	mux := exceptionTestMux(noSecretEnv)
	for _, path := range []string{
		"/dashboard/exceptions/abc/snooze",
		"/dashboard/exceptions/0/resolve",
		"/dashboard/exceptions/-5/resolve",
	} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(url.Values{"_csrf": {"x"}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", path, rec.Code)
		}
	}
}

func TestExceptionActionsRejectMissingCSRF(t *testing.T) {
	mux := exceptionTestMux(noSecretEnv)
	for _, path := range []string{
		"/dashboard/exceptions/12/snooze",
		"/dashboard/exceptions/12/resolve",
	} {
		req := httptest.NewRequest(http.MethodPost, path, nil)
		req.Header.Set("Accept", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), `"ok":true`) {
			t.Errorf("%s without CSRF succeeded: status %d body %q", path, rec.Code, rec.Body.String())
		}
		if rec.Code == http.StatusSeeOther && rec.Header().Get("Location") == "/" {
			t.Errorf("%s without CSRF redirected to success path /", path)
		}
	}
}
