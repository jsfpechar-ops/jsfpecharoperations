# 2098: Go PDF engine hardening, vector QR, and safe stay-fee/billing downloads

Status: todo
Depends on: none (merge PR #1319 first) | Base commit: 6bcf60e5d | Branch: task/2098-go-pdf-engine-and-downloads
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Harden the shared Go PDF engine (`go/internal/pdf/`) with long-token wrapping, defensive SPAYD validation, and crisp vector QR rendering, and fix silent corrupt ZIPs, 0-byte PDF 200 responses, and unsanitized filenames in stay-fee and platform-billing PDF downloads.

## 2. Context

Plan: `docs/plans/pdf-and-stay-fee-next-level.md`. Hard rules: Go first (AGENTS.md #11), no new dependencies (#4), privacy first (#2), never push to `main` (#8).

Exact excerpts (verify verbatim; if not found, STOP §8):

- `go/internal/pdf/doc.go:151-174` (`SimpleSplit`):
  `if w+ws+lt <= maxW || len(cur) == 0 {`
- `go/internal/pdf/doc.go:251` (`PagesBytes`):
  `info := gopdf.PdfInfo{Producer: "UbyHost", Creator: "UbyHost"}`
- `go/internal/pdf/spayd.go:52-66` (`spayd`):
  `if haler < 0 {`
  `    sign, haler = "-", -haler`
  `}`
- `go/internal/web/stayfees/download.go:108-124` (`PDFHandler`):
  `data, err := c.pdfBytes(row.ID)`
  `w.Header().Set("Content-Disposition", ` + "`" + `attachment; filename="hlaseni-poplatek-z-pobytu-` + "`" + `+row.PeriodKey+"-"+stayfee.VSOf(full)+` + "`" + `.pdf"` + "`" + `)`
- `go/internal/web/stayfees/download.go:209-227` (`PDFsZipHandler`):
  `w.WriteHeader(http.StatusOK)`
  `bw := bufio.NewWriter(w)`
  `archive := zip.NewWriter(bw)`
  `for _, e := range entries {`
  `    data, err := c.pdfBytes(e.rowID)`
- `go/internal/web/billing/routes.go:228-232` (`writePDF`):
  `w.Header().Set("Content-Type", "application/pdf")`
  `w.Header().Set("Content-Disposition", ` + "`" + `inline; filename="` + "`" + `+f.Number+` + "`" + `.pdf"` + "`" + `)`

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/pdf/doc.go` | edit | Add long-token break fallback in `SimpleSplit`, deterministic `CreationDate` field on `meta` Op, and `QR` vector draw method using `Rect` |
| `go/internal/pdf/doc_test.go` | edit | Unit tests for `SimpleSplit` long-token wrap, `QR` vector ops, and deterministic `Bytes` with `CreationDate` |
| `go/internal/pdf/spayd.go` | edit | Export `SPAYD` / validate `haler > 0`, strip IBAN whitespace, enforce 10-digit Czech `X-VS`, add vector QR bitmap helper `qrBitmap` |
| `go/internal/web/stayfees/download.go` | edit | Buffer ZIP in memory before `WriteHeader(200)`, return 404/error on empty `pdf_enc`, sanitize filename segments, load `DataKeys` once per ZIP |
| `go/internal/web/stayfees/download_test.go` | edit | Add tests for empty `pdf_enc` (non-200), corrupt-decrypt mid-ZIP (returns 500, not truncated 200), and sanitized VS filename |
| `go/internal/web/billing/routes.go` | edit | Add `Cache-Control: no-store` and sanitize `f.Number` in `Content-Disposition` |
| `go/internal/web/billing/routes_test.go` | edit | Assert `Cache-Control: no-store` and safe filename on billing PDF responses |

No other file may change.

## 4. Steps

1. **`go/internal/pdf/doc.go` — `SimpleSplit` long-token wrap + `CreationDate` + `QR` helper.**
   - In `SimpleSplit`, when a single token `t` has `sw(t) > maxW` and `len(cur) == 0`, split `t` rune-by-rune into chunks that fit within `maxW` (always advancing at least 1 rune) so long URLs, emails, or IBANs never overflow column boundaries. Keep normal word wrapping identical for tokens `<= maxW`.
   - Add an optional `CreatedAt time.Time` field on `Op` (`Kind == "meta"`) and a `d.MetaWithDate(title, author, creator string, createdAt time.Time)` method (keeping `d.Meta` unchanged). In `PagesBytes`, when `!o.CreatedAt.IsZero()`, set `info.CreationDate = o.CreatedAt.UTC()`.
   - Add `d.QR(payload string, x, y, size float64) error` that generates a `qrcode.Medium` matrix (`code.Bitmap()`), draws a white background rect and dark `Ink` square `Rect` ops for each module (with a 2-module quiet zone inside `size`), and records `payload` metadata cleanly so tests can assert the encoded payload without PNG decoding.
   - Run: `cd go && go test ./internal/pdf/... 2>&1 | tail -30` (expect PASS).

2. **`go/internal/pdf/spayd.go` — defensive SPAYD validation + bitmap helper.**
   - Add `BuildSPAYD(iban string, haler int64, vs, message, bic string) (string, error)` that:
     - returns an error when `haler <= 0`;
     - strips all whitespace from `iban` and uppercases it (returns error if empty);
     - validates `vs` (if non-empty, keeps digits only and returns error if `len(vs) > 10`);
     - omits `X-VS:` when `vs == ""` and omits `MSG:` when `asciiUpper(message, 60) == ""`.
   - Keep unexported `spayd(...)` delegating cleanly for existing callers until brief `2101` switches `invoice.go` to `BuildSPAYD` + `d.QR`.
   - Run: `cd go && go test ./internal/pdf/... 2>&1 | tail -30` (expect PASS).

3. **`go/internal/pdf/doc_test.go` — tests.**
   - Add tests verifying: (a) `SimpleSplit` breaks a 60-character unbroken URL into multiple lines each `<= maxW`; (b) `d.QR` emits vector rect ops and valid PDF bytes; (c) `BuildSPAYD` rejects `haler <= 0`, strips IBAN spaces, and rejects 11-digit `X-VS`.
   - Run: `cd go && go test ./internal/pdf/... 2>&1 | tail -30` (expect PASS).

4. **`go/internal/web/stayfees/download.go` + `download_test.go` — safe downloads & ZIP buffering.**
   - Add `safeFilenamePart(s string) string` keeping only `[A-Za-z0-9._-]` (fallback `"report"` if empty) and apply it to `row.PeriodKey` and `stayfee.VSOf(...)` in both `PDFHandler` and `PDFsZipHandler`.
   - In `PDFHandler`, if `len(data) == 0`, return `c.fail(errors.New("stay_fee_filing pdf_enc is empty"))` instead of writing a 0-byte `200 OK` PDF.
   - In `PDFsZipHandler`:
     - Load `secure.LoadDataKeys(c.getenv)` once before looping (pass `keys` to a helper `pdfBytesWithKeys`).
     - Decrypt every entry and write the complete ZIP into a `bytes.Buffer` **before** calling `c.audit(...)`, setting response headers, or calling `w.WriteHeader(http.StatusOK)`. If any entry is empty or fails decryption, call `c.fail(err)` so the host gets a proper HTTP 500 rather than a silently truncated corrupt ZIP.
     - Set `Content-Length` from `buf.Len()` before `w.Write(buf.Bytes())`.
   - Update/add tests in `download_test.go` covering empty `pdf_enc`, mid-ZIP decrypt error returning 500, and sanitized VS characters.
   - Run: `cd go && go test ./internal/web/stayfees/... 2>&1 | tail -30` (expect PASS).

5. **`go/internal/web/billing/routes.go` + `routes_test.go` — billing PDF headers.**
   - Add `w.Header().Set("Cache-Control", "no-store")` in `writePDF`.
   - Sanitize `f.Number` (keep `[A-Za-z0-9._-]`, fallback `"invoice"`) in `Content-Disposition`.
   - Add assertion in `routes_test.go`.
   - Run: `cd go && go test ./internal/web/billing/... 2>&1 | tail -30` (expect PASS).

## 5. Do not touch

- `App/` (Python code is frozen for Go-first work; AGENTS.md #11).
- `go/internal/pdf/invoice.go` and `go/internal/stayfeepdf/render.go` (owned by briefs `2101` and `2099`).
- No new dependencies (`go.mod` must not change; AGENTS.md #4).
- Never push to `main` (AGENTS.md #8).

## 6. Commands

- `cd go && go test ./internal/pdf/... ./internal/web/stayfees/... ./internal/web/billing/... 2>&1 | tail -30` → PASS.
- `python3 scripts/context_lint.py 2>&1 | tail -20` → `context lint: OK`.

## 7. Acceptance

- [ ] `SimpleSplit` breaks overlong unbroken tokens without exceeding `maxW` and without changing existing normal-word wrapping.
- [ ] `Doc.QR` renders vector QR modules and `BuildSPAYD` rejects `haler <= 0` and >10-digit VS, stripping IBAN whitespace.
- [ ] `PDFHandler` never serves a 0-byte HTTP 200 PDF when `pdf_enc` is empty; `PDFsZipHandler` buffers before `WriteHeader(200)` and loads `DataKeys` once per request.
- [ ] `stayfees/download.go` and `billing/routes.go` sanitize `Content-Disposition` filenames and send `Cache-Control: no-store`.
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

Write `docs/tasks/2098-report.md` (600 tokens at most) and set `Status: review`. The report has:

1. The files changed (`git diff --stat`).
2. Each command, with the last 5 lines of its output.
3. §7 ticked.
4. Deviations.
5. Questions.
6. Owner steps left.

## Risk list (for the reviewer)

`go/internal/pdf/doc.go`, `go/internal/pdf/spayd.go`, `go/internal/web/stayfees/download.go`, `go/internal/web/billing/routes.go`.

## Owner steps

1. Merge PR #1319 first (Go cutover parity gate).
2. Merge this PR with `scripts/merge-pr-on-green.sh` once CI is green.
