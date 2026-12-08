# 2139 report: Reviews feed, Leon draft replies, low-rating alerts

Status: review. Branch `cursor/pms-whitelabel-nextpax-plan-074c`. Committed, not pushed.

## Files changed

- `migrations_pg/00035_pms_reviews.sql` (new): `pms_review`, unique `(owner_user_id, provider, external_review_id)`, cascade on `user_account`.
- `go/internal/schema/testdata/goose_statements_golden.json`: hashes for 00035 added with `-update-golden`.
- `go/internal/web/reviews/`: `store.go`, `pgstore.go`, `deps.go`, `handlers.go`, `view.go`, `i18n.json`, `templates/reviews.tmpl`, and tests `reviews_fakes_test.go`, `reviews_harness_test.go`, `reviews_test.go`, `reviews_design_test.go`.
- `static/pms-reviews.css` (new, 20 lines, tokens only).
- `go/cmd/ubyhost-web/register_web_reviews.go` (new).
- `go/internal/exceptions/catalog.go` and `exceptions_test.go`: see deviations.

## Command tails

- `go test -race ./internal/schema/...`: `ok`
- `go test -race ./internal/web/reviews/... ./internal/exceptions/... ./internal/schema/... ./cmd/ubyhost-web/...`: all `ok`
- `go vet` on reviews, cmd, exceptions: clean
- `gofmt -l`: clean
- `python3 scripts/context_lint.py`: `context lint: OK`

## Section 7

- [x] Migration passes `go test ./internal/schema/...`.
- [x] `IsLowReview`: 3.5/5 and 7.5/10 alert; 4.5/5 and 9.0/10 do not. `UpsertReview` is idempotent (one row, one dedupe key).
- [x] Cross-tenant 404, non-Ultra 404, CSRF 403, CS/EN parity, zero inline styles, zero raw hex, zero `--acc`, zero dashes. `-race` clean.

## Deviations

1. **Catalogue change.** `pms_low_review` is not in the canonical 12-code catalogue, and `exceptions.Raise` rejects unknown codes. I added it as the 13th entry and changed the count assertion from 12 to 13. The owner should confirm this, and check any Python-side catalogue mirror, which I did not inspect.
2. **Leon draft not wired.** I did not connect `aigateway`. `Drafter` is an injected interface and production leaves it nil, so the draft button redirects with a "write it yourself" notice. The reply textarea still works.
3. **No webhook ingest.** `review` and `updated_review` ingest and the `ListReviews` poll are not implemented. `Service.UpsertReview` is the entry point they will call. Neither appears in the brief's file list.
4. **Scale and scores.** `pms.Review` (integer score, no scale) was not extended. The reviews package takes its own `ReviewInput` with float score and scale. The channel mapping is not written.
5. **Extra files.** `pgstore.go` and `view.go` were added, and the tests were split into four files, to meet the per-file line limits. Final sizes: deps 131, handlers 165, fakes 114, test 167 lines.
6. **Not run.** The browser layout test and 390/768/1280 screenshots (rule 7) were not run. This is a gap in the UX gate.
7. **Stay link.** Links to `/reservations/{id}`, a route that exists elsewhere in `ubyhost-web`.
