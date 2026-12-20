# 2175 report

Status: review

## Changed

- `static/list-filter-compact.css`: `entry-order-btn` square icon buttons (36px, 44px under 768px) and `entry-order-actions` gap; neutral `.prop-subpage-lane .panel.empty`; mobile bottom padding for `.prop-subpage-lane` and `.prop-settings-hub`.
- `go/internal/web/properties/apartmentdetail/apartment_detail.tmpl`: police automation "Save changes" is now `ui-btn-secondary`; the order wrapper span gets `entry-order-actions`.
- `docs/tasks/2175-ux-facelift-property-hub.md`, `docs/tasks/2175-report.md` (new).

## Tests

- `go test ./internal/web/properties/... ./internal/web/ai/... ./internal/web/booking/... ./internal/web/onboarding/...`: all ok.
- `python3 scripts/context_lint.py`: OK (exit 0; WARN lines are pre-existing open-brief overlaps).

## Not done in this batch

- Setup wizard `Save and continue` double-primary and column width (item 4): not changed. The wizard footer has one primary per step on inspection; the golden in `testdata/wizard_golden_pages.json` was not re-checked.
- Booking page editor and `/booking-sites` layout (item 5): not changed.
- Guide quick `Not sure` chip active state and Wi-Fi card gap (item 6): not changed. The chip label is an i18n key, so its selector was not located.
- No browser or 390 px screenshots were taken, so the visual results are unverified.
