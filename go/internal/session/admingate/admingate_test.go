package admingate

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAdminsOnlyTextsPresent(t *testing.T) {
	for _, lang := range []string{"en", "cs", "vi"} {
		if strings.TrimSpace(AdminsOnlyTexts[lang]) == "" {
			t.Errorf("%s: auth.error.admins_only must not be empty", lang)
		}
	}
}

func TestNoCookieRedirectsToLogin(t *testing.T) {
	getenv := func(k string) string {
		if k == "UBYHOST_SECRET_KEY" {
			return "admingate-test-secret-0123456789-abcdef"
		}
		return ""
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/admin/customers", nil)
	h, err := Require(w, r, nil, getenv, time.Unix(1798761600, 0))
	if h != nil || err != nil || w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login?next=/admin/customers" {
		t.Fatalf("got %v %v %d %q", h, err, w.Code, w.Header().Get("Location"))
	}
}
