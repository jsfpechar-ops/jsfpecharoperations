# 2129: Fix Havel AI losing messages across Turbo page navigation

Status: todo
Depends on: none | Base commit: 5e8e0d3d3 | Branch: cursor/havel-calendar-phone-fixes-e45d
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Fix `App/app/static/havel-copilot.js` so that when a host navigates to another page via Turbo while chatting with Havel AI, the drawer stays open AND the active thread's messages are always re-rendered into the fresh page DOM instead of showing an empty welcome screen.

## 2. Context

In `App/app/static/havel-copilot.js` (lines 464–470):

```js
  function restoreActiveThread() {
    var savedId = 0;
    try { savedId = Number(sessionStorage.getItem(THREAD_KEY) || "0"); } catch (e) {}
    if (savedId > 0 && state.threadId !== savedId) {
      loadSavedThread(savedId);
    }
  }
```

Because Turbo replaces `<body>` (creating a brand-new empty `#havel-sheet` DOM) while keeping the JS module loaded in memory, `state.threadId` still equals `savedId` on the new page, so `state.threadId !== savedId` evaluates to `false` and `loadSavedThread(savedId)` is never called.

## 3. Files

| Path | Action | What |
|---|---|---|
| `App/app/static/havel-copilot.js` | edit | In `restoreActiveThread()`, reload `savedId` whenever `savedId > 0` and either `state.threadId !== savedId` OR the current drawer DOM has no rendered `.havel-msg` / `.havel-bubble` messages yet |
| `App/tests/static_versions.json` + templates referencing `havel-copilot.js?v=` | edit | Bump `havel-copilot.js?v=` cache key and update `static_versions.json` via `test_static_versions.py --write` |

## 4. Steps

1. In `App/app/static/havel-copilot.js`, update `restoreActiveThread()` so it checks whether the current `[data-havel-messages]` container is empty (no rendered messages) in addition to `state.threadId !== savedId`:
   ```js
   function restoreActiveThread() {
     var savedId = 0;
     try { savedId = Number(sessionStorage.getItem(THREAD_KEY) || "0"); } catch (e) {}
     var box = listEl();
     var hasMsgs = !!(box && box.querySelector("[data-havel-msg], .havel-msg, .havel-row"));
     if (savedId > 0 && (state.threadId !== savedId || !hasMsgs)) {
       loadSavedThread(savedId);
     }
   }
   ```
   (Verify the exact message element selector / container helper name in `havel-copilot.js` before editing.)
2. Bump `havel-copilot.js?v=` across templates and run `.venv/bin/python tests/test_static_versions.py --write`.
3. Verify with Playwright Chromium that navigating between two pages keeps the Havel drawer open and restores the thread messages.

## 5. Do not touch

- Do not touch backend AI routes or Leon.

## 6. Commands

```bash
cd /agent/repos/jsfpecharoperations/App && .venv/bin/python -m pytest tests/test_static_versions.py -q --tb=short 2>&1 | tail -30
```

## 7. Acceptance

- [ ] Navigating via Turbo with Havel open keeps the drawer open AND restores all messages of the active thread.
- [ ] Unsent draft text remains in `#havel-message`.
- [ ] `test_static_versions.py` passes.

## 8. Stop and ask

Stop and write a `blocked` report if an anchor is missing or a test fails twice.

## 9. Report

Write `docs/tasks/2129-report.md` (<= 600 tokens) and set `Status: review`.
