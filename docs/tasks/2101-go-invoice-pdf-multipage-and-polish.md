# 2101: Stay-invoice PDF — multi-page pagination, vector QR, unit rounding, and public download filename

Status: todo
Depends on: 2098 | Base commit: 6bcf60e5d | Branch: task/2101-go-invoice-pdf-multipage
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Eliminate the single-page `ErrTooLong` ceiling on stay invoices by paginating `go/internal/pdf/invoice.go` cleanly across A4 pages, upgrade the payment QR to vector rendering, fix net unit-price rounding distortion, include buyer country on previews, and send a human-readable `filename="faktura-<number>.pdf"` on guest public download links.

## 2. Context

Plan: `docs/plans/pdf-and-stay-fee-next-level.md`. Hard rules: Go first (#11), no new dependencies (#4), privacy first (#2), never push to `main` (#8).

Exact excerpts (verify verbatim; if not found, STOP §8):

- `go/internal/pdf/invoice.go:16`:
  `var ErrTooLong = errors.New("pdf: invoice content runs into the footer")`
- `go/internal/pdf/invoice.go:190`:
  `func Layout(in Invoice, items []Item, lang string, preview, strict bool) (*Doc, error)`
- `go/internal/pdf/invoice.go:335-339`:
  `if payer && it.VATRate != nil {`
  `    unit := floorDiv(it.BaseHaler, int64(qty))`
- `go/internal/pdf/invoice.go:427-435`:
  `payload := spayd(in.SellerIBAN, in.TotalHaler, in.VS, "FAKTURA "+in.Number, in.SellerBIC)`
  `png, err := qrPNG(payload)`
- `go/internal/web/invoices/post_issue.go:25-35`:
  `func previewInvoice(d draft) pdf.Invoice`
- `go/internal/web/invoices/post_issue.go:198-206`:
  `long, err := pdf.TooLong(previewInvoice(dr), previewItems(dr), dr.Lang)`
- `go/internal/web/invoices/public.go:142-146`:
  `"Content-Disposition": "attachment",`

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/pdf/invoice.go` | edit | Add `LayoutPages` returning `[]*Doc` with repeating table header + `"Strana X/Y"` / `"Page X/Y"` pagination; switch `Render` to `PagesBytes`; switch QR to `d.QR` + `BuildSPAYD`; fix unit-price rounding (`roundDiv`); set deterministic `CreationDate` from `in.IssueDate` |
| `go/internal/pdf/labels.go` | edit | Add `page_of` format (`"Strana %d/%d"` in `cs`, `"Page %d/%d"` in `en`) and `cont` (`"Pokračování"` / `"Continued"`) |
| `go/internal/pdf/invoice_test.go` | edit | Update/add tests for multi-page 25-item invoice, vector QR op, negative/fractional unit-price rounding, and deterministic bytes |
| `go/internal/web/invoices/post_issue.go` | edit | Populate `BuyerCountry` (resolved country name) in `previewInvoice()`; drop the `pdf.TooLong` issue-blocking check now that invoices paginate |
| `go/internal/web/invoices/post_test.go` | edit | Assert `previewInvoice` includes buyer country and issuing a 25-item invoice succeeds instead of returning `invoice.err.too_long` |
| `go/internal/web/invoices/public.go` | edit | Include sanitized `filename="faktura-<number>.pdf"` on `GET /invoice/d/{token}` `Content-Disposition` header |

No other file may change.

## 4. Steps

1. **`go/internal/pdf/labels.go` — pagination strings.**
   - Add `"page_of": "Strana %d/%d"` and `"cont": "Pokračování"` in `cs`; `"page_of": "Page %d/%d"` and `"cont": "Continued"` in `en`.

2. **`go/internal/pdf/invoice.go` — multi-page layout, vector QR, unit rounding.**
   - Add `roundDiv(num, den int64) int64` (round half away from zero, safe for negative `num` on corrective/storno items) and replace `floorDiv(it.BaseHaler, int64(qty))` on line 336 so 3 nights at 1000,00 Kč displays cleanly and negative credit-note quantities don't skew by 1 haléř.
   - Implement `LayoutPages(in Invoice, items []Item, lang string, preview bool) ([]*Doc, error)`:
     - Keep page 1 header, supplier/buyer cards, and item table geometry identical when content fits one page.
     - Before drawing each item row (and before drawing the VAT recap + totals + payment + notes block), check remaining height above the footer zone (`fy2 + 12*MM`). When insufficient, start a new `*Doc` page with the top coral rule, compact continuation header (`title + number · Pokračování / Continued`), and repeating column header (when breaking mid-items).
     - Stamp the footer (registry, contact, UbyHost mark, link, and `fmt.Sprintf(L["page_of"], i+1, len(docs))`) and preview watermark on every page in a final pass.
     - Use `d.MetaWithDate(L["invoice"]+" "+in.Number, in.SellerName, "UbyHost", issueTime)` (from brief `2098`) when `in.IssueDate` parses.
   - Replace `spayd(...)` + `qrPNG(...)` + `d.Image("qr", ...)` with `BuildSPAYD(...)` + `d.QR(payload, qx, qy, q)` (only when `!paid && in.TotalHaler > 0 && in.SellerIBAN != ""`).
   - Update `Render` to call `LayoutPages` + `PagesBytes`. Keep `TooLong` returning `(false, nil)` (or remove only if no external caller remains; grep first).
   - Run: `cd go && go test ./internal/pdf/... 2>&1 | tail -30` (expect PASS).

3. **`go/internal/web/invoices/post_issue.go` & `post_test.go`.**
   - In `previewInvoice(d draft)`, set `BuyerCountry: countryName(d.Buyer.Country, d.Lang)` (using existing helper in `go/internal/web/invoices/countries.go`) so previews for foreign guests match issued PDFs.
   - Remove the `pdf.TooLong` block in `issue()` so long multi-item stays issue cleanly onto 2+ pages.
   - Add tests in `post_test.go`.
   - Run: `cd go && go test ./internal/web/invoices/... 2>&1 | tail -30` (expect PASS).

4. **`go/internal/web/invoices/public.go` — clean guest download filename.**
   - Query `number` alongside `pdf_sha256` (or fetch `number` for `id`), sanitize to `[A-Za-z0-9._-]`, and set `"Content-Disposition": ` + "`" + `attachment; filename="faktura-` + "`" + `+safeNum+` + "`" + `.pdf"` + "`" + ` in `publicDownload` (fallback `"faktura.pdf"`).
   - Run: `cd go && go test ./internal/web/invoices/... 2>&1 | tail -30` (expect PASS).

## 5. Do not touch

- `App/app/invoice_pdf.py` (Python renderer retired post-#1319; AGENTS.md #11).
- `go/internal/web/invoices/pages_detail.go`, `send.go`, `templates/detail.tmpl` (owned by brief `2102`).
- `go/internal/pdf/doc.go` and `spayd.go` (owned by brief `2098`).
- No new dependencies (AGENTS.md #4). Never push to `main` (#8).

## 6. Commands

- `cd go && go test ./internal/pdf/... ./internal/web/invoices/... 2>&1 | tail -30` → PASS.
- `python3 scripts/context_lint.py 2>&1 | tail -20` → `context lint: OK`.

## 7. Acceptance

- [ ] A 25-item stay invoice renders cleanly across 2+ A4 pages with repeating table header and `"Strana 1/2"`, `"Strana 2/2"` footers instead of failing with `ErrTooLong`.
- [ ] Payment QR uses vector modules (`Doc.QR`) and `BuildSPAYD`.
- [ ] Unit net prices use `roundDiv` (verified for fractional and negative quantities).
- [ ] Preview PDF displays `BuyerCountry` for foreign guests.
- [ ] `GET /invoice/d/{token}` sets `Content-Disposition: attachment; filename="faktura-<number>.pdf"`.
- [ ] All §6 commands pass.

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

Write `docs/tasks/2101-report.md` (600 tokens at most) and set `Status: review`. The report has:

1. The files changed (`git diff --stat`).
2. Each command, with the last 5 lines of its output.
3. §7 ticked.
4. Deviations.
5. Questions.
6. Owner steps left.

## Risk list (for the reviewer)

`go/internal/pdf/invoice.go`, `go/internal/web/invoices/post_issue.go`, `go/internal/web/invoices/public.go`.

## Owner steps

1. Merge PR `2098` first.
2. Merge this PR with `scripts/merge-pr-on-green.sh` once CI is green.
3. Confirm whether `footerURL` UTM params (`go/internal/pdf/invoice.go:31`) should stay or be stripped under Hard Rule #2.
