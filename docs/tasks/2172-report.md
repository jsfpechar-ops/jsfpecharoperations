# 2172 report: Remove Guest guide middleman sub-page

Status: review

## Files changed

- go/internal/web/properties/apartmentdetail/apartment_detail.tmpl: `data-strip="guide"` and `data-hub-row="guide"` now link to `{{.Guide.URL}}`; removed the `guide` settings-section branch and the `apartmentdetail.sec_guide` define.
- go/internal/web/properties/apartment_detail.go: `section=guide` on the detail page now answers 303 to `/apartments/{id}/guide`.
- go/internal/web/properties/apartment_detail_test.go: hub test now asserts the strip and hub rows link to `/apartments/130201/guide` and do not contain `?view=settings&amp;section=guide`; new `TestApartmentDetailGuideSectionRedirects` checks 303 and Location.
- docs/tasks/2172-remove-guest-guide-middleman-subpage.md and docs/tasks/2172-report.md added.

## Tests

`cd go && UBYHOST_TEST_DATABASE_URL=... go test ./internal/web/properties/...`

```
ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/properties	40.606s
```

The `-run TestApartmentDetail -v` run showed all tests PASS, including `TestApartmentDetailGuideSectionRedirects`.

`python3 scripts/context_lint.py`: `context lint: OK`, with pre-existing WARN lines about files named by other open briefs. None are caused by this change.

## Issues

- No template render or 390/768/1280 screenshots were produced; the brief did not ask for them, and this change touches host page markup, so the UX gate in AGENTS.md may still apply before merge.
- Nothing pushed and no PR opened, as instructed.
