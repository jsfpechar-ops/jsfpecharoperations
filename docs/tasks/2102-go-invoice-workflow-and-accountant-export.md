# 2102: Stay-invoice workflow & Czech accounting moat — send storno/ODD, links, ISDOC 6.0.2 XML, and monthly accountant ZIP

Status: todo
Depends on: 2101 | Base commit: 6bcf60e5d | Branch: task/2102-go-invoice-isdoc-and-workflow
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Complete the stay-invoice lifecycle and add Czech accounting superpowers: allow emailing storno/corrective (ODD) PDFs to guests (needed for § 42 ZDPH delivery), display sent status and bidirectional original/correction links on `/invoices/{id}`, export **ISDOC 6.0.2 XML** per invoice (`GET /invoices/{id}.isdoc`), and add a one-click **Monthly Accountant Export** ZIP (`GET /invoices/export.zip?month=YYYY-MM`) bundling PDFs, ISDOC XMLs, and a formula-safe CSV ledger.

## 2. Context

Plan: `docs/plans/pdf-and-stay-fee-next-level.md`. Hard rules: Go first (#11), no new dependencies (#4 — stdlib `encoding/xml`, `encoding/csv`, `archive/zip` only), privacy first (#2), UX gate (#7, #10), never push to `main` (#8).

Exact excerpts (verify verbatim; if not found, STOP §8):

- `go/internal/web/invoices/pages_detail.go:116-118`:
  `d.CanMarkPaid = inv.Kind == "invoice" && !inv.paid()`
  `d.CanSend = inv.BuyerEmail != "" && inv.Kind == "invoice"`
  `d.CanCancel = inv.Kind == "invoice" && inv.CorrectsInvoiceID == nil`
- `go/internal/web/invoices/templates/detail.tmpl:22-38`:
  `<a data-turbo="false" class="ui-btn ui-btn-primary" href="/invoices/{{.Invoice.ID}}.pdf">{{t "invoice.detail.download"}}</a>`
- `go/internal/web/invoices/send.go:41-44`:
  `if inv.BuyerEmail == "" {`
  `    c.back("/invoices/"+itoa(id), noFlash, c.flash("invoice.err.no_email", nil))`

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/web/invoices/pages_detail.go` | edit | Enable `CanSend` for `storno` and `corrective` when `BuyerEmail != ""`; expose `EmailedAt`, `CorrectsID`/`CorrectsNumber`, and `CorrectedByID`/`CorrectedByNumber`; route `<n>.isdoc` to ISDOC download |
| `go/internal/web/invoices/templates/detail.tmpl` | edit | Show "Sent on DD.MM.YYYY" metric when emailed, bidirectional link to original/correction invoice, and secondary "Download ISDOC" button |
| `go/internal/web/invoices/send.go` | edit | Support emailing `storno` and `corrective` PDFs with accurate document-kind wording in the email subject/body |
| `go/internal/web/invoices/send_test.go` | edit | Verify sending a `corrective` / `storno` invoice enqueues `invoice_issued` mail and updates `emailed_at` |
| `go/internal/web/invoices/export_isdoc.go` | create | Stdlib `encoding/xml` ISDOC 6.0.2 serializer (`BuildISDOC`) + `GET /invoices/{id}.isdoc` owner-scoped handler (`application/xml`, `Cache-Control: no-store`, `filename="faktura-<num>.isdoc"`) |
| `go/internal/web/invoices/export_zip.go` | create | `GET /invoices/export.zip?month=YYYY-MM` owner-scoped accountant export buffering all issued invoice PDFs + `.isdoc` XMLs + UTF-8 BOM formula-safe `prehled-faktur-YYYY-MM.csv` before writing HTTP 200 |
| `go/internal/web/invoices/export_test.go` | create | Unit tests for ISDOC 6.0.2 XML structure (VAT payer, non-payer, outside-VAT item, storno/ODD reference, UUID determinism) and monthly ZIP contents + formula-injection neutralization |
| `go/internal/web/invoices/templates/list.tmpl` | edit | Add secondary "Accountant export (ZIP)" button for the selected month on `/invoices` |
| `go/internal/web/invoices/i18n.json` | edit | Add CS/EN/VI keys for `invoice.detail.emailed_on`, `invoice.detail.corrects`, `invoice.detail.corrected_by`, `invoice.detail.download_isdoc`, `invoices.export_zip` |
| `go/internal/web/invoices/i18n_keys.txt` | edit | List the newly added keys in sorted order |

No other file may change.

## 4. Steps

1. **Lifecycle polish (`pages_detail.go`, `templates/detail.tmpl`, `send.go`, `send_test.go`).**
   - Change `d.CanSend` to `inv.BuyerEmail != ""` so `storno` and `corrective` (ODD) documents can also be emailed via the existing tokenized download link.
   - Load `emailed_at`, `corrects_invoice_id` (+ its `number`), and any child correction (`SELECT id, number FROM invoice WHERE corrects_invoice_id = $1 AND owner_user_id = $2 LIMIT 1`) in `detail()`.
   - Render the `EmailedAt` date in the detail metrics strip and a clear link to the original or cancelling invoice.
   - Run: `cd go && go test ./internal/web/invoices/... 2>&1 | tail -30` (expect PASS).

2. **ISDOC 6.0.2 XML generator (`export_isdoc.go`).**
   - Implement `BuildISDOC(inv invoiceRow, items []itemRow) ([]byte, error)` using Go stdlib `encoding/xml` conforming to `xmlns="http://isdoc.cz/namespace/2013"` `version="6.0.2"`:
     - `DocumentType`: `1` (invoice), `2` (credit note / corrective / storno).
     - `ID` (`inv.Number`), deterministic `UUID` derived from `sha256("ubyhost-isdoc:" + inv.Number + ":" + inv.PDFSHA256)`, `IssuingSystem` (`"UbyHost"`), `IssueDate`, `TaxPointDate` (when VAT payer), `VATApplicable` (`true`/`false`), `LocalCurrencyCode` (`"CZK"`).
     - `AccountingSupplierParty` (name, seat, IČO, DIČ) and `AccountingCustomerParty` (name, street, city, zip, country, IČO, DIČ).
     - `InvoiceLines` with quantities, units, unit/line amounts, and `ClassifiedTaxCategory` (standard VAT rate or `VATCalculationMethod` outside-VAT handling for `VATRate == nil`).
     - `TaxTotal` (grouped by rate) and `LegalMonetaryTotal` (`TaxExclusiveAmount`, `TaxInclusiveAmount`, `PayableAmount`) plus `PaymentMeans` (bank account, IBAN, BIC, `VariableSymbol`, `PaymentDueDate`).
     - For `storno`/`corrective`, include `OriginalDocumentReferences` pointing to the cancelled invoice number and issue date.
   - Route `GET /invoices/{id}` in `pages_detail.go` when `strings.HasSuffix(raw, ".isdoc")` -> owner-scoped `isdocDownload` returning `Content-Type: application/xml; charset=utf-8`, `Content-Disposition: attachment; filename="faktura-<safeNum>.isdoc"`, `Cache-Control: no-store`.
   - Add secondary `"ISDOC"` download button beside `"Download PDF"` on `templates/detail.tmpl`.

3. **Monthly Accountant Export ZIP (`export_zip.go`, `templates/list.tmpl`).**
   - Register `GET /invoices/export.zip` (accepting `?month=YYYY-MM`, defaulting to current Prague month).
   - Fetch all invoices for `c.owner` whose `issue_date` falls in `month`, ordered by `issue_date, id`.
   - Buffer the entire ZIP into `bytes.Buffer` **before** `WriteHeader(200)`:
     - `pdf/faktura-<safeNum>.pdf` (from stored `pdf_blob`, verified against `pdf_sha256`),
     - `isdoc/faktura-<safeNum>.isdoc` (from `BuildISDOC`),
     - `prehled-faktur-YYYY-MM.csv` (UTF-8 BOM, Czech accounting columns: Number, Kind, IssueDate, DUZP, DueDate, PaidOn, Buyer, BuyerICO, BaseCZK, VATCZK, TotalCZK, VS — every text cell passed through Excel formula-injection neutralization prefixing `'` on leading `= + - @ \t \r \n`).
   - Audit action `invoices_export_zip`, set `Cache-Control: no-store` and `Content-Disposition: attachment; filename="faktury-YYYY-MM.zip"`.
   - Add a secondary export button on `templates/list.tmpl` for the active filter month.
   - Write comprehensive tests in `export_test.go`.
   - Run: `cd go && go test ./internal/web/invoices/... 2>&1 | tail -30` (expect PASS).

4. **UX Gate verification (AGENTS.md #7, #10).**
   - Run `test_go_pages_layout_lint_browser.py` (0 skipped, 0 host findings), inspect 390/768/1280 screenshots for `/invoices` and `/invoices/{id}`, and document observations + tick the design-system checklist in the PR.

## 5. Do not touch

- `go/internal/pdf/` (owned by briefs `2098` and `2101`).
- `go/internal/web/invoices/post_issue.go` and `public.go` (owned by brief `2101`).
- `App/` (Go-first; AGENTS.md #11).
- No new dependencies (`go.mod` unchanged; AGENTS.md #4). Never push to `main` (#8).

## 6. Commands

- `cd go && go test ./internal/web/invoices/... 2>&1 | tail -30` → PASS.
- `cd App && UBYHOST_REQUIRE_BROWSER=1 UBYHOST_SHOTS_DIR=/tmp/shots .venv/bin/python -m pytest tests/test_go_pages_layout_lint_browser.py -q --tb=short -x 2>&1 | tail -30` → PASS (0 skipped).
- `python3 scripts/context_lint.py 2>&1 | tail -20` → `context lint: OK`.

## 7. Acceptance

- [ ] `storno` and `corrective` invoices can be emailed from `/invoices/{id}` when `BuyerEmail` is set; sent date is shown on the detail page.
- [ ] Original and cancelling/corrective invoices link to each other on `/invoices/{id}`.
- [ ] `GET /invoices/{id}.isdoc` returns valid ISDOC 6.0.2 XML (owner-scoped, `Cache-Control: no-store`).
- [ ] `GET /invoices/export.zip?month=YYYY-MM` returns a complete buffered ZIP with PDFs, ISDOC XMLs, and formula-safe UTF-8 BOM CSV summary.
- [ ] `test_go_pages_layout_lint_browser.py` passes with 0 skipped; 390/768/1280 screenshots inspected and described in PR; design-system checklist ticked.

## 8. Stop and ask

Stop, and write the report, if:

- an excerpt is not found;
- a test fails twice;
- you reach 25 tool calls or about 50k tokens (write the report as `blocked`, see executor.md);
- a new dependency seems needed;
- a file outside §3 needs a change;
- §5 would be touched;
- a step is unclear;
- you need push, merge, secrets, SSH or deploy (hand that to the owner with the exact command).

## 9. Report

Write `docs/tasks/2102-report.md` (600 tokens at most) and set `Status: review`. The report has:

1. The files changed (`git diff --stat`).
2. Each command, with the last 5 lines of its output.
3. §7 ticked.
4. Deviations.
5. Questions.
6. Owner steps left.

## Risk list (for the reviewer)

`go/internal/web/invoices/export_isdoc.go`, `go/internal/web/invoices/export_zip.go`, `go/internal/web/invoices/send.go`, `go/internal/web/invoices/pages_detail.go`.

## Owner steps

1. Merge PR `2101` first.
2. Merge this PR with `scripts/merge-pr-on-green.sh` once CI is green.
3. Test importing one downloaded `.isdoc` file into Pohoda / iDoklad / Fakturoid or an online ISDOC 6.0.2 validator.
