# 2105: Phase 2 — Havel <-> Leon self-learning loop and Property Trust Ladder (Go-only)

Status: blocked
Depends on: none | Base commit: 48078a18b | Branch: cursor/phase2-leon-loop-and-trust-ladder-6ff9
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Implement two Phase 2 autonomous capabilities in pure Go (zero Python edits, zero new migrations):
1. **Havel <-> Leon Self-Learning Loop (`go/internal/agentruntime/leon_loop.go`):** turn any open escalated `guest_question` into a host-reviewable `guide_item` draft (`state = 'check'`, `source = 'guest_question'`, `visibility = 'booked'`), and fix the pre-existing `ORDER BY position` -> `ORDER BY sort_order` column bug in `toolListPropertyGuideCards`.
2. **Property Trust Ladder (`go/internal/trustladder/ladder.go`):** deterministic 3-tier per-property autonomy policy (`manual` | `supervised` | `autopilot`) enforcing hard Tier-3 blocks and clean-stay UbyPort auto-file gates, plus portfolio graduation readiness (`PortfolioStatus`).
3. **Live Havel & MCP tools (`go/internal/web/ai/havel_copilot_leon_tools.go`, `go/internal/mcp/server.go`):** expose `draft_guide_card_from_question` and `get_trust_ladder_status` to both Havel Copilot and UbyHost MCP, plus MCP prompt `close_leon_loop`.

## 2. Context

Hard rules: UbyPort filing correctness (#1), privacy first (#2 — zero guest PII), no new dependencies (#4), Go first (#11), never push to `main` (#8).

Verified Postgres schemas (`App/migrations_pg/00001_baseline.sql`):
- `guide_item`: `(id, apartment_id, topic, kind, title, location, steps, watch_out, video_url, visibility, state, source, sort_order, created_at, updated_at)`
  - `state CHECK IN ('missing', 'check', 'done', 'skipped')`
  - `source CHECK IN ('host', 'legacy', 'booking', 'airbnb', 'paste', 'ai', 'guest_question', 'url')`
  - `visibility CHECK IN ('everyone', 'booked', 'host')`
- `guest_question`: `(id, chat_id, apartment_id, message_id, summary, status, answer, urgent, triaged, created_at, answered_at)`
- `apartment`: `(id, owner_user_id, internal_name, automation_mode, archived_at, ...)`
- `audit`: `(at, actor, action, detail, owner_user_id)` — exact insert:
  `INSERT INTO audit (at, actor, action, detail, owner_user_id) VALUES ($1, $2, $3, $4, $5)`
  where `at` is `now.UTC().Format("2006-01-02T15:04:05+00:00")`.

Verified Go struct fields (`go/internal/telemetry/telemetry.go` — no need to open):
```go
type ZeroTouchSummary struct {
    WindowDays       int
    FromDate         string
    ToDate           string
    TotalStays       int
    ZeroTouchStays   int
    ZeroTouchRatePct float64
    RejectedFilings  int
    RejectedPer100   float64
    OpenExceptions   int
}
// Signature: telemetry.LiveZeroTouchSummary(ctx context.Context, pool *pgxpool.Pool, ownerID int64, windowDays int, now time.Time) (telemetry.ZeroTouchSummary, error)
```

Verified Go struct fields (`go/internal/actions/filing_target.go` — no need to open):
```go
// actions.CleanCheckResult has fields: ReadyToAutoFile bool, Blockers []CleanBlocker
```

Exact anchors (verify verbatim; if not found, STOP §8):
- `go/internal/web/ai/havel_copilot_leon_tools.go:16`: `func AgenticCopilotTools() []aigateway.ToolDef {`
- `go/internal/web/ai/havel_copilot_leon_tools.go:143`: `ORDER BY position ASC, id ASC LIMIT 50`
- `go/internal/mcp/server.go:340`: `case "triage_exceptions":`
- `go/internal/mcp/server_test.go:50`: `"calculate_ubyport_deadline", "check_reporting_duty",`

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/agentruntime/leon_loop.go` | create | `GuideCardDraft`, `BuildGuideCardDraft`, `DraftGuideCardFromQuestion` |
| `go/internal/agentruntime/leon_loop_test.go` | create | Unit tests for `BuildGuideCardDraft` |
| `go/internal/trustladder/ladder.go` | create | `Level`, `Decision`, `LevelFromAutomationMode`, `EvaluateAutonomy`, `SuggestUpgrade`, `PropertyLadderStatus`, `PortfolioLadderReport`, `PortfolioStatus` |
| `go/internal/trustladder/ladder_test.go` | create | Unit tests for `LevelFromAutomationMode`, `EvaluateAutonomy`, `SuggestUpgrade` |
| `go/internal/web/ai/havel_copilot_leon_tools.go` | edit | Fix `ORDER BY sort_order ASC, id ASC LIMIT 50`; add `draft_guide_card_from_question` and `get_trust_ladder_status` to `AgenticCopilotTools()` and `ExecuteLeonCopilotTool` |
| `go/internal/mcp/server.go` | edit | Add `close_leon_loop` prompt to `listPrompts()` and `getPrompt()` |
| `go/internal/mcp/server_test.go` | edit | Assert `draft_guide_card_from_question`, `get_trust_ladder_status`, and `close_leon_loop` prompt |

No other file may change.

## 4. Steps

1. **Create `go/internal/agentruntime/leon_loop.go` and `go/internal/agentruntime/leon_loop_test.go`.**
   - `GuideCardDraft` struct with JSON tags:
     `CardID int64`, `ApartmentID int64`, `PropertyName string`, `QuestionID int64`, `Topic string`, `Kind string`, `Title string`, `Steps string`, `State string`, `Source string`, `URL string`.
   - `BuildGuideCardDraft(questionSummary, answerHint string) GuideCardDraft`:
     - Trim whitespace from both inputs.
     - Infer `Topic` and `Kind` (same string) from lowercase `questionSummary` in this exact priority order:
       - contains `"wifi"`, `"wi-fi"`, `"internet"`, `"heslo"` -> `"wifi"`
       - contains `"check-in"`, `"checkin"`, `"key"`, `"lock"`, `"code"`, `"pin"`, `"klíč"`, `"zámek"` -> `"checkin"`
       - contains `"park"`, `"garage"`, `"car"`, `"auto"` -> `"parking"`
       - contains `"check-out"`, `"checkout"`, `"odjezd"`, `"luggage"`, `"bag"` -> `"checkout"`
       - contains `"quiet"`, `"smoke"`, `"pet"`, `"trash"`, `"rule"`, `"odpad"`, `"pravidl"` -> `"house_rules"`
       - otherwise -> `"custom"`
     - `Title`: `questionSummary` truncated to at most 80 runes (with `"…"` if truncated); if empty, `"Guest question"`.
     - `Steps`: trimmed `answerHint` truncated to 800 runes; if empty, `"Host to confirm answer for: " + Title`.
     - `State: "check"`, `Source: "guest_question"`.
   - `DraftGuideCardFromQuestion(ctx context.Context, pool *pgxpool.Pool, ownerID, questionID int64, answerHint string, now time.Time) (GuideCardDraft, error)`:
     - Require `pool != nil`, `ownerID > 0`, `questionID > 0`. Default `now` to `time.Now().UTC()` if zero.
     - Query:
       ```sql
       SELECT q.apartment_id, a.internal_name, COALESCE(q.summary, ''), COALESCE(q.answer, '')
       FROM guest_question q
       JOIN apartment a ON a.id = q.apartment_id
       WHERE q.id = $1 AND a.owner_user_id = $2
       ```
       If `pgx.ErrNoRows`, return error `"guest question not found"`.
     - If `strings.TrimSpace(answerHint) == ""` and `q.answer != ""`, use `q.answer`.
     - Build `draft := BuildGuideCardDraft(summary, answerHint)`.
     - Insert into `guide_item`:
       ```sql
       INSERT INTO guide_item (
           apartment_id, topic, kind, title, location, steps, watch_out, video_url,
           visibility, state, source, sort_order, created_at, updated_at
       ) VALUES ($1, $2, $3, $4, '', $5, '', '', 'booked', 'check', 'guest_question', 900, $6, $6)
       RETURNING id
       ```
       with `ts := now.UTC().Format("2006-01-02T15:04:05+00:00")`.
     - Write audit row:
       ```sql
       INSERT INTO audit (at, actor, action, detail, owner_user_id)
       VALUES ($1, 'havel', 'leon_guide_card_drafted', $2, $3)
       ```
       with detail `fmt.Sprintf("question=%d card=%d property=%d", questionID, cardID, aptID)`.
     - Populate `draft.CardID = cardID`, `draft.ApartmentID = aptID`, `draft.PropertyName = aptName`, `draft.QuestionID = questionID`, `draft.URL = fmt.Sprintf("/apartments/%d/leon", aptID)` and return it.
   - Write unit tests in `leon_loop_test.go` covering all 6 topic buckets, 80-rune title truncation, empty `answerHint` placeholder, and `pool == nil` error.
   - Run: `cd go && go test -count=1 ./internal/agentruntime/... 2>&1 | tail -30`
   - Commit: `2105 step 1`

2. **Create `go/internal/trustladder/ladder.go` and `go/internal/trustladder/ladder_test.go`.**
   - Types & constants:
     - `type Level string`: `LevelManual = "manual"`, `LevelSupervised = "supervised"`, `LevelAutopilot = "autopilot"`.
     - `type Decision string`: `DecisionAllow = "allow"`, `DecisionRequireApproval = "require_approval"`, `DecisionBlock = "block"`.
   - `LevelFromAutomationMode(mode string) Level`:
     - lowercase trimmed `"immediate"` or `"autopilot"` -> `LevelAutopilot`
     - `"scheduled"` or `"supervised"` -> `LevelSupervised`
     - anything else -> `LevelManual`
   - `EvaluateAutonomy(level Level, tier int, isUbyPortAutoFile bool, clean *actions.CleanCheckResult) (Decision, string)`:
     - `tier >= 3` -> `(DecisionBlock, "tier3_hard_blocked")`
     - `isUbyPortAutoFile`: if `level == LevelAutopilot && clean != nil && clean.ReadyToAutoFile && len(clean.Blockers) == 0` -> `(DecisionAllow, "clean_stay_autopilot")`, else `(DecisionRequireApproval, "clean_check_or_level_required")`
     - `tier == 0` -> `(DecisionAllow, "read_only")`
     - `tier == 1`: if `level == LevelAutopilot` -> `(DecisionAllow, "autopilot_tier1")`, else `(DecisionRequireApproval, "host_approval_required")`
     - default (`tier == 2`) -> `(DecisionRequireApproval, "tier2_requires_confirmation")`
   - `SuggestUpgrade(level Level, totalStays, rejectedFilings int, zeroTouchPct float64) (bool, string)`:
     - If `level == LevelAutopilot` -> `(false, "already_autopilot")`
     - If `totalStays >= 5 && rejectedFilings == 0 && zeroTouchPct >= 90.0` -> `(true, "ready_for_autopilot")`
     - Else -> `(false, "more_clean_stays_needed")`
   - Structs:
     - `PropertyLadderStatus`: `ApartmentID int64`, `PropertyName string`, `AutomationMode string`, `Level Level`, `CanGraduate bool`, `GraduateReason string`, `URL string` (all with snake_case JSON tags).
     - `PortfolioLadderReport`: `WindowDays int`, `ZeroTouchRatePct float64`, `TotalStays int`, `RejectedFilings int`, `Properties []PropertyLadderStatus`.
   - `PortfolioStatus(ctx context.Context, pool *pgxpool.Pool, ownerID int64, windowDays int, now time.Time) (PortfolioLadderReport, error)`:
     - Require `pool != nil`, `ownerID > 0`. Default `now` to `time.Now().UTC()` if zero.
     - Call `telemetry.LiveZeroTouchSummary(ctx, pool, ownerID, windowDays, now)`.
     - Query:
       ```sql
       SELECT id, internal_name, COALESCE(automation_mode, 'scheduled')
       FROM apartment
       WHERE owner_user_id = $1 AND archived_at IS NULL
       ORDER BY id ASC LIMIT 100
       ```
     - Map each row using `LevelFromAutomationMode`, `SuggestUpgrade(lvl, sum.TotalStays, sum.RejectedFilings, sum.ZeroTouchRatePct)`, and `URL: fmt.Sprintf("/apartments/%d/reporting", id)`.
   - Write unit tests in `ladder_test.go` covering `LevelFromAutomationMode`, Tier-3 hard block in all 3 levels, UbyPort auto-file allowed ONLY when `autopilot` + clean, Tier-1/2 rules, and `SuggestUpgrade` boundary cases.
   - Run: `cd go && go test -count=1 ./internal/trustladder/... 2>&1 | tail -30`
   - Commit: `2105 step 2`

3. **Wire into Havel Copilot and UbyHost MCP.**
   - In `go/internal/web/ai/havel_copilot_leon_tools.go`:
     - Fix `ORDER BY position ASC, id ASC LIMIT 50` -> `ORDER BY sort_order ASC, id ASC LIMIT 50`.
     - Add 2 tool definitions to `AgenticCopilotTools()`:
       - `draft_guide_card_from_question` (`required: ["question_id"]`, properties: `question_id` integer, `answer_hint` string)
       - `get_trust_ladder_status` (properties: `window_days` integer)
     - Dispatch both in `ExecuteLeonCopilotTool`:
       - `"draft_guide_card_from_question"` -> calls `agentruntime.DraftGuideCardFromQuestion(ctx, tc.Pool, tc.OwnerID, qid, argStr(args, "answer_hint"), tc.Now)`
       - `"get_trust_ladder_status"` -> calls `trustladder.PortfolioStatus(ctx, tc.Pool, tc.OwnerID, argInt(args, "window_days", 30, 1, 365), tc.Now)`
   - In `go/internal/mcp/server.go`:
     - Add prompt `close_leon_loop` to `listPrompts()` and `getPrompt()`.
   - In `go/internal/mcp/server_test.go`:
     - Add `"draft_guide_card_from_question"` and `"get_trust_ladder_status"` to the expected tools list and test `prompts/get` for `"close_leon_loop"`.
   - Run all §6 commands.
   - Commit: `2105 step 3`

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

- [ ] `go/internal/agentruntime/leon_loop.go` creates `guide_item` drafts (`state='check'`, `source='guest_question'`, `visibility='booked'`) strictly scoped to `owner_user_id` and writes an `audit` row.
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
