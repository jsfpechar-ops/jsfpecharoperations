package properties

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

func postFormWithHost(t *testing.T, mux http.Handler, path string, uid int64, host string, form url.Values, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	body := form.Encode()
	if body != "" {
		body = body + "&"
	}
	body += "_csrf=" + csrfToken(t, csrfCookie)
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Host = host
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	req.AddCookie(&http.Cookie{Name: "ubyhost_csrf", Value: csrfCookie})
	req.AddCookie(&http.Cookie{Name: "ubyhost_lang", Value: "en"})
	if uid != 0 {
		payload := map[string]any{"uid": uid, "sv": int64(1), "iat": testNow.Unix()}
		req.AddCookie(&http.Cookie{Name: session.CookieName, Value: session.Sign(testSecret, payload, testNow)})
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// dismiss-group (#1395): one-click archive for grouped top-banner alerts.
func TestDismissAlertGroup(t *testing.T) {
	pool := testPool(t)
	seedAlerts(t, pool)
	mustExec(t, pool, `INSERT INTO alert (id, level, kind, owner_user_id, message, created_at) VALUES (106, 'warning', 'feed_error', 130001, 'm', $1)`, stamp0)
	mux := miscMux(pool, nil)
	form := url.Values{"ids": []string{"101,106,102,201"}}

	rec := postFormWithHost(t, mux, "/alerts/dismiss-group", 130001, "h.example", form,
		map[string]string{"Referer": "https://h.example/", "X-Requested-With": "fetch"})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("fetch group dismiss: %d %q", rec.Code, rec.Body.String())
	}
	for id, want := range map[int64]bool{
		101: true,  // calendar_error: dismissed
		106: true,  // feed_error in CSV
		102: false, // dates_changed_resign: locked, skipped
		103: false, // guest_pin_rotated: not in CSV, untouched
		201: false, // other host: skipped
	} {
		if r, _ := alertState(t, pool, id); r != want {
			t.Errorf("alert %d resolved=%v want %v", id, r, want)
		}
	}

	rec = postFormWithHost(t, mux, "/alerts/dismiss-group", 130001, "h.example", url.Values{"ids": []string{"103,104"}}, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Errorf("group pin alerts: %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
	// Group dismiss resolves only the listed IDs (no guest_pin_rotated fold-out).
	if r, _ := alertState(t, pool, 103); !r {
		t.Error("alert 103 should resolve")
	}
	if r, _ := alertState(t, pool, 104); !r {
		t.Error("alert 104 should resolve")
	}

	if rec = postFormWithHost(t, mux, "/alerts/dismiss-group", 0, "h.example", form, nil); rec.Code != http.StatusSeeOther ||
		!strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("signed out: %d %q", rec.Code, rec.Header().Get("Location"))
	}
}
