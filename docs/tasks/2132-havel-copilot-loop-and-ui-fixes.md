# 2132: Havel Copilot tool-loop fallback, thread hygiene, labels, and JS stream resilience

Status: done

## 1. Objective
Guarantee non-empty replies when Havel exhausts its tool loop, stop saving/replaying empty assistant messages, add localized labels for all agentic/Leon tools, and harden `static/havel-copilot.js` stream and confirm error handling.

## 2. Context
When `RunCopilotTurn` hit `havelCopilotMaxRounds` (5) on a tool call, it returned empty `replyText`, saved an empty `"havel"` row (which breaks subsequent Anthropic turns), and `static/havel-copilot.js` left the `•••` typing dots frozen. Nine tools also lacked localized trace labels, and confirm errors hid their reason.

## 3. Files
- `go/internal/web/ai/havel_copilot_engine.go`
- `go/internal/web/ai/havel_copilot_handlers.go`
- `static/havel-copilot.js`
- `go/internal/web/ai/havel_copilot_loop_test.go`

## 4. Steps
1. In `RunCopilotTurn`, run one final wrap-up `StreamTurn` with `Tools: nil` if `replyText` is empty and no proposal was created; fall back to `copilotMaxRoundsFallback(hc.Lang)` (`cs`/`en`/`vi`) if still empty or errored.
2. Skip empty historical messages in `RunCopilotTurn` and avoid saving empty `"havel"` rows without a proposal in `streamHandler`.
3. Add `cs`/`en`/`vi` labels in `copilotToolLabel` for all 9 agentic/Leon tools.
4. Harden `static/havel-copilot.js`: clear `•••` dots on empty `done` or early `chunk.done`, flush trailing SSE buffer, reset `accText` on `tool_start`, and display confirm error details (including localized `proposal_expired_or_used`).
5. Add unit and DB-backed end-to-end stay-creation tests in `go/internal/web/ai/havel_copilot_loop_test.go`.

## 5. Do not touch
Migrations, non-Havel static assets, non-AI Go packages.

## 6. Commands
From `go/`: `go test ./internal/web/ai/... -count=1 2>&1 | tail -30`
From repo root: `node --check static/havel-copilot.js`

## 7. Acceptance
- All `internal/web/ai` tests pass with 0 skipped DB tests.
- `node --check static/havel-copilot.js` exits 0.

## 8. Stop and ask
Any failing test outside `internal/web/ai`.

## 9. Report
`docs/tasks/2132-report.md`.
