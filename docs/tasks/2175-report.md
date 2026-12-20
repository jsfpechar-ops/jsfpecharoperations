# 2175 report

Status: review

## Changed

- `static/list-filter-compact.css`: `entry-order-btn` square icon buttons (36px, 44px under 768px) and `entry-order-actions` gap; neutral `.prop-subpage-lane .panel.empty`; mobile bottom padding for `.prop-subpage-lane` and `.prop-settings-hub`.
- `go/internal/web/properties/apartmentdetail/apartment_detail.tmpl`: police automation "Save changes" is now `ui-btn-secondary`; the order wrapper span gets `entry-order-actions`.
- `docs/tasks/2175-ux-facelift-property-hub.md`, `docs/tasks/2175-report.md` (new).

## Tests

- `go test ./internal/web/properties/... ./internal/web/ai/... ./internal/web/booking/... ./internal/web/onboarding/...`: all ok.
- `python3 scripts/context_lint.py`: OK (exit 0; WARN lines are pre-existing open-brief overlaps).

## Continuation (items 1-3 of the remaining batch)

- Setup wizard `Save and continue` (`wizardtemplates/property.tmpl`): checked, only one `ui-btn-primary` on that step, so no change. The double primary is in `police.tmpl` (`wait` continue and `test-connection`); not changed here.
- `booking/templates/property_page_review.tmpl`: the three sections get `ui-section-card`; the action row gets `pp-action-row`. `booking_sites.tmpl`: each property section gets `ui-section-card`.
- `ai/guide/templates/guide_card.tmpl`: the card action row gets `guide-card-actions`.
- `static/list-filter-compact.css`: card, action-row and 12px gap rules; active guide quick-answer chips use the UbyHost accent tint instead of solid ink.
- Not verified: 390/1280 px screenshots and the browser geometry tests. The `tight-stack` class does not exist in the repo, so no rule targets it.
- Tests: the scoped `go test` run and `context_lint.py` both passed after these edits.
