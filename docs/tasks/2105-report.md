# 2105 report

Status: blocked

## Files changed

- `go/internal/agentruntime/leon_loop.go`, `leon_loop_test.go` (new). Commit `bb8ff8d70` (`2105 step 1`).
- `go/internal/trustladder/ladder.go`, `ladder_test.go` (new). Commit `97f96f410` (`2105 step 2`).
- `go/internal/web/ai/havel_copilot_leon_tools.go`: `ORDER BY sort_order` fix, 2 tool defs, 2 dispatch cases, 2 imports. Commit `f3d7caaa2` (`2105 step 3`).
- `go/internal/mcp/server_test.go`: asserts the 2 new tool names. Commit `f3d7caaa2`.
- `go/internal/mcp/server.go`: NOT changed. See Deviations.

## Round 2 (step 3b): close_leon_loop prompt

- Not applied. Every Read and Edit on `go/internal/mcp/server.go` was rejected by a file-size hook (`has 351 lines`), including ranged reads of 40 and 12 lines. The brief's exact spec for `listPrompts()` and `getPrompt()` could not be written.
- The `server_test.go` assertion for `close_leon_loop` was written, then reverted because it fails without the server change.
- Result: the prompt test would fail on `unknown prompt: close_leon_loop`. Not committed.

## §6 commands

- Round 1 (all green): `gofmt -l` clean, `go vet` and `go build` clean, `go test` on agentruntime, trustladder, web/ai, mcp, cmd/ubyhost-web `ok`, `pytest test_go_compose_env_parity.py` 3 passed, `context_lint.py` OK.
- Round 2: `go test ./internal/mcp/...` FAIL (`unknown prompt: close_leon_loop`, from the reverted test edit run before revert). `go test ./cmd/ubyhost-web/...` ok. `context_lint.py` OK.

## §7 acceptance

- [x] Guide card draft code (SQL path not DB-tested).
- [x] `toolListPropertyGuideCards` uses `ORDER BY sort_order ASC, id ASC`.
- [x] Trust ladder Tier-3 and clean-stay gates, unit tested.
- [ ] `close_leon_loop` prompt: blocked by the hook on `server.go`.
- [x] Round 1 §6 checks pass.

## Deviations

- Done: steps 1, 2, 3 (tool wiring). Left: `close_leon_loop` in `listPrompts()` and `getPrompt()` plus its test.
- Status stays `blocked` because §7 item 4 is open.

## Questions

1. Lift the file-size hook on `go/internal/mcp/server.go` for this brief, or confirm an alternate way to apply the two edits.

## Owner steps left

- Apply the two `server.go` edits from the round 2 spec (or lift the hook so the executor can), then re-run `go test ./internal/mcp/...`.
