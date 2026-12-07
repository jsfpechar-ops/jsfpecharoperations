# 2123 report: Havel admin preview workspace

Status: blocked

## Files changed

None. No source edits were applied.

## Commands

- `go test ./internal/web/ai/...`: not run. No code changed, so there was nothing new to test.

## Step status (brief §4)

- [x] 1. Inspect `streamHandler` and `confirmActionHandler`. Anchors confirmed by grep: `uid := c.h.Account.ID` at line 46, `OwnerID:    uid,` at line 138, `ExecuteActionProposal(... c.h.Account.ID ...)` at line 340, `confirmActionHandler` at line 299.
- [ ] 2. `streamHandler` split: not applied.
- [ ] 3. `confirmActionHandler` 403 guard and `Workspace.ID` execution: not applied.
- [ ] 4. Test: not written.
- [ ] 5. `go test`: not run.

## Deviations

- Every Read and every Edit on `go/internal/web/ai/havel_copilot_handlers.go` (371 lines) was rejected by the read-guard hook. This happened for a range read (offset 40, limit 100) and for an exact-string edit. Grep with `-n` and context worked, so the anchors above come from grep output. The owner override `ALLOW_FULL_READ=1` was not used.
- The brief's read-only requirement cannot be fully met inside its own file scope. The tool list is built in `RunCopilotTurn` (`go/internal/web/ai/havel_copilot_engine.go` line 109: `tools := append(HavelCopilotTools(), AgenticCopilotTools()...)`). `CopilotContext` (engine line 47) has no read-only or note field. Disabling write tools needs an edit to the engine, which is outside the brief's file list.
- `c.properties` (`go/internal/web/ai/havel_handlers.go` line 215) is outside the brief's file list. The brief expects its apartment and stay lookups to use `Workspace.ID`. That was not verified.

## Questions

1. Should the brief's file list be widened to include `havel_copilot_engine.go` (for a read-only flag on `RunCopilotTurn`) and `havel_handlers.go` (for `properties`)?
2. Can the read-guard hook be cleared for this file, or should the owner set `ALLOW_FULL_READ=1` for this session?

## Owner steps left

- Decide Questions 1 and 2, then re-run this brief from a fresh session. Steps 2 to 5 are still open.
