# 2132 Report

Status: done

## Summary
- Added a `Tools: nil` wrap-up turn and localized `copilotMaxRoundsFallback` (`cs`/`en`/`vi`) in `RunCopilotTurn` when tool rounds exhaust without text or proposal.
- Skipped empty historical messages in `RunCopilotTurn` and prevented saving empty `"havel"` rows without a proposal in `streamHandler`.
- Added `cs`/`en`/`vi` tool trace labels for all 9 agentic/Leon tools in `copilotToolLabel`.
- Hardened `static/havel-copilot.js` stream completion, trailing buffer flushing, multi-round `accText` reset, and `/havel/actions/{id}/confirm` error display.
- Added unit + DB-backed tests in `go/internal/web/ai/havel_copilot_loop_test.go` (including end-to-end stay-creation proposal flow).

## Verification
- `go test ./internal/web/ai/... -count=1` with Postgres 16: PASS (0 skipped).
- `node --check static/havel-copilot.js`: PASS.
