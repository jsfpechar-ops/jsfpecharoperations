# 2125 report: invoice and operator menu revamp

Status: review
Branch: cursor/havel-calendar-phone-fixes-e45d (not committed; orchestrator commits per brief)

## Files changed

- `App/app/static/comfy-polish.css`: appended the brief's step 1 rules at the end of the file (row-menu disabled item and explanation, `.account-parts` 3-col grid collapsing under 540px, `.entity-form .grid` 2-col, `details.invoice-more` box, `.invoice-form` cards, guest-prefill pill, `.item-row` grid, `.invoice-footer`).
- `go/internal/web/properties/templates/entity_editor.tmpl`: `Fill from register` button in `entities.register_lookup` changed from `class="btn"` to `class="btn soft"` (line 55 only).
- `go/internal/web/invoices/pages_new.go`: removed the `list = []entity{*e}` collapse (old lines 106-108). All workspace operators stay selectable; the stay's operator is still pre-selected via `st.EntityID` in `chosenEntity`.
- `docs/tasks/2125-invoice-and-operator-menu-revamp.md`: `Status: review`.

## Commands

- `cd go && go test ./internal/web/invoices/... ./internal/web/properties/... 2>&1 | tail -30`
  - `ok  github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/invoices 0.043s`
  - `ok  github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/properties 0.120s`

## Brief section 7 checklist

- [ ] Disabled Delete and explanation muted and compact: CSS added, not visually checked.
- [ ] Invoice details 3-col bank row, 2-col grid, secondary button, More options box: CSS added, template only changed for the button. The `.account-parts` and `.entity-form .grid` classes are not yet in the templates, so these rules currently have no effect.
- [x] New Invoice lets the host pick from saved operators, pre-selected to the stay's operator. Server validation is unchanged: `chosenEntity` only maps to entries in `list`, and `list` comes from `entities(ctx, c.pool, c.owner)`.
- [ ] New Invoice form layout (`form.tmpl`, Items, Payment, Language, Footer): CSS added only. `form.tmpl` was not edited, so the `.invoice-form` and `.item-row` classes are not applied yet.
- [x] Go tests pass.

## Deviations

- Step 2 anchor: the literal text `Fill from register` is not in `entity_editor.tmpl`. The button is `{{t "ares.fill"}}` inside `entities.register_lookup` (line 55). Changed that one button only.
- Step 1 gives no anchor or command. Rules were appended at the end of `comfy-polish.css`.
- Brief section 3 lists a test file as "edit / create", but no step asks for new tests. None were added.
- The brief's section 4 covers only CSS, one template class, and the Go collapse. `form.tmpl` and the `.invoice-form` / `.item-row` / `.account-parts` / `.entity-form` markup hooks were not touched, so the layout acceptance items are not met yet.

## Questions

- Should `form.tmpl` and `entity_editor.tmpl` get the class hooks (`invoice-form`, `item-row`, `invoice-footer`, `account-parts`, `entity-form`, `invoice-more`, `guest-prefill-pill`) in a follow-up brief?
- `lists.tmpl` (lines 41-42) was not changed. Does the `.row-menu-explanation` markup there match the new CSS?

## Owner or orchestrator steps left

- Rule 7 (AGENTS.md) applies to the template and CSS changes: run the browser and geometry tests for the changed pages with `-rs` (0 skipped), and take the 390 px screenshots. Neither was run; the brief's section 6 does not include them.
- Commit and push on the branch (not done by the executor).
