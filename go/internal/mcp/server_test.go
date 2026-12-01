package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMCPInitializeToolsResourcesPromptsAndTier3Block(t *testing.T) {
	srv := &Server{
		PublicBase: "https://app.ubyhost.test",
		Now:        func() time.Time { return time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC) },
	}

	// 1. initialize
	raw, ok := srv.HandleRPC(context.Background(), 1, []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	if !ok || !strings.Contains(string(raw), `"protocolVersion":"2025-03-26"`) || !strings.Contains(string(raw), `"name":"ubyhost-mcp"`) {
		t.Fatalf("unexpected initialize response: %s", raw)
	}

	// 2. notification expects no response
	if _, hasReply := srv.HandleRPC(context.Background(), 1, []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)); hasReply {
		t.Fatal("notification must not produce a reply")
	}

	// 3. tools/list includes Havel + Leon + confirm/cancel tools
	raw, _ = srv.HandleRPC(context.Background(), 1, []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	var listResp struct {
		Result struct {
			Tools []Tool `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &listResp); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range listResp.Result.Tools {
		names[tool.Name] = true
	}
	for _, want := range []string{"list_properties", "search_stays", "get_invoice_readiness", "propose_action_plan", "confirm_action_plan", "cancel_action_plan", "list_guest_questions", "list_property_guide_cards"} {
		if !names[want] {
			t.Errorf("missing tool %q in MCP tools/list", want)
		}
	}

	// 4. Tier-3 action is hard-blocked via MCP
	raw, _ = srv.HandleRPC(context.Background(), 1, []byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"propose_action_plan","arguments":{"summary":"file","steps":[{"type":"file_ubyport","params":{}}]}}}`))
	if !strings.Contains(string(raw), `"isError":true`) {
		t.Fatalf("Tier-3 file_ubyport must be blocked via MCP: %s", raw)
	}

	// 5. confirm_action_plan refuses without confirm=true
	raw, _ = srv.HandleRPC(context.Background(), 1, []byte(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"confirm_action_plan","arguments":{"proposal_id":"hp_abc","confirm":false}}}`))
	if !strings.Contains(string(raw), `"isError":true`) || !strings.Contains(string(raw), "explicit human confirmation") {
		t.Fatalf("confirm=false must be rejected: %s", raw)
	}

	// 6. resources/list & prompts/list & prompts/get
	raw, _ = srv.HandleRPC(context.Background(), 1, []byte(`{"jsonrpc":"2.0","id":5,"method":"resources/list"}`))
	if !strings.Contains(string(raw), "ubyhost://workspace/overview") {
		t.Fatalf("missing workspace overview resource: %s", raw)
	}
	raw, _ = srv.HandleRPC(context.Background(), 1, []byte(`{"jsonrpc":"2.0","id":6,"method":"prompts/get","params":{"name":"draft_stay_invoice","arguments":{"stay_query":"Vinohrady","price_czk":"9000"}}}`))
	if !strings.Contains(string(raw), "prepare_invoice_draft") {
		t.Fatalf("unexpected prompt output: %s", raw)
	}
}

func TestMCPStreamableHTTPAuthAndStdio(t *testing.T) {
	srv := &Server{PublicBase: "https://app.ubyhost.test"}
	env := map[string]string{
		"UBYHOST_MCP_ENABLED": "1",
		"UBYHOST_MCP_TOKENS":  "42:super-secret-mcp-token-123456",
	}
	h := HTTPHandler{Server: srv, Getenv: func(k string) string { return env[k] }}

	// Missing auth -> 401
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	// Valid Bearer token -> 200 JSON-RPC
	req = httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Header.Set("Authorization", "Bearer super-secret-mcp-token-123456")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"result":{}`) {
		t.Fatalf("expected 200 ping, got %d %s", rec.Code, rec.Body.String())
	}

	// Disabled -> 404
	env["UBYHOST_MCP_ENABLED"] = "0"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when disabled, got %d", rec.Code)
	}

	// Stdio transport
	in := strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":9,\"method\":\"ping\"}\n{\"jsonrpc\":\"2.0\",\"method\":\"notifications/initialized\"}\n")
	var out bytes.Buffer
	if err := srv.ServeStdio(context.Background(), 42, in, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"id":9`) || !strings.Contains(out.String(), `"result":{}`) {
		t.Fatalf("unexpected stdio output: %s", out.String())
	}
}
