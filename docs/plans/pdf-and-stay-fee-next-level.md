# Plan: PDF Suite & Stay-Fee / Stay-Invoice Next Level (Go-only, post-#1319)

Status: planned (2026-11-30) | Gate: starts after PR #1319 merges and Python PDF parity is unpinned.

## Why now

All UbyHost Go PDF renderers (`go/internal/pdf/`, `go/internal/stayfeepdf/`, `go/internal/web/exports/form_pdf.go`) were ported faithfully from Python ReportLab to pass the Go cutover parity gate (#1319). That parity constraint intentionally preserved several bugs, hard ceilings, and UX gaps. Once #1319 merges, Go owns these routes natively and we can lift every PDF and its surrounding workflow without paying a 2x Python+Go maintenance tax.

Zero new third-party dependencies are required (Hard Rule 4): every upgrade uses Go stdlib (`encoding/xml`, `archive/zip`) plus the already-approved `gopdf` and `go-qrcode` packages.

## Three tracks and execution graph

```
2098 (Shared PDF engine + stay-fee/billing download hardening)
  ├──► 2099 (Stay-fee hlášení PDF: amended filings, layout fixes, rate date ranges, Strana X z Y, draft watermark)
  │      └──► 2100 (/stay-fees & /stay-fees/{id} UX: pre-seal PDF preview, Sent/Paid visibility, HTML/link fixes)
  ├──► 2101 (Stay-invoice PDF: multi-page pagination, vector QR, unit-price rounding, preview country, public filename)
  │      └──► 2102 (Stay-invoice workflow & Czech accounting moat: send storno/ODD, links/sent badge, ISDOC 6.0.2 + monthly ZIP)
  └──► 2103 (Foreign Police registration form PDF: kill "None", Europe/Prague timestamp, UbyHost document styling)
```

After `2098` merges, lanes `{2099, 2101, 2103}` touch disjoint files and can execute in parallel (3 lanes max per `docs/context/workflow.md`).

## Summary of improvements by area

### 1. Shared PDF engine & download safety (`2098`)
- `go/internal/pdf/doc.go`: add character-level fallback wrapping in `SimpleSplit` so overlong unbroken tokens (emails, URLs, IBANs) never bleed outside boxes; allow deterministic `CreationDate` in `PagesBytes`.
- `go/internal/pdf/spayd.go`: reject `<= 0` haléř (prevent invalid negative SPAYD amounts), strip IBAN whitespace, enforce Czech 10-digit `X-VS` limit, and add a crisp vector QR drawing method (`Doc.QR`) using `d.Rect` modules instead of raster PNGs.
- `go/internal/web/stayfees/download.go`: buffer and decrypt all ZIP entries before calling `w.WriteHeader(200)` (eliminates silent corrupt ZIPs on mid-stream errors), return an error when `pdf_enc` is empty instead of 0-byte HTTP 200, sanitize filename segments (`VSOf`), and load `DataKeys` once per ZIP request instead of per file.
- `go/internal/web/billing/routes.go`: add `Cache-Control: no-store` and sanitize `Content-Disposition` filename on platform invoice PDFs.

### 2. Stay-fee hlášení PDF & host workflow (`2099`, `2100`)
- **Amended / corrective filings (`opravné / dodatečné hlášení`)**: carry `Version` and `PriorTotalCZK` into `stayfee.Hlaseni` so `version >= 2` renders a clear amendment banner and prior-vs-new delta for municipal clerks.
- **Layout & edge-case fixes**: stop silently dropping line 4+ of long `PayerName`, wrap/fit long `Payee` labels inside the 78 mm total card, fix the overlapping zero-fee branch (`TotalCZK == 0` with/without `ExemptNights`), render sub-period date ranges on multi-rate rows, and stamp `"Strana X z Y"` in a two-pass footer.
- **Pre-seal PDF preview**: add `GET /stay-fees/{apartment_id}/preview.pdf?month=...` rendering an inline watermarked draft (`"NÁHLED – NEULOŽENÉ HLÁŠENÍ"`) so hosts verify addresses/totals *before* sealing and stop triggering accidental v2 corrections.
- **Visible Sent / Paid tracking & bugfixes**: expose `SentAt` and `PaidAt` on `/stay-fees/{id}` (`#fee-records`) and distinguish `Saved` / `Sent` / `Paid` pills on `/stay-fees`; remove stray `</div>` in `stay_fee_detail.tmpl:146`; unify the email-settings anchor link on `stay_fees.tmpl`.
- **Privacy (Hard Rule 2 & K-L10)**: keep guest identities and GDPR Art. 9 disability details off the municipal hlášení PDF. Any future statutory paragraph breakdown waits on legal sign-off for `K-L10`.

### 3. Stay-invoice PDF & Czech accounting moat (`2101`, `2102`)
- **Multi-page invoice PDF**: replace the single-page `ErrTooLong` ceiling in `go/internal/pdf/invoice.go` with `[]*Doc` pagination via `PagesBytes`, repeating item headers and stamping `"Strana X/Y"` / `"Page X/Y"`.
- **Precision & parity fixes**: fix `floorDiv(it.BaseHaler, qty)` unit-price truncation (use round-half-away-from-zero); include `BuyerCountry` in `previewInvoice()` (`post_issue.go`); set sanitized `filename="faktura-<number>.pdf"` on public `/invoice/d/{token}` downloads (`public.go`) so guests don't save random base64 token filenames.
- **Complete credit-note / storno lifecycle**: allow emailing `storno` and `corrective` (ODD) PDFs from `/invoices/{id}` (legally required for § 42 ZDPH delivery), display `emailed_at` timestamp, and link original invoice <-> correction bidirectionally.
- **Czech accounting moat (`2102`)**: add **ISDOC 6.0.2 XML** (`GET /invoices/{id}.isdoc`) for 1-click import into Pohoda, Money S3, Abra Flexi, and iDoklad, plus **Monthly Accountant Export** (`GET /invoices/export.zip?month=YYYY-MM`) bundling PDFs + ISDOC XMLs + formula-safe CSV summary.

### 4. Foreign Police registration form PDF (`2103`)
- Replace `pyStr()` literal `"None"` output with `"—"` / blank.
- Format the `"Generated"` timestamp in `Europe/Prague` instead of server-local UTC.
- Refresh typography and header rules to match UbyHost's coral-rule document family while keeping all statutory § 101 zák. č. 326/1999 Sb. fields intact and grayscale-safe.

## Out of scope / requires owner decision first
- Removing UTM params from `invoice.go:31` (`footerURL`) — confirm with owner if PostHog attribution via PDF clicks should be kept or stripped under Hard Rule 2.
- Statutory breakdown of `NotCharged` disability exemptions on the hlášení PDF — blocked on lawyer sign-off (`K-L10`).
- Auto-suggesting the calculated stay fee as an optional `"mimo DPH"` line item in `/invoices/new` — candidate follow-up brief `2104` after `2001` (Wolt-simple invoice builder) merges.
