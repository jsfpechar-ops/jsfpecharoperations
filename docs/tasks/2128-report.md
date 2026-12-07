# 2128 report: Cleaning instructions and door access code revamp

Status: review

## Files changed

- `go/internal/web/cleaning/hosttemplates/cleaning_settings.tmpl`
  - Timing paragraph gets class `cleaning-timing-row`.
  - The separate `Saved manual code` card is merged into the single `Door access code` section.
  - Added `<hr class="cleaning-code-divider">` before the manual code form.
  - The manual form uses class `cleaning-code-manual` (no longer a card) and its save button is `ui-btn-secondary`.
  - All form actions, CSRF inputs, `data-confirm` attributes and the `manual_code` aria-label are unchanged.
- `App/app/static/list-filter-compact.css`
  - Appended after the last existing rule: `body.v2 textarea` (resize vertical, max-width 100%, border-box), `body.v2 .cleaning-form textarea` (min-height 120px, height auto), `.cleaning-code-divider`, `.cleaning-code-actions`, `.cleaning-timing-row`.

## Commands

- `cd go && go test ./internal/web/cleaning/... 2>&1 | tail -30`
  - `ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/cleaning	0.089s`

## Acceptance (brief section 7)

- [x] Textareas in v2 resize vertically only, max-width 100%.
- [x] Property instructions textarea gets min-height 120px.
- [x] Door access code and manual code share one card.
- [x] `go test ./internal/web/cleaning/...` passes.

## Deviations

- No per-step commits were made, because the user asked the orchestrator to commit. Nothing was pushed.
- `.cleaning-code-actions` is defined in CSS but not used in the template, as the brief lists only the CSS for it.
- No browser tests or screenshots were run: the brief names no browser test and no 390 px screenshot.

## Questions

None.

## Owner steps left

- Review and commit the changes, then open the PR.
