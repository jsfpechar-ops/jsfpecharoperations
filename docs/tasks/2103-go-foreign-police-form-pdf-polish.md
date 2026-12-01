# 2103: Foreign Police registration form PDF — fix "None" strings, Prague timezone, and UbyHost styling

Status: todo
Depends on: 2098 | Base commit: 6bcf60e5d | Branch: task/2103-go-foreign-police-form-pdf
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Fix two Python-parity bugs in the Foreign Police registration form PDF (`go/internal/web/exports/form_pdf.go`) — literal `"None"` values on blank fields and UTC server-local `"Generated"` timestamps — and align its typography and top accent rule with UbyHost's invoice and stay-fee document family.

## 2. Context

Plan: `docs/plans/pdf-and-stay-fee-next-level.md`. Hard rules: UbyPort filing correctness (#1 — preserve every statutory § 101 zák. č. 326/1999 Sb. field and 6-year retention note), privacy first (#2), no new dependencies (#4), Go first (#11), never push to `main` (#8).

Exact excerpts (verify verbatim; if not found, STOP §8):

- `go/internal/web/exports/form_pdf.go:64-65`:
  `// pyStr is f"{value}" for a column value: None prints "None".`
  `func pyStr(v any) string {`
- `go/internal/web/exports/form_pdf.go:201-205`:
  `// at is the "Generated" time (datetime.now(), server-local).`
  `func drawRegistrationForm(g row, rec sigRecord, at time.Time) *pdf.Doc {`
  `    doc := pdf.NewDoc()`

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/web/exports/form_pdf.go` | edit | Return `"—"` (never `"None"`) for nil/empty display values; convert `at` to `Europe/Prague` with explicit CET/CEST label and deterministic `CreationDate`; apply UbyHost coral top rule + `pdf.Ink`/`pdf.Muted`/`pdf.LineCol` tokens + UbyHost footer mark |
| `go/internal/web/exports/form_pdf_test.go` | edit | Update assertions for Prague timestamp, no `"None"` literals on nil columns, and UbyHost header/footer ops |

No other file may change.

## 4. Steps

1. **`go/internal/web/exports/form_pdf.go` — fix `"None"` and timezone.**
   - Replace `pyStr` (or add `displayVal`) so `nil` and empty strings render `"—"` instead of `"None"`. Audit every caller in `form_pdf.go` to ensure zero `"None"` strings can appear on the PDF.
   - Convert `at` to `Europe/Prague` (`time.LoadLocation("Europe/Prague")`, cached package-level with UTC fallback only if tzdata is missing) before formatting the `"Generated"` footer line (e.g. `DD.MM.YYYY HH:MM CET/CEST`) and pass `at` to `doc.MetaWithDate(...)` (from brief `2098`).
   - Add `Cache-Control: no-store` and sanitized `Content-Disposition` filename on `GuestFormPDFHandler` if not already set.

2. **`go/internal/web/exports/form_pdf.go` — visual alignment with UbyHost document family.**
   - Add the 1.6 mm top coral accent rule (`pdf.Coral`), clean hierarchy using `pdf.Ink`, `pdf.Ink2`, `pdf.Muted`, and `pdf.LineCol`, subtle field dividers, and the small UbyHost footer mark (`pdf.Mark()`).
   - Keep **every** statutory § 101 zák. č. 326/1999 Sb. bilingual Czech/English field, the drawn/typed/paper signature block, and the 6-year retention notice intact and crisp in grayscale print.
   - Run: `cd go && go test ./internal/web/exports/... 2>&1 | tail -30` (expect PASS).

3. **`go/internal/web/exports/form_pdf_test.go` — tests.**
   - Test a guest row with nil visa/optional fields: assert zero `"None"` ops appear anywhere in `doc.Ops()`.
   - Test a UTC timestamp at `2026-08-15 23:30 UTC`: assert the rendered `"Generated"` string displays `16.08.2026 01:30 CEST` (Prague date, not UTC date).
   - Run: `cd go && go test ./internal/web/exports/... 2>&1 | tail -30` (expect PASS).

## 5. Do not touch

- `App/app/housebook.py` (Python renderer retired post-#1319; AGENTS.md #11).
- `go/internal/pdf/` (owned by brief `2098`).
- Do not drop or rename any statutory Foreign Police registration field (AGENTS.md #1).
- No new dependencies (AGENTS.md #4). Never push to `main` (#8).

## 6. Commands

- `cd go && go test ./internal/web/exports/... 2>&1 | tail -30` → PASS.
- `python3 scripts/context_lint.py 2>&1 | tail -20` → `context lint: OK`.

## 7. Acceptance

- [ ] Nil/empty guest columns render `"—"` and never literal `"None"`.
- [ ] `"Generated"` timestamp converts UTC to `Europe/Prague` with explicit zone label.
- [ ] Registration form visually matches UbyHost's coral-rule document family while keeping all § 101 fields and grayscale print legibility.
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

Write `docs/tasks/2103-report.md` (600 tokens at most) and set `Status: review`. The report has:

1. The files changed (`git diff --stat`).
2. Each command, with the last 5 lines of its output.
3. §7 ticked.
4. Deviations.
5. Questions.
6. Owner steps left.

## Risk list (for the reviewer)

`go/internal/web/exports/form_pdf.go`.

## Owner steps

1. Merge PR `2098` first.
2. Merge this PR with `scripts/merge-pr-on-green.sh` once CI is green.
3. Download one guest `/guests/{id}/form.pdf` and verify all § 101 fields, signature image, and Prague timestamp in grayscale print preview.
