# 2170: Prod CSS cache-bust, Property Hub alignment, Confirm dialog order & mobile Undo toast

Status: in-progress
Depends on: none | Base commit: 11d4183b0 | Branch: task/2170-prod-css-confirm-undo-polish
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Fix four immediate production UX bugs: (1) bump the stale `?v=` query strings on `app2.css` and `list-filter-compact.css` in `shell.html` so returning users stop receiving 1-year `immutable` pre-Dec-18 cached stylesheets; (2) left-align `.prop-strip.prop-strip-v2` so the Property Hub status strip stops shifting right on wide monitors; (3) put `Delete` first (danger) and `Cancel` second (secondary) inside a properly styled v2 `#confirm-dialog`; (4) make the archive toast `Undo` button a phone-friendly pill control and remove the doubled `• (i)` icon.

## 2. Context

Hard rules from `AGENTS.md`:
- Go first: edit Go layout template + `static/` CSS only.
- Light mode only. Auth forms work without JavaScript.
- UX gate: run browser layout lint on touched host pages, inspect 390/768/1280 screenshots, note findings in the report/PR.

Exact excerpts (anchors):

`go/internal/hostweb/layout/shell.html` lines 24-37:
```html
  <link rel="stylesheet" data-turbo-track="reload" href="/static/tokens.css?v=20261120-host-palette-1865bb">
  <link rel="stylesheet" data-turbo-track="reload" href="/static/app2.css?v=20261211-ultra-ia1">
  {{if and .ShowNav .HasPMS}}<link rel="stylesheet" data-turbo-track="reload" href="/static/ultra-shell.css?v=20261214-ultra-tabbar2">{{end}}
  {{if .ShowNav}}<link rel="stylesheet" data-turbo-track="reload" href="/static/command.css?v=20261103-0935">{{end}}
  {{if and .ShowNav .SignedIn}}<link rel="stylesheet" data-turbo-track="reload" href="/static/havel-copilot.css?v=20261205-2119">{{end}}
  <link rel="stylesheet" data-turbo-track="reload" href="/static/list-filter-compact.css?v=20261207-stayfee-v2">
  {{else}}
  <link rel="stylesheet" data-turbo-track="reload" href="/static/tokens.css?v=20261120-host-palette-1865bb">
  <link rel="stylesheet" data-turbo-track="reload" href="/static/app.css?v=20261201-growth">
  <link rel="stylesheet" data-turbo-track="reload" href="/static/components.css?v=20261103-0930">
  {{if .ShowNav}}<link rel="stylesheet" data-turbo-track="reload" href="/static/command.css?v=20261103-0935">{{end}}
  {{if and .ShowNav .SignedIn}}<link rel="stylesheet" data-turbo-track="reload" href="/static/havel-copilot.css?v=20261205-2119">{{end}}
  <link rel="stylesheet" data-turbo-track="reload" href="/static/list-filter-compact.css?v=20261207-stayfee-v2">
```

`go/internal/hostweb/layout/shell.html` lines 163-174:
```html
<dialog id="confirm-dialog" class="admin-dialog">
  <form method="post" id="confirm-form" class="admin-dialog-form">
    <h2 id="confirm-title" style="margin-top:0"></h2>
    <p id="confirm-body" class="small muted"></p>
    <div class="actions">
      <button class="btn" type="button" data-confirm-cancel>{{t "confirm.cancel"}}</button>
      <button class="btn primary" type="submit" data-confirm-proceed
              data-confirm-default-label="{{t "confirm.proceed"}}"
              data-confirm-archive-label="{{t "host.delete"}}">{{t "confirm.proceed"}}</button>
    </div>
  </form>
</dialog>
```

`static/app2.css` line 3792:
```css
body.v2 .prop-strip.prop-strip-v2{display:flex;flex-direction:column;gap:12px;margin:0 auto 18px;max-width:980px}
```

`static/app2.css` lines 2982-2991:
```css
body.v2 .toast-stack .toast[data-toast-kind="info"] form { margin: 0; }
body.v2 :is(.success-notice-next, .toast-stack .toast[data-toast-kind="info"] .toast-undo) {
  flex: none;
  display: inline-flex;
  align-items: center;
  min-height: 44px;
  padding: 0 8px;
  font-weight: 600;
}
body.v2 .toast-stack .toast[data-toast-kind="info"] .toast-undo { border: 0; background: transparent; font: inherit; font-size: 14px; font-weight: 700; color: var(--brand-ink, var(--ink)); text-decoration: underline; text-underline-offset: 2px; cursor: pointer; }
```

`static/list-filter-compact.css` lines 57-66:
```css
body.v2 .toast-stack .toast[data-toast-kind] {
  pointer-events: auto; display: inline-flex; align-items: center; gap: 10px; width: auto; max-width: 400px; min-height: 44px; margin: 0; padding: 10px 14px; border-radius: 14px; border: 1px solid #e4e2dc; border-left-width: 1px; background: #fff; color: var(--ink, #1c1c1a); box-shadow: 0 12px 32px rgba(15, 23, 20, 0.14), 0 2px 6px rgba(15, 23, 20, 0.08); font-size: 13.5px; font-weight: 500; line-height: 1.35; animation: comfy-toast-in 0.2s ease both;
}
body.v2 .toast-stack .toast[data-toast-kind]::before {
  content: ""; flex: 0 0 8px; width: 8px; height: 8px; border-radius: 50%; background: #6b6b65;
}
```

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/hostweb/layout/shell.html` | edit | Bump `app2.css` & `list-filter-compact.css` `?v=` tags; reorder `#confirm-dialog` buttons (`Delete` first as `ui-btn ui-btn-danger`, `Cancel` second as `ui-btn ui-btn-secondary`) |
| `go/internal/hostweb/layout/layout_test.go` | edit | Update expected `app2.css?v=...` string at line 600 |
| `go/internal/hostweb/layout/testdata/*.html` | edit | Update golden HTML snapshots for bumped CSS `?v=` tags and `#confirm-dialog` button order/classes |
| `static/app2.css` | edit | Left-align `.prop-strip.prop-strip-v2` (`margin:0 0 18px`); style `body.v2 dialog.admin-dialog` (rounded card, backdrop, mobile/desktop button layout); make `.toast-undo` a phone-friendly pill button |
| `static/list-filter-compact.css` | edit | Hide duplicate `.toast::before` dot when `.feedback-card-icon` is present; keep phone toast full-width with clean alignment |
| `docs/tasks/2170-prod-css-confirm-undo-polish.md` | edit | Update Status to `in-progress`, then `review` |
| `docs/tasks/2170-report.md` | create | Execution report with 390/768/1280 checks |

No other file may change.

## 4. Steps

1. Set `Status: in-progress` in `docs/tasks/2170-prod-css-confirm-undo-polish.md`.
2. In `go/internal/hostweb/layout/shell.html`:
   - Change `/static/app2.css?v=20261211-ultra-ia1` to `/static/app2.css?v=20261219-ux-polish1`.
   - Change both occurrences of `/static/list-filter-compact.css?v=20261207-stayfee-v2` to `/static/list-filter-compact.css?v=20261219-ux-polish1`.
   - Replace the `<div class="actions">` inside `<dialog id="confirm-dialog" class="admin-dialog">` with:
     ```html
         <div class="actions confirm-dialog-actions">
           <button class="ui-btn ui-btn-danger" type="submit" data-confirm-proceed
                   data-confirm-default-label="{{t "confirm.proceed"}}"
                   data-confirm-archive-label="{{t "host.delete"}}">{{t "confirm.proceed"}}</button>
           <button class="ui-btn ui-btn-secondary" type="button" data-confirm-cancel>{{t "confirm.cancel"}}</button>
         </div>
     ```
3. Update `go/internal/hostweb/layout/layout_test.go` (line 600) and the golden HTML files in `go/internal/hostweb/layout/testdata/*.html` to match the bumped `?v=20261219-ux-polish1` URLs and `#confirm-dialog` markup.
   Run `cd go && go test ./internal/hostweb/layout/... 2>&1 | tail -30` — expect PASS.
4. In `static/app2.css`:
   - At line 3792, change `margin:0 auto 18px;max-width:980px` to `margin:0 0 18px;max-width:720px` so the Property Hub status strip shares the exact left edge and 720 px measure of `.prop-settings-hub`.
   - Replace the `.toast-undo` rule at line 2991 with a phone-friendly pill button:
     ```css
     body.v2 .toast-stack .toast[data-toast-kind="info"] .toast-undo {
       min-height: 44px;
       padding: 8px 16px;
       border: 1px solid var(--line, #e4e2dc);
       border-radius: 999px;
       background: var(--side2, #f4f2ee);
       font: inherit;
       font-size: 14px;
       font-weight: 700;
       color: var(--ink, #1c1c1a);
       text-decoration: none;
       white-space: nowrap;
       cursor: pointer;
     }
     body.v2 .toast-stack .toast[data-toast-kind="info"] .toast-undo:hover {
       background: var(--surface-hover, #ebe8e1);
     }
     @media (max-width: 767px) {
       body.v2 .toast-stack .toast[data-toast-kind="info"] form {
         flex: 1 1 100%;
         order: 3;
         margin-top: 6px;
       }
       body.v2 .toast-stack .toast[data-toast-kind="info"] .toast-undo {
         width: 100%;
         justify-content: center;
       }
     }
     ```
   - Add v2 dialog styling for `body.v2 dialog.admin-dialog` (at the end of `static/app2.css`):
     ```css
     /* 2170: v2 confirm & unsaved dialogs (warm rounded card; Delete first, Cancel neutral) */
     body.v2 dialog.admin-dialog {
       width: min(400px, calc(100vw - 32px));
       max-width: calc(100vw - 32px);
       padding: 20px;
       border: 1px solid var(--line, #e4e2dc);
       border-radius: 16px;
       background: var(--s, #fff);
       color: var(--ink, #1c1c1a);
       box-shadow: 0 18px 48px rgba(15, 23, 20, 0.18);
     }
     body.v2 dialog.admin-dialog::backdrop {
       background: rgba(22, 25, 27, 0.45);
     }
     body.v2 dialog.admin-dialog .admin-dialog-form {
       display: flex;
       flex-direction: column;
       gap: 12px;
       margin: 0;
     }
     body.v2 dialog.admin-dialog #confirm-title:empty {
       display: none;
     }
     body.v2 dialog.admin-dialog #confirm-body {
       margin: 0;
       font-size: 15px;
       line-height: 1.45;
       color: var(--ink, #1c1c1a);
     }
     body.v2 dialog.admin-dialog .confirm-dialog-actions {
       display: flex;
       flex-direction: column;
       gap: 10px;
       margin-top: 4px;
     }
     body.v2 dialog.admin-dialog .confirm-dialog-actions .ui-btn {
       width: 100%;
       min-height: 44px;
       justify-content: center;
     }
     @media (min-width: 640px) {
       body.v2 dialog.admin-dialog .confirm-dialog-actions {
         flex-direction: row;
         justify-content: flex-end;
       }
       body.v2 dialog.admin-dialog .confirm-dialog-actions .ui-btn {
         width: auto;
       }
     }
     ```
5. In `static/list-filter-compact.css` right after `body.v2 .toast-stack .toast[data-toast-kind]::before`, suppress the dot when `.feedback-card-icon` is already rendered so the toast never shows both `•` and `(i)`:
   ```css
   body.v2 .toast-stack .toast[data-toast-kind]:has(.feedback-card-icon)::before { display: none; }
   ```
   And inside `@media (max-width: 1023px)` make the toast expand cleanly on phone:
   ```css
   body.v2 .toast-stack .toast[data-toast-kind] { width: 100%; max-width: 420px; }
   ```
6. Run Go layout tests + Playwright layout lint (`tests/test_go_pages_layout_lint_browser.py`), inspect 390/768/1280 screenshots of the Property Hub, confirm dialog, and archive Undo toast.
7. Run `python3 scripts/context_lint.py 2>&1 | tail -30` — expect exit 0.
8. Set `Status: review` in `docs/tasks/2170-prod-css-confirm-undo-polish.md`, write `docs/tasks/2170-report.md`, and open a draft PR on `task/2170-prod-css-confirm-undo-polish`.

## 5. Do not touch

- Any file outside §3.
- `main` branch.
- `static/app.js` confirm handler logic (button hooks `data-confirm-proceed` and `data-confirm-cancel` remain identical).

## 6. Commands

```bash
cd go && go test ./internal/hostweb/layout/... 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -30
```

Expected: `ok` and exit 0.

## 7. Acceptance

- [ ] `shell.html` references `/static/app2.css?v=20261219-ux-polish1` and `/static/list-filter-compact.css?v=20261219-ux-polish1`.
- [ ] `.prop-strip.prop-strip-v2` aligns flush-left with `.prop-settings-hub` at 1280 px and 1600 px.
- [ ] `#confirm-dialog` renders as a rounded v2 card with `Delete` first (danger) and `Cancel` second (secondary neutral).
- [ ] Archive toast renders a single icon (no doubled `• (i)`) and a full-width 44 px pill `Undo` button on 390 px mobile.
- [ ] `go test ./internal/hostweb/layout/...` and `python3 scripts/context_lint.py` pass.

## 8. Stop and ask

Stop, and write the report, if:
- an excerpt is not found;
- a test fails twice;
- you reach 25 tool calls or about 50k tokens;
- a file outside §3 needs a change.

## 9. Report

Write `docs/tasks/2170-report.md` (600 tokens at most) and set `Status: review`.

## Risk list (for the reviewer)

- `go/internal/hostweb/layout/shell.html`
- `static/app2.css`
- `static/list-filter-compact.css`

## Owner steps

1. Check the 390 px and 1280 px screenshots in the PR (Property Hub, Delete confirm dialog, Archived Undo toast).
2. Merge via `scripts/merge-pr-on-green.sh` when CI is green (auto-deploys and immediately busts the stale 1-year CSS cache for all users).
