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
	for _, want := range []string{
		"list_properties", "search_stays", "get_invoice_readiness",
		"propose_action_plan", "get_action_plan_status", "cancel_action_plan",
		"list_guest_questions", "list_property_guide_cards",
		"list_exceptions", "get_zero_touch_summary", "check_filing_readiness",
		"calculate_ubyport_deadline", "check_reporting_duty",
		"draft_guide_card_from_question", "get_trust_ladder_status",
		"get_daily_briefing", "parse_booking_email",
	} {
		if !names[want] {
			t.Errorf("missing tool %q in MCP tools/list", want)
		}
	}

	if names["confirm_action_plan"] {
		t.Fatal("confirm_action_plan must not be listed in MCP tools/list")
	}

	// 3b. Deterministic public Czech compliance tools work without a DB pool
	raw, _ = srv.HandleRPC(context.Background(), 1, []byte(`{"jsonrpc":"2.0","id":21,"method":"tools/call","params":{"name":"calculate_ubyport_deadline","arguments":{"arrival_date":"2026-12-01"}}}`))
	if !strings.Contains(string(raw), "2026-12-03 23:59:59 Europe/Prague") {
		t.Fatalf("unexpected deadline tool response: %s", raw)
	}
	raw, _ = srv.HandleRPC(context.Background(), 1, []byte(`{"jsonrpc":"2.0","id":22,"method":"tools/call","params":{"name":"check_reporting_duty","arguments":{"nationality_iso3":"SVK"}}}`))
	if !strings.Contains(string(raw), `\"must_file_ubyport\":true`) {
		t.Fatalf("expected SVK must_file_ubyport=true, got: %s", raw)
	}
	raw, _ = srv.HandleRPC(context.Background(), 1, []byte(`{"jsonrpc":"2.0","id":23,"method":"tools/call","params":{"name":"check_reporting_duty","arguments":{"nationality_iso3":"CZE"}}}`))
	if !strings.Contains(string(raw), `\"must_file_ubyport\":false`) {
		t.Fatalf("expected CZE must_file_ubyport=false, got: %s", raw)
	}
	raw, _ = srv.HandleRPC(context.Background(), 1, []byte(`{"jsonrpc":"2.0","id":24,"method":"tools/call","params":{"name":"parse_booking_email","arguments":{"raw_text":"Airbnb confirmation HM9988AABB Check-in: 2026-12-10 Check-out: 2026-12-13 2 guests"}}}`))
	if !strings.Contains(string(raw), "HM9988AABB") || !strings.Contains(string(raw), "2026-12-10") {
		t.Fatalf("unexpected parse_booking_email response: %s", raw)
	}

	// 4. Tier-3 action is hard-blocked via MCP
	raw, _ = srv.HandleRPC(context.Background(), 1, []byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"propose_action_plan","arguments":{"summary":"file","steps":[{"type":"file_ubyport","params":{}}]}}}`))
	if !strings.Contains(string(raw), `"isError":true`) {
		t.Fatalf("Tier-3 file_ubyport must be blocked via MCP: %s", raw)
	}

	// 5. confirm_action_plan is refused even with confirm=true
	raw, _ = srv.HandleRPC(context.Background(), 1, []byte(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"confirm_action_plan","arguments":{"proposal_id":"hp_abc","confirm":true}}}`))
	if !strings.Contains(string(raw), `"isError":true`) || !strings.Contains(string(raw), "mcp_confirm_disabled") {
		t.Fatalf("confirm=false must be rejected: %s", raw)
	}

	raw, _ = srv.HandleRPC(context.Background(), 1, []byte(`{"jsonrpc":"2.0","id":40,"method":"tools/call","params":{"name":"cancel_action_plan","arguments":{"proposal_id":"hp_abc","confirm":true}}}`))
	if !strings.Contains(string(raw), `"isError":true`) {
		t.Fatalf("cancel_action_plan must reject unknown fields: %s", raw)
	}
	raw, _ = srv.HandleRPC(context.Background(), 1, []byte(`{"jsonrpc":"2.0","id":41,"method":"tools/call","params":{"name":"get_action_plan_status","arguments":{"proposal_id":"hp_abc"}}}`))
	if !strings.Contains(string(raw), "proposal not found") {
		t.Fatalf("get_action_plan_status without a store must report not found: %s", raw)
	}

	// 6. resources/list & prompts/list & prompts/get
	raw, _ = srv.HandleRPC(context.Background(), 1, []byte(`{"jsonrpc":"2.0","id":5,"method":"resources/list"}`))
	if !strings.Contains(string(raw), "ubyhost://workspace/overview") || !strings.Contains(string(raw), "ubyhost://workspace/exceptions") || !strings.Contains(string(raw), "ubyhost://workspace/zero-touch") {
		t.Fatalf("missing workspace resources: %s", raw)
	}
	raw, _ = srv.HandleRPC(context.Background(), 1, []byte(`{"jsonrpc":"2.0","id":6,"method":"prompts/get","params":{"name":"draft_stay_invoice","arguments":{"stay_query":"Vinohrady","price_czk":"9000"}}}`))
	if !strings.Contains(string(raw), "prepare_invoice_draft") {
		t.Fatalf("unexpected prompt output: %s", raw)
	}
	raw, _ = srv.HandleRPC(context.Background(), 1, []byte(`{"jsonrpc":"2.0","id":7,"method":"prompts/get","params":{"name":"triage_exceptions"}}`))
	if !strings.Contains(string(raw), "check_filing_readiness") {
		t.Fatalf("unexpected triage_exceptions prompt output: %s", raw)
	}
}

func TestMCPCloseLeonLoopPrompt(t *testing.T) {
	srv := &Server{Now: func() time.Time { return time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC) }}
	raw, _ := srv.HandleRPC(context.Background(), 1, []byte(`{"jsonrpc":"2.0","id":1,"method":"prompts/list"}`))
	if !strings.Contains(string(raw), `"name":"close_leon_loop"`) {
		t.Fatalf("close_leon_loop missing from prompts/list: %s", raw)
	}
	raw, _ = srv.HandleRPC(context.Background(), 1, []byte(`{"jsonrpc":"2.0","id":2,"method":"prompts/get","params":{"name":"close_leon_loop","arguments":{"property_id":"12"}}}`))
	if !strings.Contains(string(raw), "draft_guide_card_from_question") || !strings.Contains(string(raw), `property_id: \"12\"`) {
		t.Fatalf("close_leon_loop prompt did not resolve with property_id: %s", raw)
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
