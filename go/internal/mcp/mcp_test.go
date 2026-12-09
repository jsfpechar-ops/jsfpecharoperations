package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

type memTokenStore struct {
	rows map[int64]TokenRecord
}

func newMemTokenStore() *memTokenStore {
	return &memTokenStore{rows: make(map[int64]TokenRecord)}
}

func (m *memTokenStore) SaveToken(_ context.Context, ownerID int64, rec TokenRecord, _ time.Time) error {
	m.rows[ownerID] = rec
	return nil
}

func (m *memTokenStore) DeleteToken(_ context.Context, ownerID int64, _ time.Time) error {
	delete(m.rows, ownerID)
	return nil
}

func (m *memTokenStore) GetToken(_ context.Context, ownerID int64) (*TokenRecord, error) {
	rec, ok := m.rows[ownerID]
	if !ok {
		return nil, nil
	}
	cp := rec
	return &cp, nil
}

func (m *memTokenStore) ListTokens(_ context.Context) (map[int64]TokenRecord, error) {
	out := make(map[int64]TokenRecord, len(m.rows))
	for k, v := range m.rows {
		out[k] = v
	}
	return out, nil
}

func TestEnabledFlag(t *testing.T) {
	for _, val := range []string{"1", "true", "TRUE", "yes", " Yes "} {
		if !Enabled(func(k string) string {
			if k == "UBYHOST_MCP_ENABLED" {
				return val
			}
			return ""
		}) {
			t.Errorf("Enabled(%q) = false, want true", val)
		}
	}
	for _, val := range []string{"", "0", "false", "no", "off"} {
		if Enabled(func(k string) string {
			if k == "UBYHOST_MCP_ENABLED" {
				return val
			}
			return ""
		}) {
			t.Errorf("Enabled(%q) = true, want false", val)
		}
	}
}

func TestEvalOwnerAllowed(t *testing.T) {
	cases := []struct {
		name       string
		billingOn  bool
		hasAccount bool
		status     string
		plan       string
		want       bool
	}{
		{"billing off dev allowed", false, false, "", "", true},
		{"billing on active max allowed", true, true, "active", "max", true},
		{"billing on active standard denied", true, true, "active", "standard", false},
		{"billing on trialing max denied", true, true, "trialing", "max", false},
		{"billing on no account denied", true, false, "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := evalOwnerAllowed(tc.billingOn, tc.hasAccount, tc.status, tc.plan); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBearerTokenLifecycleAndHashing(t *testing.T) {
	ctx := context.Background()
	store := newMemTokenStore()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	raw, rec, err := GenerateTokenWithStore(ctx, store, 42, now)
	if err != nil {
		t.Fatalf("GenerateTokenWithStore: %v", err)
	}
	if !strings.HasPrefix(raw, "uby_mcp_") || len(raw) < 40 {
		t.Fatalf("unexpected raw token format: %q", raw)
	}
	if len(rec.Hash) != 64 || rec.Hash == raw {
		t.Fatalf("stored hash must be 64-char SHA-256 hex digest, not plaintext: %+v", rec)
	}
	if !VerifyTokenHash(raw, rec.Hash) {
		t.Fatal("VerifyTokenHash rejected valid token")
	}
	if VerifyTokenHash(raw+"x", rec.Hash) {
		t.Fatal("VerifyTokenHash accepted tampered token")
	}
	if VerifyTokenHash("wrong_prefix_123", rec.Hash) {
		t.Fatal("VerifyTokenHash accepted wrong prefix")
	}

	ownerID, prefix, ok, err := AuthenticateBearerWithStore(ctx, store, raw)
	if err != nil || !ok || ownerID != 42 || prefix != rec.Prefix {
		t.Fatalf("AuthenticateBearerWithStore = (%d, %q, %v, %v)", ownerID, prefix, ok, err)
	}

	if err := RevokeTokenWithStore(ctx, store, 42, now); err != nil {
		t.Fatalf("RevokeTokenWithStore: %v", err)
	}
	if _, _, ok, err := AuthenticateBearerWithStore(ctx, store, raw); err != nil || ok {
		t.Fatalf("revoked token must fail auth: ok=%v err=%v", ok, err)
	}
}

func TestMCPHTTPHandler(t *testing.T) {
	ctx := context.Background()
	store := newMemTokenStore()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	rawToken, _, err := GenerateTokenWithStore(ctx, store, 7, now)
	if err != nil {
		t.Fatal(err)
	}

	envOn := func(k string) string {
		if k == "UBYHOST_MCP_ENABLED" {
			return "1"
		}
		return ""
	}
	envOff := func(string) string { return "" }

	post := func(h http.HandlerFunc, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		h(rec, req)
		return rec
	}

	// 1. Disabled -> 404
	srv := &Server{PublicBase: "https://app.ubyhost.test", Now: func() time.Time { return now }}
	hDisabled := HTTPHandler{Server: srv, Getenv: envOff, Tokens: store}
	if rec := post(hDisabled.ServeHTTP, rawToken, `{"jsonrpc":"2.0","id":1,"method":"initialize"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("disabled status = %d, want 404", rec.Code)
	}

	h := HTTPHandler{
		Server: srv,
		Getenv: envOn,
		Tokens: store,
		OwnerAllowed: func(_ context.Context, _ int64) (bool, error) {
			return true, nil
		},
	}

	// 2. Missing / bad token -> 401
	if rec := post(h.ServeHTTP, "", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing token status = %d, want 401", rec.Code)
	}
	if rec := post(h.ServeHTTP, "uby_mcp_badtoken", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad token status = %d, want 401", rec.Code)
	}

	// 3. Not on Max -> 403 plan_required
	hStd := HTTPHandler{
		Server: srv,
		Getenv: envOn,
		Tokens: store,
		OwnerAllowed: func(_ context.Context, _ int64) (bool, error) {
			return false, nil
		},
	}
	recStd := post(hStd.ServeHTTP, rawToken, `{"jsonrpc":"2.0","id":1,"method":"initialize"}`)
	if recStd.Code != http.StatusForbidden || !strings.Contains(recStd.Body.String(), "plan_required") {
		t.Fatalf("non-max status = %d body=%s", recStd.Code, recStd.Body.String())
	}

	// 4. initialize
	recInit := post(h.ServeHTTP, rawToken, `{"jsonrpc":"2.0","id":1,"method":"initialize"}`)
	if recInit.Code != http.StatusOK {
		t.Fatalf("initialize status = %d", recInit.Code)
	}
	var initResp struct {
		JSONRPC string `json:"jsonrpc"`
		Result  struct {
			ProtocolVersion string `json:"protocolVersion"`
			ServerInfo      struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"serverInfo"`
		} `json:"result"`
	}
	if err := json.Unmarshal(recInit.Body.Bytes(), &initResp); err != nil {
		t.Fatal(err)
	}
	if initResp.Result.ProtocolVersion != ProtocolVersion || initResp.Result.ServerInfo.Name != ServerName {
		t.Fatalf("unexpected initialize result: %+v", initResp)
	}

	// 5. notifications/initialized -> 202
	if rec := post(h.ServeHTTP, rawToken, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("notifications/initialized status = %d, want 202", rec.Code)
	}

	// 6. tools/list -> canonical Havel + Leon + confirm/cancel tools present
	recList := post(h.ServeHTTP, rawToken, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if recList.Code != http.StatusOK {
		t.Fatalf("tools/list status = %d", recList.Code)
	}
	var listResp struct {
		Result struct {
			Tools []Tool `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(recList.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool, len(listResp.Result.Tools))
	for _, tool := range listResp.Result.Tools {
		seen[tool.Name] = true
	}
	for _, name := range []string{"list_properties", "search_stays", "propose_action_plan", "get_action_plan_status", "cancel_action_plan"} {
		if !seen[name] {
			t.Errorf("tools/list missing required tool %q", name)
		}
	}

	if seen["confirm_action_plan"] {
		t.Fatal("confirm_action_plan must not be listed in tools/list")
	}

	// 7. JSON-RPC error codes
	checkRPCError := func(name, body string, wantCode int) {
		t.Helper()
		rec := post(h.ServeHTTP, rawToken, body)
		var resp RPCResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%s: decode error: %v", name, err)
		}
		if resp.Error == nil || resp.Error.Code != wantCode {
			t.Fatalf("%s: got error=%+v, want code %d", name, resp.Error, wantCode)
		}
	}
	checkRPCError("parse error", `{bad json`, ErrCodeParse)
	checkRPCError("invalid request", `{"jsonrpc":"1.0","id":3,"method":"tools/list"}`, ErrCodeInvalidRequest)
	checkRPCError("unknown method", `{"jsonrpc":"2.0","id":4,"method":"unknown/method"}`, ErrCodeMethodNotFound)

	// 8. tools/call validation error returns MCP tool content with isError=true
	recCall := post(h.ServeHTTP, rawToken, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"confirm_action_plan","arguments":{"proposal_id":"hp_test","confirm":true}}}`)
	var callResp struct {
		Result struct {
			Content []TextContent `json:"content"`
			IsError bool          `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(recCall.Body.Bytes(), &callResp); err != nil {
		t.Fatal(err)
	}
	if !callResp.Result.IsError || len(callResp.Result.Content) != 1 {
		t.Fatalf("unexpected tools/call validation result: %+v", callResp)
	}
}

// mcpTestPool makes a throwaway database with the goose Up sections of
// migrations_pg applied; skipped when UBYHOST_TEST_DATABASE_URL is unset.
func mcpTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	name := "ubyhost_go_mcp_" + strings.ReplaceAll(time.Now().Format("150405.000000000"), ".", "")
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal("admin connect failed")
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		admin.Close(ctx)
		t.Fatal(err)
	}
	admin.Close(ctx)
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), base)
		if err != nil {
			t.Errorf("admin connect for cleanup failed")
			return
		}
		defer c.Close(context.Background())
		if _, err := c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
	})
	cfg, err := pgxpool.ParseConfig(base)
	if err != nil {
		t.Fatal("bad UBYHOST_TEST_DATABASE_URL")
	}
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	files, _ := filepath.Glob("../../../migrations_pg/*.sql")
	if len(files) == 0 {
		t.Fatal("no migrations found")
	}
	sort.Strings(files)
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		up := string(raw)
		if i := strings.Index(up, "-- +goose Up"); i >= 0 {
			up = up[i+len("-- +goose Up"):]
		}
		if i := strings.Index(up, "-- +goose Down"); i >= 0 {
			up = up[:i]
		}
		if _, err := pool.Exec(ctx, up); err != nil {
			t.Fatalf("%s: %v", filepath.Base(f), err)
		}
	}
	return pool
}

func TestMCPActionPlanBoundaryDB(t *testing.T) {
	pool := mcpTestPool(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	if _, err := pool.Exec(ctx, `INSERT INTO user_account (id, username, password_hash, role, created_at, email, display_name) VALUES
		(1, 'owner_a', 'x', 'host', '2026-01-01', 'a@example.test', 'Owner A'),
		(2, 'owner_b', 'x', 'host', '2026-01-01', 'b@example.test', 'Owner B')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO billing_account (owner_user_id, status, plan, updated_at) VALUES (1, 'active', 'max', '2026-12-01'), (2, 'active', 'max', '2026-12-01')`); err != nil {
		t.Fatal(err)
	}

	store := PGTokenStore{Pool: pool}
	tokenA, _, err := GenerateTokenWithStore(ctx, store, 1, now)
	if err != nil {
		t.Fatal(err)
	}
	tokenB, _, err := GenerateTokenWithStore(ctx, store, 2, now)
	if err != nil {
		t.Fatal(err)
	}

	pending, err := ai.CopilotStore{Pool: pool}.SaveProposal(ctx, ai.HavelActionProposal{
		OwnerUserID: 1, Tier: 1, Summary: "Plan",
		Steps: []ai.HavelProposalStep{{
			Type: "create_stay", Tier: 1, Title: "Create stay",
			Params: map[string]any{"property_id": int64(11), "date_from": "2026-12-10", "date_to": "2026-12-12", "guests": int64(2)},
		}},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	pid := pending.ID

	getenv := func(k string) string {
		switch k {
		case "UBYHOST_MCP_ENABLED", "UBYHOST_BILLING_ENABLED":
			return "1"
		}
		return ""
	}
	srv := &Server{Pool: pool, PublicBase: "https://app.ubyhost.test", Now: func() time.Time { return now }}
	h := HTTPHandler{Server: srv, Getenv: getenv, Tokens: store}

	call := func(token, body string) (int, string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	toolCall := func(token, name, args string) (bool, string) {
		t.Helper()
		code, body := call(token, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+name+`","arguments":`+args+`}}`)
		if code != http.StatusOK {
			t.Fatalf("%s: status %d body=%s", name, code, body)
		}
		var resp struct {
			Result struct {
				Content []TextContent `json:"content"`
				IsError bool          `json:"isError"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(body), &resp); err != nil {
			t.Fatal(err)
		}
		text := ""
		if len(resp.Result.Content) > 0 {
			text = resp.Result.Content[0].Text
		}
		return resp.Result.IsError, text
	}
	proposalStatus := func() string {
		t.Helper()
		var s string
		if err := pool.QueryRow(ctx, `SELECT status FROM havel_action_proposal WHERE id = $1`, pid).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}

	isErr, text := toolCall(tokenA, "confirm_action_plan", `{"proposal_id":"`+pid+`","confirm":true}`)
	if !isErr || !strings.Contains(text, "mcp_confirm_disabled") {
		t.Fatalf("confirm_action_plan must be refused: isError=%v text=%s", isErr, text)
	}
	if st := proposalStatus(); st != "pending" {
		t.Fatalf("status after MCP confirm = %q, want pending", st)
	}

	isErr, text = toolCall(tokenA, "get_action_plan_status", `{"proposal_id":"`+pid+`"}`)
	if isErr {
		t.Fatalf("owner A status must succeed: %s", text)
	}
	var statusResp struct {
		Status   string `json:"status"`
		Revision int64  `json:"revision"`
	}
	if err := json.Unmarshal([]byte(text), &statusResp); err != nil {
		t.Fatal(err)
	}
	if statusResp.Status != "pending" || statusResp.Revision != 1 {
		t.Fatalf("owner A status = %+v, want pending revision 1", statusResp)
	}

	isErr, text = toolCall(tokenB, "get_action_plan_status", `{"proposal_id":"`+pid+`"}`)
	if !isErr || !strings.Contains(text, "proposal not found") {
		t.Fatalf("owner B status on owner A proposal must be not found: isError=%v text=%s", isErr, text)
	}
	isErr, text = toolCall(tokenB, "cancel_action_plan", `{"proposal_id":"`+pid+`"}`)
	if isErr || !strings.Contains(text, `"cancelled":false`) {
		t.Fatalf("owner B cancel on owner A proposal must return cancelled false: isError=%v text=%s", isErr, text)
	}
	if st := proposalStatus(); st != "pending" {
		t.Fatalf("status after owner B attempts = %q, want pending", st)
	}

	if err := RevokeTokenWithStore(ctx, store, 1, now); err != nil {
		t.Fatal(err)
	}
	if code, body := call(tokenA, `{"jsonrpc":"2.0","id":9,"method":"ping"}`); code != http.StatusUnauthorized {
		t.Fatalf("revoked owner A token status = %d body=%s, want 401", code, body)
	}
	if st := proposalStatus(); st != "pending" {
		t.Fatalf("status after token revoke = %q, want pending", st)
	}
}

func TestMCPI18nAndTemplateSafety(t *testing.T) {
	if strings.Contains(string(mcpI18nJSON), "—") {
		t.Fatal("i18n.json contains forbidden em dash")
	}
	tplBytes, err := mcpTemplateFS.ReadFile("templates/mcp_settings.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	tpl := string(tplBytes)
	for _, forbidden := range []string{"<style", "style=", "—"} {
		if strings.Contains(tpl, forbidden) {
			t.Errorf("mcp_settings.tmpl contains forbidden %q", forbidden)
		}
	}
	snippet := clientConfigSnippet(func(k string) string {
		if k == "UBYHOST_PUBLIC_BASE_URL" {
			return "https://app.ubyhost.cz"
		}
		return ""
	}, "uby_mcp_demo")
	if !strings.Contains(snippet, "https://app.ubyhost.cz/mcp") || !strings.Contains(snippet, "Bearer uby_mcp_demo") {
		t.Fatalf("unexpected clientConfigSnippet: %s", snippet)
	}
}
