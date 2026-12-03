# 2105 report

Status: blocked

## Files changed

- `go/internal/agentruntime/leon_loop.go`, `leon_loop_test.go` (new). Commit `bb8ff8d70` (`2105 step 1`).
- `go/internal/trustladder/ladder.go`, `ladder_test.go` (new). Commit `97f96f410` (`2105 step 2`).
- `go/internal/web/ai/havel_copilot_leon_tools.go`: `ORDER BY sort_order` fix, 2 tool defs, 2 dispatch cases, 2 imports (`2105 step 3`).
- `go/internal/mcp/server_test.go`: asserts the 2 new tool names (`2105 step 3`).
- `go/internal/mcp/server.go`: not changed. MCP tools come from `ai.AgenticCopilotTools()`, so the new tools are exposed automatically.

## §6 commands (last lines)

- `gofmt -l` on the 4 dirs: no output (clean).
- `go vet ./... && go build ./...`: no output (clean).
- `go test` on agentruntime, trustladder, web/ai, mcp, cmd/ubyhost-web: all `ok`.
- `pytest tests/test_go_compose_env_parity.py`: `3 passed in 0.16s`.
- `python3 scripts/context_lint.py`: `context lint: OK` (warnings only, pre-existing).

## §7 acceptance

- [x] Guide card draft code with `state='check'`, `source='guest_question'`, `visibility='booked'`, owner-scoped query, audit insert. Unit tests cover the pure builder only; the SQL path has no DB test.
- [x] `toolListPropertyGuideCards` uses `ORDER BY sort_order ASC, id ASC`.
- [x] Trust ladder: Tier-3 block and clean-stay auto-file gate, unit tested.
- [ ] `close_leon_loop` prompt: not added (see Deviations). The two tools are exposed and tested.
- [x] §6 checks pass.

## Deviations

- Done: steps 1, 2, 3 except the prompt. Left: `close_leon_loop` prompt in `listPrompts()` and `getPrompt()`.
- Step 3 names the prompt but gives no name text, description, arguments or prompt body. I did not invent the copy.

## Questions

1. Give the `close_leon_loop` prompt: description, whether it takes arguments, and the exact prompt text for `getPrompt()`.

## Owner steps left

- None, except answering question 1.
