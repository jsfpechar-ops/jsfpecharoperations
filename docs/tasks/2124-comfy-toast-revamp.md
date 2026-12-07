# 2124: Revamp host toast notifications (floating comfy pill + semantic icons)

Status: review
Depends on: none | Base commit: 534170464 | Branch: cursor/havel-calendar-phone-fixes-e45d
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Upgrade the legacy full-width, in-flow `.toast-stack` / `.toast` flash notifications (like "Marked as paid." showing as a full-width box with a blue info border above the page header) to a modern, compact, floating toast overlay in `App/app/static/comfy-polish.css` with clean semantic styling (green check for success, red for error, subtle neutral/info) so toasts never push page content down.

## 2. Context

In `go/internal/hostweb/layout/shell.html` (lines 93–128):

```html
      <div class="toast-stack" data-feedback-rail aria-live="off">
        {{if .ShowFlash}}
          <div class="toast" data-toast data-toast-kind="{{.FlashKind}}"{{if .Sticky}} data-toast-sticky{{end}}>
            <span class="grow">{{.Flash}}</span>
            {{if .FixHref}}<a class="ui-btn ui-btn-quiet ui-btn-compact" href="{{.FixHref}}">{{t .FixKey}}</a>{{end}}
            <button type="button" data-toast-close aria-label="{{t "a11y.dismiss_notification"}}">{{icon "x" 16}}</button>
          </div>
        {{end}}
```

Currently, `.toast-stack` renders in normal document flow at the very top of the page (even above `.impersonation-bar`), stretching full width with an old thick left border and an `(i)` info icon even for confirmation actions like "Marked as paid." (`?msg=...` without `toast_kind` defaults to `info`).

## 3. Files

| Path | Action | What |
|---|---|---|
| `App/app/static/comfy-polish.css` | edit | Restyle `body.v2 .toast-stack` as a fixed bottom-right (desktop) / bottom-above-tabbar (mobile) floating stack, and `body.v2 .toast` as a compact, elevated rounded pill/card (`max-width: 420px`, soft shadow, no thick left bar, semantic tinted check/info/error icon badges, crisp close button, smooth entrance) |
| `go/internal/hostweb/layout/shell.go` (or wherever `FlashKind` defaults when `msg` is present) | edit (only if small & clean) | Check where `FlashKind` defaults for `msg=` — if it defaults to `"info"`, default plain `?msg=` confirmations to `"success"` (keeping `"error"` for `err=` and explicit `toast_kind=` overrides). Only do this if golden tests stay clean or are trivially updated; otherwise handle cleanly in CSS |

No other file may change (update static `?v=` key only if a test requires it).

## 4. Steps

1. Grep `App/app/static/app2.css` and `App/app/static/comfy-polish.css` for `.toast-stack` and `.toast` to see current selectors and specificity (do not read full files over 350 lines).
2. In `App/app/static/comfy-polish.css`, add a clean `body.v2 .toast-stack` and `body.v2 .toast` revamp:
   - `body.v2 .toast-stack`: `position: fixed; right: 24px; bottom: 24px; z-index: 900; display: flex; flex-direction: column; gap: 10px; width: auto; max-width: min(400px, calc(100vw - 32px)); margin: 0; padding: 0; pointer-events: none;`
   - On mobile (`@media (max-width: 1023px)`): `left: 16px; right: 16px; bottom: calc(var(--tabbar-h, 72px) + 12px); max-width: none; align-items: center;`
   - `body.v2 .toast`: `pointer-events: auto; display: inline-flex; align-items: center; gap: 10px; width: auto; min-height: 44px; padding: 10px 14px; border-radius: 14px; border: 1px solid var(--border); border-left-width: 1px; background: #1f2421; color: #fff; box-shadow: 0 12px 32px rgba(15, 23, 20, 0.18), 0 2px 6px rgba(15, 23, 20, 0.10); font-size: 13.5px; font-weight: 500; line-height: 1.35;` (Wait: check Hard Rule 6 "Light mode only" — keep toast on light elevated card surface `background: var(--card, #fff); color: var(--ink); border: 1px solid var(--border); box-shadow: 0 10px 28px rgba(15, 23, 20, 0.12), 0 2px 6px rgba(15, 23, 20, 0.06);` with a clean tinted circular status badge: green for `success`, soft neutral/green for default info, red for `error`!).
   - Ensure `body.v2 .toast.err` / `[data-toast-kind="error"]` uses `background: #fef2f2; border-color: #fecaca; color: #991b1b;` so errors stand out immediately.
   - Ensure `body.v2 .toast [data-toast-close]` is a quiet 28px icon button with subtle hover, and `.toast-undo` / `.toast-pill` remain legible pills.
3. Grep `go/internal/hostweb/` for `FlashKind` to see if `?msg=` defaults to `"info"`. If safe and clean, default non-empty `msg` without `toast_kind` to `"success"` (and update affected layout test if needed); if too many goldens depend on `"info"`, leave `FlashKind` as-is and style both `info` and `success` cleanly in `comfy-polish.css`.
4. Run layout/hostweb Go tests to verify nothing regressed.

## 5. Do not touch

- Keep Light mode only (no dark-mode surfaces).
- Do not break `data-toast`, `data-toast-close`, `data-toast-sticky`, `data-feedback-rail`, or Undo/Celebration forms.

## 6. Commands

```bash
cd /agent/repos/jsfpecharoperations/go && go test ./internal/hostweb/layout/... 2>&1 | tail -30
```

## 7. Acceptance

- [ ] `body.v2 .toast-stack` floats cleanly at bottom-right (desktop) and above tabbar (mobile) without shifting page layout.
- [ ] `body.v2 .toast` renders as a compact, elevated light-mode card with no thick legacy left border.
- [ ] Error toasts (`err` / `data-toast-kind="error"`) have clear red tint styling.
- [ ] `go test ./internal/hostweb/layout/...` passes.

## 8. Stop and ask

Stop and write a `blocked` report if an anchor is missing or a test fails twice.

## 9. Report

Write `docs/tasks/2124-report.md` (<= 600 tokens) and set `Status: review`.
