# 2108: Wire briefing + intake into Havel/MCP and add CI Havel Agent Eval Suite

Status: review
Depends on: 2106, 2107 | Base commit: 41fd6dd34 | Branch: cursor/phase2-leon-loop-and-trust-ladder-6ff9
Executor: Haiku 5.5 | Fits one session: 20 tool calls, 40k tokens

## 1. Objective

1. Expose `get_daily_briefing` (Brief 2106) and `parse_booking_email` (Brief 2107) in `go/internal/web/ai/havel_copilot_leon_tools.go` (shared by Havel Copilot and UbyHost MCP) and assert them in `go/internal/mcp/server_test.go`.
2. Add a deterministic CI-run Havel Agent Eval Suite (`go/internal/web/ai/havel_eval_test.go`) verifying tool-schema integrity, multi-question parallel tool execution, `parse_booking_email` end-to-end tool calls without DB, and unconditional Tier-3 hard blocks.

## 2. Context

Hard rules: UbyPort filing correctness (#1), privacy first (#2), no new dependencies (#4), Go first (#11), never push to `main` (#8).

Exact anchors (verify verbatim; if not found, STOP §8):
- `go/internal/web/ai/havel_copilot_leon_tools.go`: contains `get_trust_ladder_status` in `AgenticCopilotTools()` and `ExecuteLeonCopilotTool`.
- `go/internal/mcp/server_test.go`: contains `"draft_guide_card_from_question", "get_trust_ladder_status",`.

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/web/ai/havel_copilot_leon_tools.go` | edit | Add `get_daily_briefing` and `parse_booking_email` to `AgenticCopilotTools()` and dispatch both in `ExecuteLeonCopilotTool` |
| `go/internal/web/ai/havel_eval_test.go` | create | Deterministic CI eval suite covering full tool catalog schemas, multi-tool parallel turn loop, `parse_booking_email` execution, and Tier-3 hard blocks |
| `go/internal/mcp/server_test.go` | edit | Assert `get_daily_briefing` and `parse_booking_email` in `tools/list`, plus one `tools/call` for `parse_booking_email` on a synthetic Airbnb email |

No other file may change.

## 4. Steps

1. **Wire `get_daily_briefing` and `parse_booking_email` in `go/internal/web/ai/havel_copilot_leon_tools.go`.**
   - Import `github.com/jsfpechar-ops/jsfpecharoperations/go/internal/briefing` and `github.com/jsfpechar-ops/jsfpecharoperations/go/internal/intake`.
   - Add to `AgenticCopilotTools()`:
     - `get_daily_briefing`: description `"Return a unified daily host morning briefing (next 48h arrivals, critical & open exceptions, 30-day zero-touch rate, and properties ready for Autopilot)."`, parameters `{"type":"object","properties":{}}`.
     - `parse_booking_email`: description `"Deterministically parse a pasted Airbnb, Booking.com, or direct booking confirmation email into structured check-in/check-out dates, nights, guest count, and confirmation code for a create_stay proposal."`, parameters `{"type":"object","required":["raw_text"],"properties":{"raw_text":{"type":"string"}}}`.
   - Dispatch in `ExecuteLeonCopilotTool`:
     - `"get_daily_briefing"` -> calls `briefing.BuildDailyBriefing(ctx, tc.Pool, tc.OwnerID, tc.Now)`.
     - `"parse_booking_email"` -> requires non-empty `argStr(args, "raw_text")`, returns `intake.ParseBookingEmail(raw, tc.Now)` (works even when `tc.Pool == nil`).
2. **Update `go/internal/mcp/server_test.go`.**
   - Add `"get_daily_briefing"`, `"parse_booking_email"` to the expected tool list in `TestMCPInitializeToolsResourcesPromptsAndTier3Block`.
   - Add a `tools/call` check calling `parse_booking_email` with `"Airbnb confirmation HM9988AABB Check-in: 2026-12-10 Check-out: 2026-12-13 2 guests"` and assert the response contains `HM9988AABB` and `2026-12-10`.
3. **Create `go/internal/web/ai/havel_eval_test.go`.**
   - `TestHavelEvalToolCatalogIntegrity`: inspect `append(HavelCopilotTools(), AgenticCopilotTools()...)` — assert >= 18 unique tool names, every tool has non-empty description and valid JSON object schema with `"type": "object"`.
   - `TestHavelEvalMultiToolParallelTurn`: use `fakeCopilotGW` (defined in `havel_copilot_test.go`) returning 2 tool calls in turn 1 (`search_guide` + `parse_booking_email`) and a final answer in turn 2 — assert `RunCopilotTurn` executes BOTH tools in one round, emits `tool_start` + `tool_done` events for both, and returns the final answer cleanly.
   - `TestHavelEvalTier3HardBlocks`: test `ExecuteCopilotTool` with `propose_action_plan` for every Tier-3 action (`file_ubyport`, `delete_account`, `change_password`, `issue_invoice`, `reveal_passport`) and assert `res.IsError == true` for all 5.
   - Run all §6 commands and commit: `2108 step 1`.

## 5. Do not touch

- No Python edits, no `server.go` edits, no migrations, no new `UBYHOST_*` env vars.

## 6. Commands

```bash
cd go && gofmt -l internal/web/ai/ internal/mcp/ && go vet ./... && go build ./...
cd go && go test -count=1 ./internal/briefing/... ./internal/intake/... ./internal/web/ai/... ./internal/mcp/... ./cmd/ubyhost-web/... 2>&1 | tail -30
cd App && .venv/bin/python -m pytest tests/test_go_compose_env_parity.py -q --tb=short 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -15
```

## 7. Acceptance criteria

- [ ] `get_daily_briefing` and `parse_booking_email` are exposed in both Havel Copilot and UbyHost MCP.
- [ ] `havel_eval_test.go` passes in CI (`go test ./internal/web/ai/...`).
- [ ] All §6 commands pass with 0 errors.

## 8. Stop and ask

- Any anchor in §2 not found verbatim.
- Any test fails twice after one fix attempt.
- Reached 20 tool calls or ~40k tokens.

## 9. Report

Write `docs/tasks/2108-report.md` (<= 400 tokens), set `Status: review`, and commit (`2108 report`).
