# 2174 report: UbyPort UNL download per stay

Status: review

## Result

The stay detail page links to `GET /reservations/{id}/ubyport.unl`, which returns the stay as a Windows-1250 UNL file (Příloha č. 3, CRLF, `|`). The host uploads it in UbyPort by hand when automatic filing is not possible.

## Files changed

- `go/internal/ubyport/unl.go` (new): `BuildUNL`.
- `go/internal/ubyport/unl_test.go` (new): record field counts, CRLF, CP1250 round trip, sanitization, CZE skip, field lengths.
- `go/internal/ubyport/request.go`: residence formatting moved into `formatResidence`, shared with UNL. Golden tests pass unchanged.
- `go/internal/web/exports/unl.go` (new): `StayUNLHandler`.
- `go/internal/web/exports/unl_test.go` (new): signed-out 303, foreign and missing 404, owner 200 with headers, CP1250 body, `unl_exported` audit row.
- `go/internal/web/exports/routes.go`: route registered.
- `go/internal/web/exports/routes_inventory_test.go`: route added to the expected inventory (the test failed without it).
- `go/cmd/ubyhost-web/register_web_exports_test.go`: route added to the mux check.
- `go/internal/web/staydetail/i18n.json`, `i18n_keys.txt`: `stay.detail.download_unl` in cs, en, vi.
- `go/internal/web/staydetail/templates/stay_detail.tmpl`: link in the `...` menu and in the filed-by-hand card.
- `go/internal/web/staydetail/templates/comfy/stay_detail_comfy.tmpl`: link in the `...` menu.
- `go/internal/web/staydetail/templates/comfy/stay_detail_comfy_lower.tmpl`: link in the filed-by-hand card.
- `docs/tasks/2174-stay-ubyport-unl-export.md`, `docs/tasks/2174-report.md` (new).

## Decisions and deviations

- The brief named `housebook_csv.go` and `receipts.go`. Those files do not exist in this tree. The patterns were taken from `submissions.go` (`StayReceiptsHandler`, `ReceiptsZipHandler`) and `housebook.go` (`HousebookCSVHandler`, `housebookGuestsSQL`).
- The brief asked for guests that are "not archived". The handler also excludes `restricted_at IS NOT NULL` guests, the same filter the house book uses. Restricted guests are left out of the filing file.
- `Cache-Control` is `no-store` as briefed. The other exports send `no-store, private`.
- The `...` menu exists only in `stay_detail.tmpl` and `comfy/stay_detail_comfy.tmpl`. The filed-by-hand card exists only in `stay_detail.tmpl` and `comfy/stay_detail_comfy_lower.tmpl`. Each file got the link where its markup exists. `stay_detail_comfy.tmpl` has no filed-by-hand card, and `stay_detail_comfy_lower.tmpl` has no menu.
- `BuildUNL` leaves the birth date empty when it is not a valid ISO date, rather than writing raw text into the file.
- The filing guest query is per stay (`reservation_id = $1`), not the house-book query.
- Audit detail is `reservation=<id> rows=<n>`. No guest data is logged.

## Tests

Command: `cd /tmp/wt-2174/go && UBYHOST_TEST_DATABASE_URL="postgresql://postgres:postgres@127.0.0.1:5432/postgres" go test ./internal/ubyport/... ./internal/web/exports/... ./internal/web/staydetail/... ./cmd/ubyhost-web -run '.*'`

- `internal/ubyport`: ok.
- `internal/web/staydetail`: ok.
- `cmd/ubyhost-web`: ok. The brief's `-run TestRegisterWebExports` matches nothing. The test is `TestExportRoutesRegistered`, and it passes when run by name.
- `internal/web/exports`: first run failed on `TestExportRoutesInventory` (route missing from the inventory). After adding it, `ok`.
- `gofmt -l` on changed packages: clean. `go vet` on `ubyport` and `exports`: clean.
- `python3 scripts/context_lint.py`: `context lint: OK`. Warnings are pre-existing and unrelated to this change.

Not run: the browser and layout tests (`test_layout_lint_browser.py` and the 390/768/1280 screenshots). They live in the Python `App/` tree, which this Go worktree does not include. The change adds a link to existing menu and card markup, with no new CSS. The owner or the orchestrator should run them before merge.

## Issues

- The filed-by-hand card in `stay_detail.tmpl` has an undo form without a `_csrf` field, while `stay_detail_comfy_lower.tmpl` has one. This was already there and is out of scope for this brief.
- Not pushed and no PR opened, as instructed.
