package inbox

import (
	"net/http"
	"testing"
)

// The PMS runtime on without the Ultra gate: the inbox is an Ultra surface, so
// an Ultra host gets a plain 404 for it and its settings.
func TestInboxIsDarkWithoutUltraGate(t *testing.T) {
	base := fixtureStore()
	d := testDeps(base, &fakeSender{}, "ultra")
	d.Getenv = func(k string) string {
		if k == "UBYHOST_PMS_ENABLED" {
			return "1"
		}
		return ""
	}
	for _, path := range []string{"/inbox", "/inbox/1"} {
		if rec := serve(d, http.MethodGet, path, nil); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s with the Ultra gate off = %d, want 404", path, rec.Code)
		}
	}
}
