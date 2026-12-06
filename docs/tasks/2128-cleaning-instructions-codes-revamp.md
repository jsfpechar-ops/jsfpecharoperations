# 2128: Revamp Cleaning Property Instructions & Door Access Code page + fix textarea resize overflow

Status: review
Depends on: none | Base commit: b19ed4762 | Branch: cursor/havel-calendar-phone-fixes-e45d
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Make `/cleaning/properties/{id}` ("Property instructions & codes") simple and self-explanatory:
1. Fix the textarea bug globally in v2 (`resize: vertical; max-width: 100%; box-sizing: border-box;`) and give `.cleaning-form textarea` a proper multi-line height (`min-height: 120px; height: auto;`) so it can never be squished to 1 line or dragged outside its card.
2. Combine the separate `Door access code` (TTLock) and `Saved manual code` cards into a single unified **Door access code** card with clear visual hierarchy (one primary button for instructions, secondary/inline controls for door codes, clearly styled links for timing & lock settings).

## 2. Context

In `go/internal/web/cleaning/hosttemplates/cleaning_settings.tmpl` (29 lines):
- Line 13: `<textarea id="property-instructions" name="instructions" rows="8" ...>` renders squished to 1 row and allows horizontal resize outside the card.
- Lines 16–27 split door access into two separate cards (one for TTLock, one for manual PIN with a second red primary button), confusing hosts.

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/web/cleaning/hosttemplates/cleaning_settings.tmpl` | edit | Unify `Door access code` (TTLock) and `Saved manual code` into one clean card (keeping both `<form>` actions, CSRF tokens, labels, and `data-confirm` intact!), use secondary button (`ui-btn-secondary`) for `Save manual code`, and group timing defaults cleanly |
| `App/app/static/list-filter-compact.css` | edit | Add global `body.v2 textarea { resize: vertical; max-width: 100%; box-sizing: border-box; }` plus clean `.cleaning-form textarea` (`min-height: 120px; height: auto; padding: 12px 14px; line-height: 1.5;`) and `.cleaning-code-divider` / `.cleaning-timing-row` styles |

No other file may change.

## 4. Steps

1. In `go/internal/web/cleaning/hosttemplates/cleaning_settings.tmpl`:
   - Keep Card 1 (`form` for `/cleaning/properties/{{.Home.ID}}`) clean: textarea + compact `.cleaning-timing-row` showing Checkout/Check-in times beside the `Edit timing in Properties` link + `Save instructions` primary button.
   - Merge Card 2 (`Door access code`) and Card 3 (`Saved manual code`) into a **single** `<section class="cleaning-panel cleaning-form card">`:
     - Top: `<h2>{{ct $.Lang "code"}}</h2>` + help tip + active code / warnings / remove code form (unchanged).
     - TTLock action row: `Create permanent TTLock code` (`ui-btn-secondary`) + `Open lock settings` (`ui-btn-quiet`).
     - Subtle divider `<hr class="cleaning-code-divider">`.
     - Manual code `<form aria-label="{{ct $.Lang "manual_code"}}" method="post" action="/cleaning/properties/{{.Home.ID}}/code/manual" ...>` inside the same card with `ui-btn-secondary` for `Save manual code` so the page has one clear primary action and one unified door-access card.
2. In `App/app/static/list-filter-compact.css`:
   - Add `body.v2 textarea { resize: vertical; max-width: 100%; box-sizing: border-box; }`
   - Add `body.v2 .cleaning-form textarea { min-height: 120px; height: auto; padding: 12px 14px; line-height: 1.5; }`
   - Add `.cleaning-code-divider { border: 0; border-top: 1px solid var(--border); margin: 18px 0; }` and clean flex layout for `.cleaning-code-actions`.
3. Run `cd /agent/repos/jsfpecharoperations/go && go test ./internal/web/cleaning/... 2>&1 | tail -30`.

## 5. Do not touch

- Do not remove any form action (`/cleaning/properties/{id}`, `/code/remove`, `/code/ttlock`, `/code/manual`), CSRF token, or `data-confirm` attribute.
- Keep Light mode only.

## 6. Commands

```bash
cd /agent/repos/jsfpecharoperations/go && go test ./internal/web/cleaning/... 2>&1 | tail -30
```

## 7. Acceptance

- [ ] Textareas in v2 only resize vertically and never overflow their card (`resize: vertical; max-width: 100%`).
- [ ] `Property instructions` textarea renders at comfortable multi-line height (`>= 120px`).
- [ ] `Door access code` and `Saved manual code` live together in one unified card with clear hierarchy.
- [ ] `go test ./internal/web/cleaning/...` passes.

## 8. Stop and ask

Stop and write a `blocked` report if an anchor is missing or a test fails twice.

## 9. Report

Write `docs/tasks/2128-report.md` (<= 600 tokens) and set `Status: review`.
