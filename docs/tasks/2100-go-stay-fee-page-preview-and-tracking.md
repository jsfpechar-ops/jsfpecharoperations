# 2100: Stay-fee page UX — pre-seal PDF preview, visible Sent/Paid status, and HTML/link fixes

Status: todo
Depends on: 2099 | Base commit: 6bcf60e5d | Branch: task/2100-go-stay-fee-page-ux
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Improve the `/stay-fees` and `/stay-fees/{id}` pages so hosts can preview the hlášení PDF *before* sealing a period, clearly see Sent and Paid dates/badges on the detail and overview pages, and fix the stray `</div>` in `stay_fee_detail.tmpl` and mismatched email-settings link in `stay_fees.tmpl`.

## 2. Context

Plan: `docs/plans/pdf-and-stay-fee-next-level.md`. Design rules: `docs/design/design-system.md` (read first), AGENTS.md rules 6 (light mode, no-JS forms), 7 (browser & geometry tests, 0 skipped), 9 (concise copy), 10 (UX gate: `test_go_pages_layout_lint_browser.py` + 390/768/1280 screenshots described in PR), 11 (Go first).

Exact excerpts (verify verbatim; if not found, STOP §8):

- `go/internal/web/stayfees/pagetemplates/stay_fee_detail.tmpl:31-42` (`stay_fee_detail.primary`):
  `{{else if not .Issues}}`
  `  <form method="post" action="/stay-fees/{{.ApartmentID}}/finalize" class="inline-form">`
- `go/internal/web/stayfees/pagetemplates/stay_fee_detail.tmpl:142-147` (stray `</div>`):
  `  <div class="action-group">`
  `    <a data-turbo="false" class="ui-btn ui-btn-secondary" href="/stay-fees/{{.ApartmentID}}/pdf?month={{.MonthKey}}" download>{{t "stay_fees.download_pdf"}}</a>`
  `  </div>`
  `  </div>`
  `</section>`
- `go/internal/web/stayfees/pagetemplates/stay_fee_detail.tmpl:196-213` (`#fee-records`):
  `{{if and .Frozen .FilingID}}`
  `<section class="ui-section" id="fee-records" aria-labelledby="fee-records-title">`
- `go/internal/web/stayfees/pagetemplates/stay_fees.tmpl:10-16` (settings URL mismatch):
  `href="/settings/account#settings-stay-fee-emails"`
  `href="/settings#settings-stay-fee-emails"`

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/web/stayfees/preview_pdf.go` | create | `GET /stay-fees/{apartment_id}/preview.pdf` handler rendering inline draft PDF via `stayfeepdf.Renderer{Draft: true}` when `!Issues` (owner-scoped, `Cache-Control: no-store`, nothing persisted) |
| `go/internal/web/stayfees/page_detail.go` | edit | Expose `SentAt`, `PaidAt` (Prague-formatted), and `CanPreview` on detail view struct; wire `preview_pdf` route via `pageAdd` |
| `go/internal/web/stayfees/page_detail_test.go` | edit | Tests for `GET /stay-fees/{id}/preview.pdf` (200 inline PDF when ready, 404/redirect when unowned or blocked) and `SentAt`/`PaidAt` rendering |
| `go/internal/web/stayfees/pagetemplates/stay_fee_detail.tmpl` | edit | Remove stray `</div>` on line 146; add secondary "Preview PDF" link beside "Save period" when `!Frozen && !Issues`; show green Sent/Paid timestamps in `#fee-records` and hide redundant button once recorded |
| `go/internal/web/stayfees/page_list.go` | edit | Expose `Sent` and `Paid` flags on list row view struct so status pills distinguish `Saved` vs `Sent` vs `Paid` |
| `go/internal/web/stayfees/page_list_test.go` | edit | Assert status pills for saved/sent/paid rows and unified settings link |
| `go/internal/web/stayfees/pagetemplates/stay_fees.tmpl` | edit | Unify email settings link to `/settings/account#settings-stay-fee-emails`; render distinct `Saved` / `Sent` / `Paid` pills on desktop table and phone cards |
| `go/internal/web/stayfees/page_i18n.json` | edit | Add CS/EN/VI keys for `stay_fees.preview_pdf`, `stay_fees.records.sent_on`, `stay_fees.records.paid_on`, `stay_fees.status.sent`, `stay_fees.status.paid` (no em dashes) |
| `go/internal/web/stayfees/page_i18n_keys.txt` | edit | List the newly added keys in sorted order |

No other file may change.

## 4. Steps

1. **`go/internal/web/stayfees/preview_pdf.go` — pre-seal draft PDF endpoint.**
   - Register `GET /stay-fees/{apartment_id}/preview.pdf` via `pageAdd` (same auth, owner scoping, month validation, and apartment lookup as `pgDetail`).
   - Build the live unsealed `stayfee.Hlaseni` using `stayfee.BuildHlaseni` (if `stayfee.ReportIssues` is non-empty, redirect back to detail page with flash instead of rendering an invalid PDF).
   - Render via `stayfeepdf.Renderer{Draft: true}.Render(h)` (from brief `2099`) and respond with `Content-Type: application/pdf`, `Content-Disposition: inline; filename="nahled-hlaseni-<period>.pdf"`, `Cache-Control: no-store`.
   - Run: `cd go && go test ./internal/web/stayfees/... 2>&1 | tail -30` (expect PASS).

2. **`go/internal/web/stayfees/page_detail.go` & `stay_fee_detail.tmpl` — preview button, Sent/Paid state, HTML fix.**
   - Remove the stray `</div>` on line 146 of `stay_fee_detail.tmpl`.
   - In `stay_fee_detail.primary`, when `{{else if not .Issues}}`, render a secondary link `<a data-turbo="false" class="ui-btn ui-btn-secondary" target="_blank" rel="noopener" href="/stay-fees/{{.ApartmentID}}/preview.pdf?month={{.MonthKey}}">{{t "stay_fees.preview_pdf"}}</a>` beside the primary "Save period" button (still exactly one primary on the page).
   - In `page_detail.go`, pass formatted `SentAtDisplay` and `PaidAtDisplay` (Prague date `DD.MM.YYYY`) from `period.SentAt` / `period.PaidAt`.
   - In `#fee-records`, display green `ui-badge-done` pills showing `Sent on DD.MM.YYYY` and/or `Paid on DD.MM.YYYY` when recorded, and only show the corresponding "Mark sent" / "Mark paid" button when not yet recorded.
   - Run: `cd go && go test ./internal/web/stayfees/... 2>&1 | tail -30` (expect PASS).

3. **`go/internal/web/stayfees/page_list.go`, `stay_fees.tmpl`, `page_i18n.json`, `page_i18n_keys.txt`.**
   - Change line 16 of `stay_fees.tmpl` from `/settings#settings-stay-fee-emails` to `/settings/account#settings-stay-fee-emails` so both links match.
   - Expose `Sent` (`period.SentAt != ""`) and `Paid` (`period.PaidAt != ""`) on the list row struct, and display `Paid` (`p-ok`), `Sent` (`p-warn`), or `Saved vN` (`p-warn`) cleanly in both desktop table and `.stays-phone` cards.
   - Add CS/EN/VI i18n keys cleanly (no em dashes).
   - Run: `cd go && go test ./internal/web/stayfees/... 2>&1 | tail -30` (expect PASS).

4. **UX Gate verification (AGENTS.md #7, #10).**
   - Run `test_go_pages_layout_lint_browser.py` with `UBYHOST_REQUIRE_BROWSER=1 UBYHOST_SHOTS_DIR=/tmp/shots` (0 skipped, 0 findings on host pages).
   - Open `/tmp/shots/layout-lint/` 390/768/1280 PNGs for `/stay-fees` and `/stay-fees/{id}`, inspect them, and record per-page observations in the PR body + tick the design-system checklist.

## 5. Do not touch

- `go/internal/web/stayfees/download.go` (owned by brief `2098`).
- `go/internal/stayfeepdf/render.go` (owned by brief `2099`).
- `App/app/templates/` (Go-first; AGENTS.md #11).
- No inline `<style>` / `style=""` / raw hex in templates (`docs/design/design-system.md`).
- Never push to `main` (AGENTS.md #8).

## 6. Commands

- `cd go && go test ./internal/web/stayfees/... 2>&1 | tail -30` → PASS.
- `cd App && UBYHOST_REQUIRE_BROWSER=1 UBYHOST_SHOTS_DIR=/tmp/shots .venv/bin/python -m pytest tests/test_go_pages_layout_lint_browser.py -q --tb=short -x 2>&1 | tail -30` → PASS (0 skipped).
- `python3 scripts/context_lint.py 2>&1 | tail -20` → `context lint: OK`.

## 7. Acceptance

- [ ] Stray `</div>` removed from `stay_fee_detail.tmpl`; HTML validates cleanly.
- [ ] Unsealed, blocker-free `/stay-fees/{id}` offers a secondary "Preview PDF" button opening an inline watermarked draft without creating a `stay_fee_filing` row.
- [ ] Sealed `/stay-fees/{id}` displays Sent and Paid dates/badges when recorded; `/stay-fees` distinguishes Saved / Sent / Paid status pills.
- [ ] Both email-settings links on `/stay-fees` point to `/settings/account#settings-stay-fee-emails`.
- [ ] `test_go_pages_layout_lint_browser.py` passes with 0 skipped; 390/768/1280 screenshots inspected and described in the PR; design-system checklist ticked.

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

Write `docs/tasks/2100-report.md` (600 tokens at most) and set `Status: review`. The report has:

1. The files changed (`git diff --stat`).
2. Each command, with the last 5 lines of its output.
3. §7 ticked.
4. Deviations.
5. Questions.
6. Owner steps left.

## Risk list (for the reviewer)

`go/internal/web/stayfees/preview_pdf.go`, `go/internal/web/stayfees/page_detail.go`, `go/internal/web/stayfees/pagetemplates/stay_fee_detail.tmpl`, `go/internal/web/stayfees/pagetemplates/stay_fees.tmpl`.

## Owner steps

1. Merge PR `2099` first.
2. Merge this PR with `scripts/merge-pr-on-green.sh` once CI is green.
3. Open a completed month in `/stay-fees`, click Preview PDF before sealing, then seal and mark Sent/Paid to confirm badges update.
