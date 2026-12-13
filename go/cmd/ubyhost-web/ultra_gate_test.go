package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// /channels is the Ultra channels entry point: with the gate off it answers 404
// instead of redirecting, and with the gate on it keeps the redirect.
func TestUltraOnlyRouteFollowsTheGate(t *testing.T) {
	called := false
	h := ultraOnly(func(w http.ResponseWriter, r *http.Request) {
		called = true
		http.Redirect(w, r, "/apartments", http.StatusFound)
	})

	t.Setenv("UBYHOST_ULTRA_ENABLED", "")
	t.Setenv("UBYHOST_PMS_ENABLED", "1")
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/channels", nil))
	if rec.Code != http.StatusNotFound || called {
		t.Fatalf("gate off: status %d, handler called %v; want 404 and no handler", rec.Code, called)
	}

	t.Setenv("UBYHOST_ULTRA_ENABLED", "1")
	rec = httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/channels", nil))
	if rec.Code != http.StatusFound || !called {
		t.Fatalf("gate on: status %d, handler called %v; want the redirect", rec.Code, called)
	}
}
