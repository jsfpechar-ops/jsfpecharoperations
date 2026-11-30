# 2099: Stay-fee hlášení PDF — amended filings, layout fixes, rate date ranges, and Strana X z Y

Status: todo
Depends on: 2098 | Base commit: 6bcf60e5d | Branch: task/2099-go-stay-fee-pdf-polish
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Upgrade the municipal stay-fee hlášení PDF (`go/internal/stayfeepdf/render.go` + `go/internal/stayfee/`) to clearly mark amended/corrective filings (`Opravné / Dodatečné hlášení` with prior-vs-new delta), fix silent text truncation and card overflow, display sub-period date ranges on rate changes, show `"Strana X z Y"` page counts, and support a draft preview watermark.

## 2. Context

Plan: `docs/plans/pdf-and-stay-fee-next-level.md`. Hard rules: Go first (#11), privacy first (#2 — keep guest identities and GDPR Art. 9 disability details off the municipal PDF, see `K-L10`), no new dependencies (#4), never push to `main` (#8).

Exact excerpts (verify verbatim; if not found, STOP §8):

- `go/internal/stayfee/report.go:311-317` (`HlaseniRow`):
  `type HlaseniRow struct {`
  `    PropertyName    string ` + "`json:\"property_name\"`" + `
- `go/internal/stayfee/report.go:327-349` (`Hlaseni`):
  `type Hlaseni struct {`
  `    PayerName        string       ` + "`json:\"payer_name\"`" + `
- `go/internal/stayfee/report.go:392-396`:
  `for _, seg := range segments {`
  `    rows = append(rows, HlaseniRow{PropertyName: p.Apartment.InternalName,`
- `go/internal/stayfeepdf/render.go:257-263` (`footer`):
  `p.text(rt, 14*mm, fmt.Sprintf("Strana %d", n), 7, false, muted, true)`
- `go/internal/stayfeepdf/render.go:277-287` (`pageTop`):
  `if i == 3 {`
  `    break`
  `}`
- `go/internal/stayfeepdf/render.go:383-387` (`summary`):
  `if payee := strings.TrimSpace(h.Payee); payee != "" {`
  `    p.label(bx+5*mm, y-8*mm, "CELKEM K ODVODU NA ÚČET "+payee, false, muted)`
- `go/internal/stayfeepdf/render.go:480-484` (`Layout`):
  `if len(h.Rows) == 0 || (h.TotalCZK == 0 && h.ExemptNights == 0) {`
  `    p.text(mg, y, "V tomto období nevznikla povinnost odvést poplatek.", 9, false, secondary, false)`

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/stayfee/report.go` | edit | Add `Version`, `PriorTotalCZK` (pointer), `PriorIssuedOn` to `Hlaseni`, and `PeriodNote` (sub-period date range when `len(segments) > 1`) to `HlaseniRow` |
| `go/internal/stayfee/save.go` | edit | When sealing version `>= 2`, pass superseded filing's `TotalDueCZK` and date into `Hlaseni` before calling `Renderer.Render` |
| `go/internal/stayfeepdf/render.go` | edit | Render amendment banner + delta box; fix payer-name truncation, payee-card wrap, zero-fee branch, multi-rate date range, `"Strana X z Y"` footer, and `Draft` preview watermark |
| `go/internal/stayfeepdf/render_test.go` | edit | Update tests for new layout ops + add unit tests for amended filing (`v2`), 4-line payer name, long payee string, zero-fee with/without exemptions, multi-rate date spans, and `Draft: true` watermark |

No other file may change.

## 4. Steps

1. **`go/internal/stayfee/report.go` & `save.go` — amendment & rate-span metadata.**
   - Extend `Hlaseni` with optional JSON-omitted-when-empty fields:
     - `Version int ` + "`json:\"version,omitempty\"`" + `
     - `PriorTotalCZK *int ` + "`json:\"prior_total_czk,omitempty\"`" + `
     - `PriorIssuedOn string ` + "`json:\"prior_issued_on,omitempty\"`" + `
   - Extend `HlaseniRow` with `PeriodNote string ` + "`json:\"period_note,omitempty\"`" + `. When `len(segments) > 1`, populate `PeriodNote` from the apartment's rate-schedule effective boundaries within `[p.First, p.Last]` formatted in Czech (e.g. `"1. 8.–14. 8. 2026"`).
   - In `save.go`, when superseding an existing filing (`version >= 2`), populate `h.Version = newVersion`, `h.PriorTotalCZK = &prev.TotalDueCZK`, and `h.PriorIssuedOn = prevDate` before rendering the sealed PDF.
   - Run: `cd go && go test ./internal/stayfee/... 2>&1 | tail -30` (expect PASS).

2. **`go/internal/stayfeepdf/render.go` — compliance & layout upgrades.**
   - **Draft watermark**: add `Draft bool` to `Renderer` (`type Renderer struct{ Sample, Draft bool }`). When `Draft` is true, stamp diagonal watermark `"NÁHLED – NEULOŽENÉ HLÁŠENÍ"` (same style as `invoice.go` preview watermark) and top label `"NÁHLED · NEULOŽENÉ HLÁŠENÍ"` without relaxing `Validate`.
   - **Amendment banner & delta**: when `h.Version >= 2`, render a clear subtitle under the title: `"OPRAVNÉ / DODATEČNÉ HLÁŠENÍ (verze %d)"` and, if `h.PriorTotalCZK != nil`, add two summary lines showing `"Původní hlášení: <prior>"` and `"Rozdíl: <+/-delta Kč>"` (using Czech formatting; if delta > 0 label `"Rozdíl k doplatku"`, if delta < 0 `"Rozdíl (přeplatek)"`, if 0 `"Beze změny částky"`).
   - **No silent payer truncation**: in `pageTop`, remove the hard `if i == 3 { break }`. Shrink 13pt -> 10pt -> 8.5pt if needed and advance `y` dynamically so the full statutory `PayerName` is always printed and cards start cleanly below it.
   - **Payee card wrapping**: in `summary`, wrap `"CELKEM K ODVODU NA ÚČET " + payee` inside `bw - 10*mm` (up to 2 lines at 7pt, growing `sh` if wrapped) so long municipal payee names never bleed outside the card.
   - **Zero-fee branch**: in `Layout`, if `len(h.Rows) == 0 || h.TotalCZK == 0`:
     - when `h.TotalCZK == 0 && h.ExemptNights > 0`, print `"V tomto období nevznikla povinnost odvést poplatek (všechny lůžkodny jsou osvobozeny)."` and omit zero-amount calculation rows;
     - when `h.TotalCZK == 0 && h.ExemptNights == 0`, print `"V tomto období nevznikla povinnost odvést poplatek."` and do not draw stray rows underneath.
   - **Rate sub-period note**: in `rowHeight` and `tableRow`, if `row.PeriodNote != ""`, render it under `PropertyAddress` in muted 7.5pt and include its height in `rowHeight`.
   - **Two-pass `"Strana X z Y"` footer**: collect all `[]*pdf.Doc` pages first, then stamp `footer(page{d}, i+1, len(docs))` printing `fmt.Sprintf("Strana %d z %d", n, total)`.
   - **Deterministic CreationDate**: pass parsed `h.IssuedOn` (Prague midnight) via `p.MetaWithDate(...)` from brief `2098`.
   - Run: `cd go && go test ./internal/stayfeepdf/... 2>&1 | tail -30` (expect PASS).

3. **`go/internal/stayfeepdf/render_test.go` — tests.**
   - Update existing assertions for `"Strana 1 z 1"` and add focused tests for: (a) `Version: 2` with positive, negative, and zero delta; (b) 4-line `PayerName` prints every word without overlapping cards; (c) 60-char `Payee` wraps inside `bw`; (d) zero-fee with 0 exemptions and zero-fee with >0 exemptions; (e) multi-rate `PeriodNote` rendered; (f) `Draft: true` watermark op present.
   - Run: `cd go && go test ./internal/stayfeepdf/... ./internal/stayfee/... 2>&1 | tail -30` (expect PASS).

## 5. Do not touch

- `App/app/stay_fee_remittance_pdf.py` (Python renderer is retired post-#1319; AGENTS.md #11).
- Do not add guest names or GDPR Art. 9 disability details to `Hlaseni` (`K-L10`, AGENTS.md #2).
- `go/internal/web/stayfees/` templates/handlers (owned by brief `2100`).
- No new dependencies (AGENTS.md #4). Never push to `main` (#8).

## 6. Commands

- `cd go && go test ./internal/stayfee/... ./internal/stayfeepdf/... 2>&1 | tail -30` → PASS.
- `python3 scripts/context_lint.py 2>&1 | tail -20` → `context lint: OK`.

## 7. Acceptance

- [ ] `Version >= 2` renders `"OPRAVNÉ / DODATEČNÉ HLÁŠENÍ"` and prior-vs-new delta when `PriorTotalCZK` is set.
- [ ] Long `PayerName` and long `Payee` never silently drop words or overflow their card bounds.
- [ ] Zero-fee periods render one clean notice without stray duplicate rows, for both 0-exemption and all-exempt months.
- [ ] Multi-rate rows display sub-period date ranges; footers read `"Strana X z Y"`.
- [ ] `Draft: true` renders a clear preview watermark.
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

Write `docs/tasks/2099-report.md` (600 tokens at most) and set `Status: review`. The report has:

1. The files changed (`git diff --stat`).
2. Each command, with the last 5 lines of its output.
3. §7 ticked.
4. Deviations.
5. Questions.
6. Owner steps left.

## Risk list (for the reviewer)

`go/internal/stayfee/report.go`, `go/internal/stayfee/save.go`, `go/internal/stayfeepdf/render.go`.

## Owner steps

1. Merge PR `2098` first.
2. Merge this PR with `scripts/merge-pr-on-green.sh` once CI is green.
3. Visually inspect one sample multi-page and one v2 amended hlášení PDF in Preview/Adobe.
