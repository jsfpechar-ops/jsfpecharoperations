# 2172: Remove redundant Guest guide middleman sub-page

Status: review
Depends on: none | Base commit: origin/main | Branch: cursor/remove-guest-guide-middleman-16af
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

The property settings hub linked "Guest guide" to a middleman sub-page (`?view=settings&section=guide`) that only held one button to the real guide. Link the hub rows straight to `/apartments/{id}/guide` and redirect the old URL, so the middleman disappears.

## 2. Context

Brief from the orchestrator. Files: see section 3.

## 3. Files

| Path | Action | What |
|---|---|---|
| go/internal/web/properties/apartmentdetail/apartment_detail.tmpl | Edit | Strip and hub-row `href` to `{{.Guide.URL}}`; drop the `guide` branch and `apartmentdetail.sec_guide` define |
| go/internal/web/properties/apartment_detail.go | Edit | 303 redirect to `/apartments/{id}/guide` when `section=guide` |
| go/internal/web/properties/apartment_detail_test.go | Edit | Assert hub links; add redirect test |
| docs/tasks/2172-report.md | Create | Execution report |

## 4. Steps

1. Change the two hub hrefs to `{{.Guide.URL}}`.
2. Remove the `guide` settings-section branch and its template define.
3. Add the redirect in `apartmentDetail` after the nil check.
4. Add test coverage for links and the 303 redirect.
5. Run the properties package tests with Postgres and the context lint.

## 5. Do not touch

Anything outside §3. Do not touch the Guest guide editor page itself.

## 6. Commands

```bash
cd go && go test ./internal/web/properties/... 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -30
```

## 7. Acceptance

- [x] Both `data-strip="guide"` and `data-hub-row="guide"` link directly to `/apartments/{id}/guide`.
- [x] `GET /apartments/{id}?view=settings&section=guide` redirects `303` to `/apartments/{id}/guide`.
- [x] `go test ./internal/web/properties/...` and `python3 scripts/context_lint.py` pass.

## 8. Stop and ask

Stop if an excerpt is missing, a test fails twice, or a file outside §3 needs a change.

## 9. Report

See `docs/tasks/2172-report.md`.
