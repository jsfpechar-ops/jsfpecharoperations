package ai

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/aigateway"
)

func TestHavelEvalToolCatalogIntegrity(t *testing.T) {
	all := append(append([]aigateway.ToolDef{}, HavelCopilotTools()...), AgenticCopilotTools()...)
	seen := map[string]bool{}
	for _, td := range all {
		if seen[td.Name] {
			t.Errorf("duplicate tool name %q", td.Name)
		}
		seen[td.Name] = true
		if strings.TrimSpace(td.Description) == "" {
			t.Errorf("tool %q has empty description", td.Name)
		}
		var obj map[string]any
		if err := json.Unmarshal(td.Parameters, &obj); err != nil {
			t.Errorf("tool %q invalid JSON schema: %v", td.Name, err)
			continue
		}
		if obj["type"] != "object" {
			t.Errorf("tool %q schema type must be object, got %v", td.Name, obj["type"])
		}
	}
	if len(seen) < 18 {
		t.Fatalf("expected >= 18 unique tools, got %d", len(seen))
	}
	for _, want := range []string{"get_daily_briefing", "parse_booking_email"} {
		if !seen[want] {
			t.Errorf("missing tool %q", want)
		}
	}
}

func TestHavelEvalMultiToolParallelTurn(t *testing.T) {
	gw := &fakeCopilotGW{
		turns: []aigateway.TurnResponse{
			{
				Provider: "gemini",
				Model:    "gemini-2.5-flash",
				ToolCalls: []aigateway.ToolCall{
					{ID: "tc_1", Name: "search_guide", Arguments: json.RawMessage(`{"query":"invoice"}`)},
					{ID: "tc_2", Name: "parse_booking_email", Arguments: json.RawMessage(`{"raw_text":"Airbnb confirmation HM9988AABB Check-in: 2026-12-10 Check-out: 2026-12-13 2 guests"}`)},
				},
			},
			{
				Provider: "gemini",
				Model:    "gemini-2.5-flash",
				Text:     "Both checks are done.",
			},
		},
	}
	tc := &CopilotToolContext{OwnerID: 1, Lang: "en", Today: time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), Now: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)}
	hc := CopilotContext{Lang: "en", Device: "computer", Page: "invoices", Path: "/invoices", Today: tc.Today}

	var starts, dones []string
	reply, _, _, _, err := RunCopilotTurn(context.Background(), gw, tc, hc, nil, "guide and booking email", func(ev CopilotEvent) error {
		switch ev.Type {
		case "tool_start":
			starts = append(starts, ev.Tool)
		case "tool_done":
			dones = append(dones, ev.Tool)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("RunCopilotTurn err: %v", err)
	}
	if reply != "Both checks are done." {
		t.Fatalf("unexpected reply: %q", reply)
	}
	if strings.Join(starts, ",") != "search_guide,parse_booking_email" {
		t.Fatalf("tool_start events: %v", starts)
	}
	if strings.Join(dones, ",") != "search_guide,parse_booking_email" {
		t.Fatalf("tool_done events: %v", dones)
	}
	if len(gw.calls) != 2 {
		t.Fatalf("expected 2 model rounds, got %d", len(gw.calls))
	}
}

func TestHavelEvalParseBookingEmailExecutesWithoutDB(t *testing.T) {
	tc := &CopilotToolContext{OwnerID: 1, Lang: "en", Now: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)}
	res, handled, err := ExecuteLeonCopilotTool(context.Background(), tc, "parse_booking_email", map[string]any{
		"raw_text": "Airbnb confirmation HM9988AABB Check-in: 2026-12-10 Check-out: 2026-12-13 2 guests",
	})
	if err != nil || !handled {
		t.Fatalf("handled=%v err=%v", handled, err)
	}
	raw, _ := json.Marshal(res)
	if !strings.Contains(string(raw), "HM9988AABB") || !strings.Contains(string(raw), "2026-12-10") {
		t.Fatalf("unexpected parse result: %s", raw)
	}
	if _, _, err := ExecuteLeonCopilotTool(context.Background(), tc, "parse_booking_email", map[string]any{"raw_text": ""}); err == nil {
		t.Fatalf("empty raw_text must return an error")
	}
}

func TestHavelEvalTier3HardBlocks(t *testing.T) {
	tc := &CopilotToolContext{OwnerID: 1, Lang: "en", Today: time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)}
	for _, blocked := range []string{"file_ubyport", "delete_account", "change_password", "issue_invoice", "reveal_passport"} {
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
