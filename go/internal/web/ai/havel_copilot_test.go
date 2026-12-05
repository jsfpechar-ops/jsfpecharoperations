package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/aigateway"
)

type fakeCopilotGW struct {
	turns []aigateway.TurnResponse
	calls []aigateway.TurnRequest
}

func (f *fakeCopilotGW) Enabled(feature string) bool { return feature == HavelFeature }

func (f *fakeCopilotGW) RunTurn(_ context.Context, req aigateway.TurnRequest) (aigateway.TurnResponse, error) {
	f.calls = append(f.calls, req)
	if len(f.turns) == 0 {
		return aigateway.TurnResponse{Text: "Done."}, nil
	}
	t := f.turns[0]
	f.turns = f.turns[1:]
	return t, nil
}

func (f *fakeCopilotGW) StreamTurn(ctx context.Context, req aigateway.TurnRequest, onEvent aigateway.StreamCallback) (aigateway.TurnResponse, error) {
	resp, err := f.RunTurn(ctx, req)
	if err != nil {
		return resp, err
	}
	if onEvent != nil && resp.Text != "" {
		_ = onEvent(aigateway.StreamEvent{Type: "delta", Delta: resp.Text})
	}
	return resp, nil
}

func TestCopilotToolsAndTier3HardBlocks(t *testing.T) {
	tools := append(HavelCopilotTools(), AgenticCopilotTools()...)
	if len(tools) < 13 {
		t.Fatalf("expected full copilot + agentic toolset, got %d", len(tools))
	}
	for _, td := range tools {
		var obj map[string]any
		if err := json.Unmarshal(td.Parameters, &obj); err != nil {
			t.Fatalf("tool %s invalid JSON schema: %v", td.Name, err)
		}
	}

	tc := &CopilotToolContext{OwnerID: 1, Lang: "en", Today: time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)}
	for _, blocked := range []string{"file_ubyport", "submit_ubyport", "issue_invoice", "finalize_stay_fee", "delete_account", "change_password", "read_guest_passport"} {
		res := ExecuteCopilotTool(context.Background(), tc, aigateway.ToolCall{
			ID:        "c1",
			Name:      "propose_action_plan",
			Arguments: json.RawMessage(`{"summary":"test","steps":[{"type":"` + blocked + `","params":{}}]}`),
		})
		if !res.IsError {
			t.Errorf("tier-3 action %q must be hard-blocked", blocked)
		}
	}
}

func TestCopilotParsePathEntityAndMarkdownXSS(t *testing.T) {
	k, id := ParsePathEntity("/reservations/482?tab=guests")
	if k != "stay" || id == nil || *id != 482 {
		t.Fatalf("got %q %v", k, id)
	}
	k, id = ParsePathEntity("/apartments/12/guest-links")
	if k != "property" || id == nil || *id != 12 {
		t.Fatalf("got %q %v", k, id)
	}
	k, id = ParsePathEntity("/invoices/99")
	if k != "invoice" || id == nil || *id != 99 {
		t.Fatalf("got %q %v", k, id)
	}
	k, id = ParsePathEntity("/")
	if k != "" || id != nil {
		t.Fatalf("root path must have no entity, got %q %v", k, id)
	}

	html := RenderHavelMarkdown("Check **Stay #42** and `<script>alert(1)</script>`:\n- Item 1\n- <img src=x onerror=alert(1)>\n\n1. Open draft")
	if strings.Contains(html, "<script>") || strings.Contains(html, "<img") {
		t.Fatalf("XSS not escaped: %s", html)
	}
	for _, want := range []string{"<strong>Stay #42</strong>", "<code>&lt;script&gt;alert(1)&lt;/script&gt;</code>", "<ul><li>Item 1</li>", "<ol><li>Open draft</li></ol>"} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in %s", want, html)
		}
	}
}

func TestCopilotMultiStepTurnLoopAndGuideTool(t *testing.T) {
	gw := &fakeCopilotGW{
		turns: []aigateway.TurnResponse{
			{
				Provider: "gemini",
				Model:    "gemini-2.5-flash",
				ToolCalls: []aigateway.ToolCall{
					{ID: "tc_1", Name: "search_guide", Arguments: json.RawMessage(`{"query":"invoice"}`)},
				},
			},
			{
				Provider: "gemini",
				Model:    "gemini-2.5-flash",
				Text:     "I checked the guide. Tell me the stay and price and I will prepare a **draft invoice**.",
			},
		},
	}
	tc := &CopilotToolContext{OwnerID: 1, Lang: "en", Today: time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)}
	hc := CopilotContext{Lang: "en", Device: "computer", Page: "invoices", Path: "/invoices", Today: tc.Today}

	var events []string
	reply, _, prov, model, err := RunCopilotTurn(context.Background(), gw, tc, hc, nil, "how do invoices work", func(ev CopilotEvent) error {
		events = append(events, ev.Type)
		return nil
	})
	if err != nil {
		t.Fatalf("RunCopilotTurn err: %v", err)
	}
	if prov != "gemini" || model != "gemini-2.5-flash" {
		t.Fatalf("provider=%q model=%q", prov, model)
	}
	if !strings.Contains(reply, "draft invoice") {
		t.Fatalf("unexpected reply: %q", reply)
	}
	joined := strings.Join(events, ",")
	if !strings.Contains(joined, "tool_start,tool_done,delta") {
		t.Fatalf("expected tool_start,tool_done,delta in %q", joined)
	}
	if len(gw.calls) != 2 {
		t.Fatalf("expected 2 model rounds, got %d", len(gw.calls))
	}
}

func TestHavelAIOnSupportsAnyProviderKey(t *testing.T) {
	if !HavelAIOn(havelMapEnv(map[string]string{
		"UBYHOST_AI_FEATURES":    "havel",
		"UBYHOST_GEMINI_API_KEY": "AIzaSyTest1234567890123456789012345",
		"UBYHOST_AI_PROVIDER":    "gemini",
	}), "havel", "host@example.test") {
		t.Fatal("gemini key must enable havel")
	}
	if !HavelAIOn(havelMapEnv(map[string]string{
		"UBYHOST_AI_FEATURES": "havel",
		"UBYHOST_AI_API_KEY":  "any-custom-key",
		"UBYHOST_AI_BASE_URL": "https://my-llm.example/v1",
	}), "havel", "host@example.test") {
		t.Fatal("universal UBYHOST_AI_API_KEY + base URL must enable havel")
	}
	if HavelAIOn(havelMapEnv(map[string]string{
		"UBYHOST_AI_FEATURES":       "havel",
		"UBYHOST_AI_PROVIDER":       "mistral",
		"UBYHOST_ANTHROPIC_API_KEY": "ant-key",
	}), "havel", "host@example.test") {
		t.Fatal("mistral provider with only anthropic key must remain off")
	}
}

func TestMergeStepOverrides(t *testing.T) {
	base := map[string]any{"stay_price": "4000", "buyer_name": "Jan Novak"}
	over := map[string]string{"step_0_stay_price": "4500", "step_1_date_from": "2026-12-05"}
	m0 := mergeStepOverrides(base, over, 0)
	if m0["stay_price"] != "4500" || m0["buyer_name"] != "Jan Novak" {
		t.Fatalf("step 0 overrides failed: %+v", m0)
	}
	m1 := mergeStepOverrides(map[string]any{"date_from": "2026-12-01"}, over, 1)
	if m1["date_from"] != "2026-12-05" {
		t.Fatalf("step 1 overrides failed: %+v", m1)
	}
}

func TestNewGuestPermalinkPINIsSixDigits(t *testing.T) {
	for i := 0; i < 40; i++ {
		pin, err := newGuestPermalinkPIN()
		if err != nil {
			t.Fatal(err)
		}
		if len(pin) != 6 || strings.Trim(pin, "0123456789") != "" {
			t.Fatalf("PIN %q is not six ASCII digits", pin)
		}
	}
}

func TestHavelRegeneratePinWritesSixDigits(t *testing.T) {
	pool := havelTestPool(t)
	havelExec(t, pool,
		`INSERT INTO user_account (id, username, password_hash, role, created_at, email, display_name) VALUES
		 (1, 'host', 'x', 'host', '2026-01-01', 'host@example.test', 'Anna'),
		 (2, 'other', 'x', 'host', '2026-01-01', 'other@example.test', 'Other')`,
		`INSERT INTO apartment (id, owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at) VALUES
		 (11, 1, 'Flat A', 1, 'toka', '123456', '2026-01-01'),
		 (12, 2, 'Other', 1, 'tokb', '654321', '2026-01-01')`,
	)
	res := executeOneStep(context.Background(), pool, 1, "prop-1", "regenerate_pin",
		map[string]any{"property_id": int64(11)}, "", "2026-12-01T10:00:00Z")
	if !res.OK {
		t.Fatalf("regenerate_pin failed: %+v", res)
	}
	pin, _ := res.Data["pin"].(string)
	if len(pin) != 6 || strings.Trim(pin, "0123456789") != "" {
		t.Fatalf("returned PIN %q is not six ASCII digits", pin)
	}
	var stored, other string
	if err := pool.QueryRow(context.Background(), `SELECT permalink_pin FROM apartment WHERE id = 11`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != pin {
		t.Fatalf("stored PIN %q != returned %q", stored, pin)
	}
	if err := pool.QueryRow(context.Background(), `SELECT permalink_pin FROM apartment WHERE id = 12`).Scan(&other); err != nil {
		t.Fatal(err)
	}
	if other != "654321" {
		t.Fatalf("other owner's PIN changed to %q", other)
	}
	foreign := executeOneStep(context.Background(), pool, 1, "prop-1", "regenerate_pin",
		map[string]any{"property_id": int64(12)}, "", "2026-12-01T10:00:00Z")
	if foreign.OK {
		t.Fatal("must not rotate another owner's PIN")
	}
}

func TestHavelCreateStayStartsClaimWhenMailAndEmail(t *testing.T) {
	t.Setenv("UBYHOST_MAIL_BACKEND", "console")
	pool := havelTestPool(t)
	havelExec(t, pool,
		`INSERT INTO user_account (id, username, password_hash, role, created_at, email, display_name) VALUES
		 (1, 'host', 'x', 'host', '2026-01-01', 'host@example.test', 'Anna')`,
		`INSERT INTO apartment (id, owner_user_id, internal_name, active, permalink_token, created_at) VALUES
		 (11, 1, 'Flat A', 1, 'toka', '2026-01-01')`,
	)
	type call struct {
		ownerID, rid, pid int64
		aptName, email    string
		party             int
	}
	var got *call
	prev := AfterCreateStayClaim
	t.Cleanup(func() { AfterCreateStayClaim = prev })
	AfterCreateStayClaim = func(_ context.Context, _ *pgxpool.Pool, ownerID, rid, pid int64, aptName, email string, partySize int, _ time.Time) (bool, error) {
		got = &call{ownerID, rid, pid, aptName, email, partySize}
		return true, nil
	}
	res := executeOneStep(context.Background(), pool, 1, "prop-1", "create_stay",
		map[string]any{"property_id": int64(11), "date_from": "2026-12-10", "date_to": "2026-12-13", "guests": int64(2), "guest_email": " guest@example.test "}, "", "2026-12-01T10:00:00Z")
	if !res.OK {
		t.Fatalf("create_stay failed: %+v", res)
	}
	rid, _ := res.Data["reservation_id"].(int64)
	if rid < 1 {
		t.Fatalf("missing reservation_id: %+v", res.Data)
	}
	if got == nil {
		t.Fatal("claim hook was not called")
	}
	if got.ownerID != 1 || got.rid != rid || got.pid != 11 || got.aptName != "Flat A" || got.email != "guest@example.test" || got.party != 2 {
		t.Fatalf("hook args %+v", got)
	}
	var auditN int
	if err := pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM audit WHERE action = 'guest_link_sent_on_create' AND detail = $1`,
		fmt.Sprintf("reservation=%d", rid)).Scan(&auditN); err != nil || auditN != 1 {
		t.Fatalf("audit count=%d err=%v", auditN, err)
	}
}

func TestHavelCreateStaySkipsClaimWithoutEmailOrGuests(t *testing.T) {
	t.Setenv("UBYHOST_MAIL_BACKEND", "console")
	pool := havelTestPool(t)
	havelExec(t, pool,
		`INSERT INTO user_account (id, username, password_hash, role, created_at, email, display_name) VALUES
		 (1, 'host', 'x', 'host', '2026-01-01', 'host@example.test', 'Anna')`,
		`INSERT INTO apartment (id, owner_user_id, internal_name, active, permalink_token, created_at) VALUES
		 (11, 1, 'Flat A', 1, 'toka', '2026-01-01')`,
	)
	called := 0
	prev := AfterCreateStayClaim
	t.Cleanup(func() { AfterCreateStayClaim = prev })
	AfterCreateStayClaim = func(context.Context, *pgxpool.Pool, int64, int64, int64, string, string, int, time.Time) (bool, error) {
		called++
		return true, nil
	}
	noEmail := executeOneStep(context.Background(), pool, 1, "prop-1", "create_stay",
		map[string]any{"property_id": int64(11), "date_from": "2026-12-10", "date_to": "2026-12-13", "guests": int64(2)}, "", "2026-12-01T10:00:00Z")
	if !noEmail.OK {
		t.Fatalf("create_stay without email failed: %+v", noEmail)
	}
	noGuests := executeOneStep(context.Background(), pool, 1, "prop-2", "create_stay",
		map[string]any{"property_id": int64(11), "date_from": "2026-12-20", "date_to": "2026-12-22", "guest_email": "guest@example.test"}, "", "2026-12-01T10:00:00Z")
	if !noGuests.OK {
		t.Fatalf("create_stay without guests failed: %+v", noGuests)
	}
	if called != 0 {
		t.Fatalf("claim hook called %d times, want 0", called)
	}
}

func TestHavelCreateStaySkipsClaimWhenMailOff(t *testing.T) {
	t.Setenv("UBYHOST_MAIL_BACKEND", "disabled")
	pool := havelTestPool(t)
	havelExec(t, pool,
		`INSERT INTO user_account (id, username, password_hash, role, created_at, email, display_name) VALUES
		 (1, 'host', 'x', 'host', '2026-01-01', 'host@example.test', 'Anna')`,
		`INSERT INTO apartment (id, owner_user_id, internal_name, active, permalink_token, created_at) VALUES
		 (11, 1, 'Flat A', 1, 'toka', '2026-01-01')`,
	)
	called := 0
	prev := AfterCreateStayClaim
	t.Cleanup(func() { AfterCreateStayClaim = prev })
	AfterCreateStayClaim = func(context.Context, *pgxpool.Pool, int64, int64, int64, string, string, int, time.Time) (bool, error) {
		called++
		return true, nil
	}
	res := executeOneStep(context.Background(), pool, 1, "prop-1", "create_stay",
		map[string]any{"property_id": int64(11), "date_from": "2026-12-10", "date_to": "2026-12-13", "guests": int64(2), "guest_email": "guest@example.test"}, "", "2026-12-01T10:00:00Z")
	if !res.OK {
		t.Fatalf("create_stay failed: %+v", res)
	}
	if called != 0 {
		t.Fatalf("claim hook called with mail off")
	}
}

func TestHavelCreateStaySkipsClaimWhenGuestsZero(t *testing.T) {
	t.Setenv("UBYHOST_MAIL_BACKEND", "console")
	pool := havelTestPool(t)
	havelExec(t, pool,
		`INSERT INTO user_account (id, username, password_hash, role, created_at, email, display_name) VALUES
		 (1, 'host', 'x', 'host', '2026-01-01', 'host@example.test', 'Anna')`,
		`INSERT INTO apartment (id, owner_user_id, internal_name, active, permalink_token, created_at) VALUES
		 (11, 1, 'Flat A', 1, 'toka', '2026-01-01')`,
	)
	called := 0
	prev := AfterCreateStayClaim
	t.Cleanup(func() { AfterCreateStayClaim = prev })
	AfterCreateStayClaim = func(context.Context, *pgxpool.Pool, int64, int64, int64, string, string, int, time.Time) (bool, error) {
		called++
		return true, nil
	}
	res := executeOneStep(context.Background(), pool, 1, "prop-1", "create_stay",
		map[string]any{"property_id": int64(11), "date_from": "2026-12-10", "date_to": "2026-12-13", "guests": int64(0), "guest_email": "guest@example.test"}, "", "2026-12-01T10:00:00Z")
	if !res.OK {
		t.Fatalf("create_stay with zero guests failed: %+v", res)
	}
	if called != 0 {
		t.Fatalf("claim hook called with guests=0")
	}
}

func TestHavelCreateStayNoAuditWhenClaimHookFails(t *testing.T) {
	t.Setenv("UBYHOST_MAIL_BACKEND", "console")
	pool := havelTestPool(t)
	havelExec(t, pool,
		`INSERT INTO user_account (id, username, password_hash, role, created_at, email, display_name) VALUES
		 (1, 'host', 'x', 'host', '2026-01-01', 'host@example.test', 'Anna')`,
		`INSERT INTO apartment (id, owner_user_id, internal_name, active, permalink_token, created_at) VALUES
		 (11, 1, 'Flat A', 1, 'toka', '2026-01-01')`,
	)
	prev := AfterCreateStayClaim
	t.Cleanup(func() { AfterCreateStayClaim = prev })
	AfterCreateStayClaim = func(context.Context, *pgxpool.Pool, int64, int64, int64, string, string, int, time.Time) (bool, error) {
		return false, nil
	}
	res := executeOneStep(context.Background(), pool, 1, "prop-1", "create_stay",
		map[string]any{"property_id": int64(11), "date_from": "2026-12-10", "date_to": "2026-12-13", "guests": int64(2), "guest_email": "guest@example.test"}, "", "2026-12-01T10:00:00Z")
	if !res.OK {
		t.Fatalf("create_stay failed: %+v", res)
	}
	rid, _ := res.Data["reservation_id"].(int64)
	var auditN int
	if err := pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM audit WHERE action = 'guest_link_sent_on_create' AND detail = $1`,
		fmt.Sprintf("reservation=%d", rid)).Scan(&auditN); err != nil || auditN != 0 {
		t.Fatalf("audit count=%d err=%v, want 0 when claim hook returns false", auditN, err)
	}
}
