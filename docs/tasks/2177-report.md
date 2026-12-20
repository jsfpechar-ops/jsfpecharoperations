# 2177 report

1. Files changed:
   - `static/app2.css` (stay-fee month row left-aligned, `.fee-step-issues` without disc bullets, housebook trigger shape, cleaning form left edge, shares row layout, login lang toggle gap)
   - `static/landing.css` (`.pricing-compare-wrap` horizontal scroll, `.pricing-compare` min-width)
   - `go/internal/web/pmsweb/templates/admin_pms.tmpl` (`scroll-x` on the connected-workspaces wrapper)
   - `docs/tasks/2177-ux-facelift-core-and-public.md`, `docs/tasks/2177-report.md`

2. Commands:
   - Go tests (stayfees, housebook, cleaning, pmsweb, auth, public): all `ok`. Last lines: `ok .../web/auth 106.145s`, `ok .../web/public 4.163s`.
   - `python3 scripts/context_lint.py`: run before this report existed; it failed with only `ERROR ... 2177-report.md is missing`. Exit 1 is cleared by this file. Re-run required.

3. Section 7 ticks: Go tests pass; no golden HTML changed; browser and geometry tests and 390 px screenshots NOT run. Ticks left open.

4. Deviations and gaps:
   - Login: the language-toggle and `Připraveno` tooltip overlap were handled only with generic CSS. The login template was not inspected, so the `tight-row` lint fix and the tooltip overlap are unverified.
   - Legal `<ol>` duplicate numbering, the `/cenik` duplicate heading, and the housebook Export circle were not inspected in the markup. No change made for those items.
   - Cleaning calendar column width / horizontal scroll was not changed; only the form left edge and shares row were touched.
   - Stay-fee "Fix this first" list: styled via CSS; template unchanged.
   - No golden files were changed.
