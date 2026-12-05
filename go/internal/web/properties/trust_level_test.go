package properties

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestTrustLevelPostHandlerRejectsMissingCSRF(t *testing.T) {
	env := map[string]string{"UBYHOST_SECRET_KEY": strings.Repeat("k", 64)}
	handler := TrustLevelPostHandler(nil, func(k string) string { return env[k] }, testClock)

	form := url.Values{"trust_level": {"autopilot"}}
	req := httptest.NewRequest(http.MethodPost, "/apartments/1/trust-level", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	handler(rec, req)

	if rec.Code != http.StatusSeeOther && rec.Code != http.StatusForbidden {
		t.Fatalf("status %d; want 303 or 403 without CSRF", rec.Code)
	}
	if loc := rec.Header().Get("Location"); strings.HasPrefix(loc, "/apartments/") {
		t.Fatalf("redirected to property page without CSRF: %q", loc)
	}
}

func TestTrustLevelSafeReturn(t *testing.T) {
	cases := map[string]bool{
		"/apartments/12?view=reporting":      true,
		"https://evil.example/apartments/12": false,
		"//evil.example/apartments/12":       false,
		"/apartments/12\\..\\admin":          false,
		"/apartments/12\r\nSet-Cookie: x":    false,
		"/settings":                          false,
		"":                                   false,
	}
	for ret, want := range cases {
		if got := safeTrustReturn(ret); got != want {
			t.Fatalf("safeTrustReturn(%q) = %v; want %v", ret, got, want)
		}
	}
}
