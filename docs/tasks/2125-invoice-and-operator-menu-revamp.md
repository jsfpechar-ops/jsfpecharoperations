# 2125: Revamp Invoice Details, New Invoice Form (mandatory operator picker), and Operator Overflow Menu

Status: review
Depends on: none | Base commit: 534170464 | Branch: cursor/havel-calendar-phone-fixes-e45d
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Revamp the legacy invoice UI and operator overflow menu to match UbyHost's modern comfy design system:
1. Fix the operator `⋮` overflow menu when delete is disabled (`.row-menu-explanation` muted, compact, clean separator).
2. Redesign the Operator `Invoice details` form (`entity_editor.tmpl` + CSS): proper horizontal Czech bank account row (`Prefix - Account / Bank`), balanced 2-column form grid, secondary `Fill from register` button, clean collapsible `More invoice options` matching field width.
3. Redesign the New Invoice page (`pages_new.go`, `form.tmpl`, + CSS): always require picking from the workspace's saved operators (mandatory dropdown pre-selected to the property's operator — never free-text), replace the giant full-width gray `Use the guest's details` bar with a crisp compact pill button, align `Items` rows cleanly on one horizontal row, clean up `Payment` & `Language` sections, and polish the `Total / Preview / Issue invoice` footer bar.

## 2. Context

- `go/internal/web/properties/templates/lists.tmpl` lines 41–42 render `.row-menu-explanation` below disabled `Delete`.
- `go/internal/web/properties/templates/entity_editor.tmpl` lines 51–137 render `entities.register_lookup` and `entities.invoice_fields`.
- `go/internal/web/invoices/pages_new.go` lines 106–108 currently collapse `list` to `[]entity{*e}` when the property has an operator; keeping all workspace operators in `list` while pre-selecting `e` lets the host choose among their verified operators (and server-side validation already requires a valid workspace `entity_id`).
- `go/internal/web/invoices/templates/form.tmpl` renders the New Invoice form.

## 3. Files

| Path | Action | What |
|---|---|---|
| `App/app/static/comfy-polish.css` | edit | Add clean styles for `.row-menu-explanation`, `.account-parts` (3-col bank row), `.entity-form` / `.invoice-more` 2-col grid & neutral summary, and `.invoice-form` revamped comfy cards (operator header bar, compact guest-prefill pill, aligned item rows, clean language/payment layout, crisp footer bar) |
| `go/internal/web/properties/templates/entity_editor.tmpl` | edit | Use `class="btn soft"` (secondary) for `Fill from register` inside `entities.register_lookup` |
| `go/internal/web/invoices/pages_new.go` | edit | Keep all workspace operators in `list` (pre-selecting the stay's operator `e`) so hosts with multiple operators can pick one from their verified operators, while keeping mandatory server-side operator validation |
| `go/internal/web/invoices/pages_new_test.go` (or existing invoice tests) | edit / create | Add/update tests verifying operator selection & mandatory workspace-operator validation |

No other file may change unless golden tests directly assert the updated HTML/behavior.

## 4. Steps

1. In `App/app/static/comfy-polish.css`:
   - Style `body.v2 .row-menu-item[aria-disabled="true"]` (`opacity: 0.45; cursor: not-allowed; pointer-events: none;`) and `body.v2 .row-menu-explanation` (`padding: 4px 12px 8px; font-size: 12px; line-height: 1.4; color: var(--ink3); max-width: 220px; white-space: normal;`).
   - Style `body.v2 .account-parts` as a clean 3-column horizontal grid (`display: grid; grid-template-columns: minmax(76px, 1fr) minmax(140px, 2fr) minmax(84px, 1fr); gap: 10px; max-width: 560px;`) collapsing to 1 column on `< 540px`.
   - Style `body.v2 .entity-form .grid` (`display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 14px; max-width: 680px;`) and `body.v2 .entity-form details.invoice-more` (`max-width: 680px; border: 1px solid var(--border); border-radius: var(--radius-md); padding: 12px 16px; background: var(--canvas-subtle);`) with neutral `color: var(--ink)` summary text instead of red.
   - Style `body.v2 .invoice-form` sections cleanly: card framing, compact inline button for `Use the guest's details` (not full-width gray bar), aligned horizontal item rows (`grid-template-columns: 90px 100px 140px auto` on desktop), neutral `<details>` summary color (`var(--ink)` instead of red), and clean total/actions footer.
2. In `go/internal/web/properties/templates/entity_editor.tmpl`, change `Fill from register` in `entities.register_lookup` from `class="btn"` to `class="btn soft"`.
3. In `go/internal/web/invoices/pages_new.go`, remove the `list = []entity{*e}` collapse on lines 106–108 so all workspace operators remain selectable (with `e` pre-selected as the default). Verify POST creation still strictly validates that `entity_id` belongs to `c.owner` (mandatory saved operator, cannot submit arbitrary operator).
4. Run Go tests for `invoices` and `properties` packages and verify all pass.

## 5. Do not touch

- Do not weaken server-side `entity_id` ownership validation on invoice creation/issuing.
- Keep Light mode only, no new dependencies.

## 6. Commands

```bash
cd /agent/repos/jsfpecharoperations/go && go test ./internal/web/invoices/... ./internal/web/properties/... 2>&1 | tail -30
```

## 7. Acceptance

- [ ] Disabled Delete + explanation in operator `⋮` menu is muted, compact, and cleanly padded.
- [ ] `Invoice details` renders a 3-column Czech bank account row, 2-column grid, secondary `Fill from register`, and neat `More invoice options` box.
- [ ] New Invoice always lets the host pick from their saved operators (mandatory, pre-selected to property's operator) and never allows free-text operator entry.
- [ ] New Invoice form sections (Customer, Items, Payment, Language, Footer) are cleanly styled in comfy light-mode layout.
- [ ] `go test ./internal/web/invoices/... ./internal/web/properties/...` passes.

## 8. Stop and ask

Stop and write a `blocked` report if an anchor is missing or a test fails twice.

## 9. Report

Write `docs/tasks/2125-report.md` (<= 600 tokens) and set `Status: review`.
