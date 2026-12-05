package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLLMsTxtHandler(t *testing.T) {
	rec := httptest.NewRecorder()
	LLMsTxtHandler("https://example.test/")(rec, httptest.NewRequest(http.MethodGet, "/llms.txt", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=3600" {
		t.Errorf("Cache-Control = %q", cc)
	}
	body := rec.Body.String()
	for _, want := range []string{"3 working days", "no tracking cookies", "Host guide: https://example.test/guide", "https://example.test/.well-known/ubyhost-mcp.json", "https://example.test/mcp"} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
	if strings.Contains(body, "example.test//") {
		t.Error("base URL trailing slash was not normalized")
	}
}

func TestWellKnownMCPHandler(t *testing.T) {
	rec := httptest.NewRecorder()
	WellKnownMCPHandler("https://example.test")(rec, httptest.NewRequest(http.MethodGet, "/.well-known/ubyhost-mcp.json", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=3600" {
		t.Errorf("Cache-Control = %q", cc)
	}
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	for _, key := range []string{"name", "version", "protocol_version", "transport", "endpoint", "auth", "docs_url", "public_compliance_tools", "safety"} {
		if _, ok := doc[key]; !ok {
			t.Errorf("missing key %q", key)
		}
	}
	if doc["name"] != ServerName || doc["protocol_version"] != ProtocolVersion {
		t.Errorf("name/protocol_version mismatch: %v / %v", doc["name"], doc["protocol_version"])
	}
	if doc["endpoint"] != "https://example.test/mcp" {
		t.Errorf("endpoint = %v", doc["endpoint"])
	}
	auth, _ := doc["auth"].(map[string]any)
	if auth["type"] != "bearer" || auth["token_management_url"] != "https://example.test/settings/mcp" {
		t.Errorf("auth = %v", auth)
	}
}

func TestNormalizePublicBaseDefault(t *testing.T) {
	for _, raw := range []string{"", "   ", "/"} {
		if got := normalizePublicBase(raw); got != "https://ubyhost.com" {
			t.Errorf("normalizePublicBase(%q) = %q, want default", raw, got)
		}
	}
	rec := httptest.NewRecorder()
	WellKnownMCPHandler("")(rec, httptest.NewRequest(http.MethodGet, "/.well-known/ubyhost-mcp.json", nil))
	if !strings.Contains(rec.Body.String(), "https://ubyhost.com/mcp") {
		t.Error("default base not applied to endpoint")
	}
}
