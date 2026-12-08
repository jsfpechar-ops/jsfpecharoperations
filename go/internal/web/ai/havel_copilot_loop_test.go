package ai

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/aigateway"
)

func loopToolTurn(name, args string) aigateway.TurnResponse {
	return aigateway.TurnResponse{
		Provider: "gemini",
		Model:    "gemini-2.5-flash",
		ToolCalls: []aigateway.ToolCall{
			{ID: "tc_" + name, Name: name, Arguments: json.RawMessage(args)},
		},
	}
}

func loopTextTurn(text string) aigateway.TurnResponse {
	return aigateway.TurnResponse{Provider: "gemini", Model: "gemini-2.5-flash", Text: text}
}

func loopExhaustingTurns() []aigateway.TurnResponse {
	turns := make([]aigateway.TurnResponse, 0, havelCopilotMaxRounds)
	for i := 0; i < havelCopilotMaxRounds; i++ {
		turns = append(turns, loopToolTurn("search_guide", `{"query":"invoice"}`))
	}
	return turns
}

func loopTC(lang string) (*CopilotToolContext, CopilotContext) {
	today := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	tc := &CopilotToolContext{OwnerID: 1, Lang: lang, Today: today, Now: today.Add(8 * time.Hour)}
	hc := CopilotContext{Lang: lang, Device: "computer", Page: "invoices", Path: "/invoices", Today: today}
	return tc, hc
}

func TestHavelMaxRoundsWrapUpTurnReturnsText(t *testing.T) {
	turns := append(loopExhaustingTurns(), loopTextTurn("Summary: the guide has the invoice steps."))
	gw := &fakeCopilotGW{turns: turns}
	tc, hc := loopTC("en")

	reply, proposal, _, _, err := RunCopilotTurn(context.Background(), gw, tc, hc, nil, "how do invoices work", nil)
	if err != nil {
		t.Fatalf("RunCopilotTurn err: %v", err)
	}
	if proposal != nil {
		t.Fatalf("no proposal expected, got %+v", proposal)
	}
	if reply != "Summary: the guide has the invoice steps." {
		t.Fatalf("wrap-up reply = %q", reply)
	}
	if len(gw.calls) != havelCopilotMaxRounds+1 {
		t.Fatalf("expected %d model calls (5 tool rounds + wrap-up), got %d", havelCopilotMaxRounds+1, len(gw.calls))
	}
	wrap := gw.calls[len(gw.calls)-1]
	if len(wrap.Tools) != 0 {
		t.Fatalf("wrap-up turn must send no tools, got %d", len(wrap.Tools))
	}
	last := wrap.Messages[len(wrap.Messages)-1]
	if last.Role != "tool" || len(last.ToolResults) == 0 {
		t.Fatalf("wrap-up must include the last round's tool results, last message role=%q", last.Role)
	}
	if last.ToolResults[0].Name != "search_guide" {
		t.Fatalf("wrap-up tool result name = %q", last.ToolResults[0].Name)
	}
}

func TestHavelMaxRoundsEmptyWrapUpFallsBackLocalized(t *testing.T) {
	wantByLang := map[string]string{
		"cs": copilotMaxRoundsFallback("cs"),
		"en": copilotMaxRoundsFallback("en"),
		"vi": copilotMaxRoundsFallback("vi"),
	}
	for lang, want := range wantByLang {
		if strings.TrimSpace(want) == "" {
			t.Fatalf("fallback for %s is empty", lang)
		}
	}
	if wantByLang["cs"] == wantByLang["en"] || wantByLang["vi"] == wantByLang["en"] {
		t.Fatal("fallback text must be localized per language")
	}

	for _, lang := range []string{"cs", "en", "vi"} {
		t.Run(lang, func(t *testing.T) {
			turns := append(loopExhaustingTurns(), loopTextTurn("   "))
			gw := &fakeCopilotGW{turns: turns}
			tc, hc := loopTC(lang)

			reply, _, _, _, err := RunCopilotTurn(context.Background(), gw, tc, hc, nil, "question", nil)
			if err != nil {
				t.Fatalf("RunCopilotTurn err: %v", err)
			}
			if strings.TrimSpace(reply) == "" {
				t.Fatal("reply must never be empty after round exhaustion")
			}
			if reply != wantByLang[lang] {
				t.Fatalf("reply = %q, want localized fallback %q", reply, wantByLang[lang])
			}
		})
	}
}

func TestHavelMaxRoundsWrapUpErrorFallsBack(t *testing.T) {
	gw := &failingWrapUpGW{fakeCopilotGW: &fakeCopilotGW{turns: loopExhaustingTurns()}}
	tc, hc := loopTC("vi")

	reply, _, _, _, err := RunCopilotTurn(context.Background(), gw, tc, hc, nil, "question", nil)
	if err != nil {
		t.Fatalf("wrap-up failure must not surface as a turn error: %v", err)
	}
	if reply != copilotMaxRoundsFallback("vi") {
		t.Fatalf("reply = %q, want vi fallback", reply)
	}
}

type failingWrapUpGW struct {
	*fakeCopilotGW
}

func (f *failingWrapUpGW) StreamTurn(ctx context.Context, req aigateway.TurnRequest, onEvent aigateway.StreamCallback) (aigateway.TurnResponse, error) {
	if len(req.Tools) == 0 {
		f.calls = append(f.calls, req)
		return aigateway.TurnResponse{}, errors.New("upstream unavailable")
	}
	return f.fakeCopilotGW.StreamTurn(ctx, req, onEvent)
}

func TestHavelRunTurnSkipsEmptyHistoryMessages(t *testing.T) {
	gw := &fakeCopilotGW{turns: []aigateway.TurnResponse{loopTextTurn("Answer.")}}
	tc, hc := loopTC("en")
	history := []HavelThreadMessage{
		{Role: "havel", Content: ""},
		{Role: "host", Content: "  \n\t "},
		{Role: "host", Content: "Earlier question"},
		{Role: "havel", Content: "Earlier answer"},
		{Role: "havel", Content: "   "},
	}

	if _, _, _, _, err := RunCopilotTurn(context.Background(), gw, tc, hc, history, "Follow-up", nil); err != nil {
		t.Fatalf("RunCopilotTurn err: %v", err)
	}
	if len(gw.calls) != 1 {
		t.Fatalf("expected 1 model call, got %d", len(gw.calls))
	}
	msgs := gw.calls[0].Messages
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages (2 history + current), got %d: %+v", len(msgs), msgs)
	}
	want := []aigateway.Message{
		{Role: "user", Content: "Earlier question"},
		{Role: "assistant", Content: "Earlier answer"},
		{Role: "user", Content: "Follow-up"},
	}
	for i := range want {
		if msgs[i].Role != want[i].Role || msgs[i].Content != want[i].Content {
			t.Fatalf("message %d = %s/%q, want %s/%q", i, msgs[i].Role, msgs[i].Content, want[i].Role, want[i].Content)
		}
	}
	for i, m := range msgs {
		if strings.TrimSpace(m.Content) == "" {
			t.Fatalf("message %d has empty content and would poison the provider thread", i)
		}
	}
}

func TestHavelToolTraceLabelsCoverAllTools(t *testing.T) {
	tools := append(HavelCopilotTools(), AgenticCopilotTools()...)
	for _, td := range tools {
		for _, lang := range []string{"cs", "en", "vi"} {
			if label := copilotToolLabel(lang, td.Name); label == td.Name || strings.TrimSpace(label) == "" {
				t.Errorf("tool %q has no human-readable %s label (got %q)", td.Name, lang, label)
			}
		}
	}
}

func TestHavelToolTraceLabelsNewlyAddedTools(t *testing.T) {
	names := []string{
		"list_exceptions",
		"get_zero_touch_summary",
		"check_filing_readiness",
		"get_daily_briefing",
		"parse_booking_email",
		"draft_guide_card_from_question",
		"get_trust_ladder_status",
		"list_guest_questions",
		"list_property_guide_cards",
	}
	for _, name := range names {
		for _, lang := range []string{"cs", "en", "vi"} {
			if label := copilotToolLabel(lang, name); label == name {
				t.Errorf("%s label missing for %s", name, lang)
			}
		}
	}
}

func TestHavelCopilotStayCreationFlowProposesPendingPlan(t *testing.T) {
	pool := havelTestPool(t)
	havelExec(t, pool,
		`INSERT INTO user_account (id, username, password_hash, role, created_at, email, display_name) VALUES
		 (1, 'host', 'x', 'host', '2026-01-01', 'host@example.test', 'Anna')`,
		`INSERT INTO apartment (id, owner_user_id, internal_name, active, permalink_token, created_at) VALUES
		 (21, 1, 'Vivus Test', 1, 'vivus', '2026-01-01')`,
	)
	ctx := context.Background()
	tc, hc := loopTC("en")
	tc.Pool = pool
	tc.Store = CopilotStore{Pool: pool}
	thread, err := tc.Store.CreateThread(ctx, 1, "Stay", "/", "", nil, tc.Now)
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	tc.ThreadID = &thread.ID

	planArgs := `{"summary":"Create stay for Nguyen Thu Phuong","steps":[{"type":"create_stay","params":{"property_id":21,"date_from":"2026-12-08","date_to":"2026-12-09","guests":1,"summary":"Nguyen Thu Phuong"}}]}`
	finalText := "I prepared the stay for Nguyen Thu Phuong at Vivus Test on 2026-12-08 to 2026-12-09. Confirm the card to save it."
	gw := &fakeCopilotGW{turns: []aigateway.TurnResponse{
		loopToolTurn("list_properties", `{}`),
		loopToolTurn("propose_action_plan", planArgs),
		loopTextTurn(finalText),
	}}

	var proposalEvents int
	reply, proposal, _, _, err := RunCopilotTurn(ctx, gw, tc, hc, nil, "Create a stay for Nguyen Thu Phuong at Vivus Test, 8 to 9 Dec 2026, 1 guest", func(ev CopilotEvent) error {
		if ev.Type == "proposal" {
			proposalEvents++
		}
		return nil
	})
	if err != nil {
		t.Fatalf("RunCopilotTurn err: %v", err)
	}
	if reply != finalText {
		t.Fatalf("reply = %q", reply)
	}
	if proposal == nil || proposal.ID == "" {
		t.Fatal("expected a proposal from propose_action_plan")
	}
	if proposalEvents != 1 {
		t.Fatalf("expected exactly one proposal event, got %d", proposalEvents)
	}
	if proposal.Tier != 1 || len(proposal.Steps) != 1 {
		t.Fatalf("tier=%d steps=%d", proposal.Tier, len(proposal.Steps))
	}
	step := proposal.Steps[0]
	if step.Type != "create_stay" {
		t.Fatalf("step type = %q", step.Type)
	}
	if !strings.Contains(step.Detail, "2026-12-08 to 2026-12-09 (1 nights)") {
		t.Fatalf("step detail = %q", step.Detail)
	}

	if len(gw.calls) < 2 {
		t.Fatalf("expected tool rounds, got %d model calls", len(gw.calls))
	}
	listed := gw.calls[1].Messages[len(gw.calls[1].Messages)-1]
	if listed.Role != "tool" || len(listed.ToolResults) == 0 || !strings.Contains(listed.ToolResults[0].Content, "Vivus Test") {
		t.Fatalf("list_properties result must include Vivus Test, got %+v", listed)
	}

	stored, err := tc.Store.GetProposal(ctx, 1, proposal.ID)
	if err != nil {
		t.Fatalf("GetProposal: %v", err)
	}
	if stored == nil {
		t.Fatal("proposal was not persisted")
	}
	if stored.Status != "pending" {
		t.Fatalf("stored proposal status = %q, want pending", stored.Status)
	}
}
