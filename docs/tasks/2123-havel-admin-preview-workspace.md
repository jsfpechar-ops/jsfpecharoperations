# 2123: Fix Havel AI admin workspace preview (read Workspace.ID, read-only while impersonating)

Status: todo
Depends on: none | Base commit: 534170464 | Branch: cursor/havel-calendar-phone-fixes-e45d
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Fix Havel Copilot (`go/internal/web/ai/havel_copilot_handlers.go` and `go/internal/web/ai/havel_copilot_engine.go`) so that when an admin is previewing (impersonating) a customer's workspace, Havel reads the previewed workspace's data (`c.h.Workspace.ID`) instead of the admin's own account (`c.h.Account.ID`), keeps preview threads isolated from the customer (stored under `c.h.Account.ID`), and runs in read-only mode so admin preview cannot execute write proposals.

## 2. Context

In `go/internal/web/ai/havel_copilot_handlers.go`:
- Line 46 (`streamHandler`) currently sets `uid := c.h.Account.ID` and passes `uid` both for thread storage AND for workspace tool execution (`OwnerID` / `workspaceID`), causing Havel to look up the admin's own properties/stays instead of the previewed workspace's.
- Line 340 (`confirmActionHandler`) currently executes proposals against `c.h.Account.ID` without blocking when `c.h.Impersonating` is true.
- `go/internal/web/ai/havel_copilot_engine.go` defines `CopilotContext` (line 47) and `RunCopilotTurn` (line 96), where `tools := append(HavelCopilotTools(), AgenticCopilotTools()...)` (line 109) builds the tool list.
- `go/internal/session/session.go` provides `c.h.Account.ID` (the signed-in admin), `c.h.Workspace.ID` (the previewed customer), and `c.h.Impersonating` (`bool`, true iff `Workspace.ID != Account.ID`).

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/web/ai/havel_copilot_handlers.go` | edit | Split `accountID := c.h.Account.ID` (thread ownership & rate-limit isolation) from `workspaceID := c.h.Workspace.ID` (tools, workspace context, properties/stays lookups); set `ReadOnly: c.h.Impersonating` on `CopilotContext` and block `confirmActionHandler` with 403 when `c.h.Impersonating` is true |
| `go/internal/web/ai/havel_copilot_engine.go` | edit | Add `ReadOnly bool` to `CopilotContext`; when `hc.ReadOnly` is true, append a read-only preview note in `BuildCopilotSystem` and filter out write/proposal tools in `RunCopilotTurn` |
| `go/internal/web/ai/havel_copilot_handlers_test.go` (or existing copilot test file) | edit / create | Add unit test verifying that when `Impersonating` is true, Havel reads `Workspace.ID`'s properties/stays, stores threads under `Account.ID`, omits write tools, and rejects `confirmActionHandler` with 403 |

No other file may change.

## 4. Steps

1. Inspect `go/internal/web/ai/havel_copilot_handlers.go` around `streamHandler` (lines 40–220) and `confirmActionHandler` (lines 299–360) using range reads (<= 150 lines each).
2. In `streamHandler`:
   - Keep `accountID := c.h.Account.ID` for thread creation/lookup/messages (`store.CreateThread`, `store.GetThread`, `store.AppendMessage`, `store.ListMessages`) and rate limiting so admin preview conversations never leak into the customer's Havel thread list.
   - Use `workspaceID := c.h.Workspace.ID` for all workspace data/context/tool execution (`HavelToolContext{OwnerID: workspaceID, ...}`, apartment/stay context loading, `CanUseHavelActions` check).
   - When `c.h.Impersonating` is true, treat Havel as **read-only**: do not expose write/action proposals (pass read-only flag or disable actions so Havel can inspect and answer about the previewed workspace without mutating customer data) and append a brief system note telling Havel it is in read-only admin preview mode.
3. In `confirmActionHandler`:
   - If `c.h.Impersonating` is true, return HTTP 403 JSON error (`{"error": "Actions are disabled while previewing a workspace."}`) before claiming or executing any proposal.
   - Otherwise execute against `c.h.Workspace.ID` (which equals `c.h.Account.ID` when not impersonating).
4. Add a focused test covering impersonating read (`Workspace.ID` visible, thread owned by `Account.ID`) and blocked confirm (`403`).
5. Run `go test ./internal/web/ai/...`.

## 5. Do not touch

- Do not touch `leon_*.go`, auth/session code, or migrations.
- Never leak preview threads into `Workspace.ID`'s `havel_thread` rows.

## 6. Commands

```bash
cd /agent/repos/jsfpecharoperations/go && go test ./internal/web/ai/... 2>&1 | tail -30
```

## 7. Acceptance

- [ ] While `c.h.Impersonating` is true, Havel's tools and context query `c.h.Workspace.ID`.
- [ ] Preview threads remain stored under `c.h.Account.ID` (not visible to the customer).
- [ ] `confirmActionHandler` returns 403 while `c.h.Impersonating` is true.
- [ ] `go test ./internal/web/ai/...` passes.

## 8. Stop and ask

Stop and write a `blocked` report if an anchor is missing or a test fails twice.

## 9. Report

Write `docs/tasks/2123-report.md` (<= 600 tokens) and set `Status: review`.
