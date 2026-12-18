# 2165: Property Settings Facelift (Phase 3) — Foreigner Police (UbyPort) and Stay Fee Sub-Pages

Status: replaced — shipped in commit 0753d23b9 (briefs 2163-2166)
Depends on: 2163 | Branch: cursor/2165-property-settings-police-and-fee
Executor: Haiku 5.5

## 1. Objective

Facelift the two compliance/reporting sub-pages — **Foreigner police (UbyPort)** (`section=police`) and **Stay fee** (`section=fee`) — into clean, scannable Airbnb/Wolt-style focused sub-pages following `docs/design/design-system.md` while strictly preserving UbyPort filing correctness (`AGENTS.md` Hard Rule #1).

## 2. Context

- Depends on 2163's hub and `?view=settings&section=<slug>` routing (can run independently of 2164).
- Hard Rule #1: UbyPort filing correctness beats every other feature (`docs/UBYPORT_CORE.md`). Do not alter credential storage, IDUB validation, police-letter parsing, or automation-mode semantics.
- Design rules: `docs/design/design-system.md` Rules 1–10 and §5b; `docs/design/pages/properties.md`.
- Note: Keep the police-letter finder help tip/collapsible and Stay fee "More details" (`ui-details-box`) and signature dialog functional without JS.

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/web/properties/apartmentdetail/apartment_detail.tmpl` | edit | Facelift `section=police` (UbyPort connection, facility IDUB, police-letter helper, automation timing) and `section=fee` (4-step stay fee setup: Calculation, Payment, Council + More details, Guest pay + Signature dialog) into clean 720 px `ui-section-card` blocks with one Save per form. |
| `go/internal/web/properties/apartmentdetail/i18n.json`, `i18n_keys.txt` | edit | Keep `cs`, `en`, `vi` keys clean and aligned (no em dashes). |
| `static/app2.css` | edit | Tokenized spacing, typography, and mobile responsiveness for police status badges, automation timing radios, and the 4-step stay fee cards. |
| `go/internal/web/properties/apartment_detail_fee_test.go`, `apartment_police_mismatch_test.go`, `apartment_detail_refused_test.go` | edit | Verify `section=police` and `section=fee` render, validate, and preserve error/mismatch banners after facelift. |

## 4. Steps

1. **Foreigner police (`section=police`):** Split into clean single-level `ui-section-card`s inside one form:
   - Status summary strip (green when ready to report, amber/grey when missing items — never coral fill).
   - UbyPort connection (credentials + inline `?` help tip + clean "Where to find this on the police letter" helper).
   - Facility details (IDUB / police facility fields + mismatch warning banner preserved).
   - Reporting timing / automation mode (clean radio cards matching Autopilot's tokenized radio style, with a quiet cross-link to `section=autopilot`).
   - Single Save button at the end of the form, `return_to` set to `?view=settings&section=police`.
2. **Stay fee (`section=fee`):** Present the 4 numbered steps (`1. Calculation`, `2. Payment`, `3. Council` with `ui-details-box` for "More details", `4. Guest pay`) as clean `ui-section-card`s with clear visual hierarchy, 44 px phone inputs, no nested card borders, preserved signature dialog (`#fee_sig-title`), and one Save button (`return_to` -> `?view=settings&section=fee`).
3. Ensure zero inline `style=""`, zero truncated labels, and >=12 px spacing between neighbours.
4. Run Go tests (including police mismatch, fee, and refused-save tests) + Chromium layout lint and 390/768/1280 screenshots.

## 5. Do not touch

- Do not touch `go/internal/ubyport/`, `go/internal/trustladder/`, or stay-fee calculation math.
- Do not touch `section=basics`, `section=messages`, `section=guide`, `section=calendars`, `section=lock`, or `section=autopilot`.

## 6. Commands

```bash
cd go && gofmt -l ./internal/web/properties/... && go vet ./internal/web/properties/... && go test ./internal/web/properties/... -count=1 2>&1 | tail -30
PYTHONPATH=. UBYHOST_REQUIRE_BROWSER=1 python -m pytest tests/test_go_pages_layout_lint_browser.py -q -rs 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance criteria

- [ ] `section=police` and `section=fee` render as clean 720 px single-column sub-pages with `airbnb-header` back links and single-level `ui-section-card`s.
- [ ] All UbyPort credential/IDUB/mismatch validations, automation timing options, stay fee 4-step fields, and signature dialog work identically without JS.
- [ ] Zero inline `style=""`, zero fine-print clutter, 44 px phone inputs, no sideways scroll at 390/768/1280 px.
- [ ] All `go/internal/web/properties/...` tests and `test_go_pages_layout_lint_browser.py` pass with 0 skipped; 390/768/1280 screenshots inspected and noted in PR.

## 8. Stop and ask

- If any UbyPort or stay-fee POST handler or golden test conflicts with `return_to` normalization.
- If any test fails twice after one fix attempt.

## 9. Report

Write `docs/tasks/2165-report.md` with per-viewport (390/768/1280) visual notes for `police` and `fee`.
