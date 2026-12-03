# 2105: Phase 2 — Havel <-> Leon self-learning loop and Property Trust Ladder (Go-only)

Status: blocked
Depends on: none | Base commit: 48078a18b | Branch: cursor/phase2-leon-loop-and-trust-ladder-6ff9
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Implement the first two Phase 2 autonomous capabilities in pure Go (zero Python edits, zero new migrations required today):
1. **Havel <-> Leon Self-Learning Loop (`go/internal/agentruntime/leon_loop.go`):** deterministically turn any open escalated `guest_question` into a host-reviewable `guide_item` draft (`state = 'check'`, `source = 'guest_question'`), plus fix the pre-existing `ORDER BY position` -> `ORDER BY sort_order` column bug in `toolListPropertyGuideCards`.
2. **Property Trust Ladder (`go/internal/trustladder/ladder.go`):** deterministic 3-tier per-property autonomy policy (`manual` | `supervised` | `autopilot`) enforcing hard Tier-3 blocks and clean-stay UbyPort auto-file gates, plus portfolio graduation readiness (`PortfolioStatus`).
3. **Live Havel & MCP tools (`go/internal/web/ai/havel_copilot_leon_tools.go`, `go/internal/mcp/server.go`):** expose `draft_guide_card_from_question` and `get_trust_ladder_status` to both Havel Copilot and UbyHost MCP, plus MCP prompt `close_leon_loop`.

## 2. Context

Hard rules: UbyPort filing correctness (#1), privacy first (#2 — zero guest PII in guide cards or trust-ladder output), no new dependencies (#4), Go first (#11), never push to `main` (#8).

Verified Postgres schema (`App/migrations_pg/00001_baseline.sql`):
- `guide_item`: `(id, apartment_id, topic, kind, title, location, steps, watch_out, video_url, visibility, state, source, sort_order, created_at, updated_at)`
  - `state CHECK IN ('missing', 'check', 'done', 'skipped')` — use `'check'` for host-review drafts.
  - `source CHECK IN ('host', 'legacy', 'booking', 'airbnb', 'paste', 'ai', 'guest_question', 'url')` — use `'guest_question'`.
  - `visibility CHECK IN ('everyone', 'booked', 'host')` — use `'booked'`.
  - Ordering column is `sort_order` (NOT `position`).
- `guest_question`: `(id, chat_id, apartment_id, message_id, summary, status, answer, urgent, triaged, created_at, answered_at)`.
- `apartment`: `(id, owner_user_id, internal_name, automation_mode, archived_at, ...)`.

Exact anchors (verify verbatim; if not found, STOP §8):
- `go/internal/web/ai/havel_copilot_leon_tools.go:16`: `func AgenticCopilotTools() []aigateway.ToolDef {`
- `go/internal/web/ai/havel_copilot_leon_tools.go:130`: `ORDER BY position ASC, id ASC LIMIT 50`
- `go/internal/mcp/server.go:290`: `case "triage_exceptions":`
- `go/internal/mcp/server_test.go:46`: `"calculate_ubyport_deadline", "check_reporting_duty",`

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/agentruntime/leon_loop.go` | create | `DraftGuideCardInput`, `GuideCardDraft`, `BuildGuideCardDraft` (pure), `DraftGuideCardFromQuestion` (owner-scoped Postgres insert into `guide_item` with `state='check'`, `source='guest_question'`, `visibility='booked'`, idempotent check by topic/title) |
| `go/internal/agentruntime/leon_loop_test.go` | create | Unit tests for `BuildGuideCardDraft` (sanitization, topic inference for wifi/checkin/parking/checkout/rules/custom, truncation, zero PII) |
| `go/internal/trustladder/ladder.go` | create | `Level` (`manual`/`supervised`/`autopilot`), `Decision` (`allow`/`require_approval`/`block`), `LevelFromAutomationMode`, `EvaluateAutonomy`, `PropertyLadderStatus`, `SuggestUpgrade`, `PortfolioStatus` (reads `apartment` + `telemetry.LiveZeroTouchSummary` per owner) |
| `go/internal/trustladder/ladder_test.go` | create | Unit tests for Tier-3 hard block across all levels, clean-stay UbyPort auto-file gate, Tier-1/2 decisions, and `SuggestUpgrade` threshold (>=5 stays, >=90% zero-touch, 0 rejected) |
| `go/internal/web/ai/havel_copilot_leon_tools.go` | edit | Fix `ORDER BY sort_order ASC, id ASC LIMIT 50` in `toolListPropertyGuideCards`; add `draft_guide_card_from_question` and `get_trust_ladder_status` to `AgenticCopilotTools()` and dispatch them in `ExecuteLeonCopilotTool` |
| `go/internal/mcp/server.go` | edit | Add `close_leon_loop` prompt to `listPrompts()` and `getPrompt()` |
| `go/internal/mcp/server_test.go` | edit | Assert `draft_guide_card_from_question`, `get_trust_ladder_status`, and `close_leon_loop` prompt in `TestMCPInitializeToolsResourcesPromptsAndTier3Block` |

No other file may change.

## 4. Steps

1. **Create `go/internal/agentruntime/leon_loop.go` and `leon_loop_test.go`.**
   - `BuildGuideCardDraft(questionSummary, answerHint string) GuideCardDraft` infers `Topic`/`Kind` (`wifi`, `checkin`, `parking`, `checkout`, `house_rules`, `custom`) from lowercase keywords, builds a clean short `Title` (<= 80 runes), and sets `Steps` from `answerHint` (or a clear host-to-fill placeholder if empty).
   - `DraftGuideCardFromQuestion(ctx, pool, ownerID, questionID int64, answerHint string, now time.Time) (GuideCardDraft, error)`:
     - Validates `pool != nil`, `ownerID > 0`, `questionID > 0`.
     - Loads `(q.apartment_id, a.internal_name, q.summary, q.answer)` joined to `apartment a` with `WHERE q.id = $1 AND a.owner_user_id = $2`. Returns error if not found (cross-tenant safe).
     - Inserts into `guide_item (apartment_id, topic, kind, title, location, steps, watch_out, video_url, visibility, state, source, sort_order, created_at, updated_at)` with `visibility='booked'`, `state='check'`, `source='guest_question'`, `sort_order=900`.
     - Writes an `audit` row (`actor='havel'`, `action='leon_guide_card_drafted'`, `owner_user_id=ownerID`).
   - Run: `cd go && go test -count=1 ./internal/agentruntime/... 2>&1 | tail -30`.
   - Commit: `2105 step 1`.

2. **Create `go/internal/trustladder/ladder.go` and `ladder_test.go`.**
   - Define `LevelManual = "manual"`, `LevelSupervised = "supervised"`, `LevelAutopilot = "autopilot"`.
   - `LevelFromAutomationMode(mode string) Level`: `"immediate"` / `"autopilot"` -> `LevelAutopilot`; `"scheduled"` / `"supervised"` -> `LevelSupervised`; else `LevelManual`.
   - `EvaluateAutonomy(level Level, tier int, isUbyPortAutoFile bool, clean *actions.CleanCheckResult) (Decision, string)`:
     - `tier >= 3` -> ALWAYS `(DecisionBlock, "tier3_hard_blocked")`.
     - `isUbyPortAutoFile` -> `(DecisionAllow, "clean_stay_autopilot")` ONLY when `level == LevelAutopilot && clean != nil && clean.ReadyToAutoFile && len(clean.Blockers) == 0`; otherwise `(DecisionRequireApproval, "clean_check_or_level_required")`.
     - `tier == 0` -> `(DecisionAllow, "read_only")`.
     - `tier == 1` -> `(DecisionAllow, "autopilot_tier1")` if `level == LevelAutopilot`, else `(DecisionRequireApproval, "host_approval_required")`.
     - `tier == 2` -> ALWAYS `(DecisionRequireApproval, "tier2_requires_confirmation")`.
   - `SuggestUpgrade(level Level, totalStays, rejectedStays int, zeroTouchPct float64) (bool, string)` recommends graduating `manual`/`supervised` -> `autopilot` when `totalStays >= 5 && rejectedStays == 0 && zeroTouchPct >= 90.0`.
   - `PortfolioStatus(ctx, pool, ownerID int64, windowDays int, now time.Time) (PortfolioLadderReport, error)` queries owned non-archived `apartment` rows (`id, internal_name, COALESCE(automation_mode, 'scheduled')`), calls `telemetry.LiveZeroTouchSummary`, and returns each property's `Level` + graduation recommendation.
   - Run: `cd go && go test -count=1 ./internal/trustladder/... 2>&1 | tail -30`.
   - Commit: `2105 step 2`.

3. **Wire into Havel Copilot and UbyHost MCP.**
   - In `go/internal/web/ai/havel_copilot_leon_tools.go`:
     - Fix `ORDER BY position ASC, id ASC LIMIT 50` -> `ORDER BY sort_order ASC, id ASC LIMIT 50` in `toolListPropertyGuideCards`.
     - Add `draft_guide_card_from_question` and `get_trust_ladder_status` to `AgenticCopilotTools()` and dispatch both in `ExecuteLeonCopilotTool`.
   - In `go/internal/mcp/server.go`:
     - Add `close_leon_loop` prompt to `listPrompts()` and `getPrompt()`.
   - In `go/internal/mcp/server_test.go`:
     - Assert `draft_guide_card_from_question`, `get_trust_ladder_status`, and `close_leon_loop` prompt.
   - Run §6 verification commands.
   - Commit: `2105 step 3`.

## 5. Do not touch

- No Python edits, no new migrations, no `docker-compose.yml` changes, no new `UBYHOST_*` env vars.

## 6. Commands

```bash
cd go && gofmt -l internal/agentruntime/ internal/trustladder/ internal/web/ai/ internal/mcp/
cd go && go vet ./... && go build ./...
cd go && go test -count=1 ./internal/agentruntime/... ./internal/trustladder/... ./internal/web/ai/... ./internal/mcp/... ./cmd/ubyhost-web/... 2>&1 | tail -30
cd App && .venv/bin/python -m pytest tests/test_go_compose_env_parity.py -q --tb=short 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance criteria

- [ ] `go/internal/agentruntime/leon_loop.go` creates `guide_item` drafts (`state='check'`, `source='guest_question'`, `visibility='booked'`) strictly scoped to `owner_user_id`.
- [ ] `toolListPropertyGuideCards` uses `ORDER BY sort_order ASC, id ASC`.
- [ ] `go/internal/trustladder/ladder.go` enforces Tier-3 hard blocks and clean-stay UbyPort auto-file gates across all levels.
- [ ] `draft_guide_card_from_question`, `get_trust_ladder_status`, and `close_leon_loop` are exposed in Havel Copilot and MCP and covered by tests.
- [ ] All §6 checks pass with 0 errors.

## 8. Stop and ask

- Any anchor in §2 not found verbatim.
- Any test fails twice after one fix attempt.
- Reached 25 tool calls or ~50k tokens (commit current step, write report with `Status: blocked`).

## 9. Report

Write `docs/tasks/2105-report.md` (<= 600 tokens): files changed, §6 command tails, §7 ticked, deviations, owner steps. Set `Status: review`.
