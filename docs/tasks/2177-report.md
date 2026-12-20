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

## Continuation (part 2)

- Legal TOC (`/privacy`, `/terms`): `.legal-toc ol` in `static/app.css` now has `list-style: none; padding-left: 0`. The `<ol>` is the TOC, whose links already carry `1.`, `2.` text, so the browser no longer draws a second marker. The brief named `app2.css`, but legal pages load `app.css`, not `app2.css`.
- `/cenik` duplicate heading: the pricing tile `pricing.included.t1.title` (cs and en in `catalog_pages.json`) was renamed to `Soukromí hostů bez sledování` / `Guest privacy without tracking`. The privacy-first list keeps `Žádné sledovací cookies`. Golden HTML in `testdata/pages/pricing-*.html` (11 files) updated by replacing the tile heading only.
- Cleaning calendar: scoped rules appended to `static/app2.css` under `body.v2 .cleaning-page`. `.cal-body` scrolls horizontally, and the gantt name column uses `minmax(180px,220px)`. Not checked in a browser; the 390/768/1280 screenshots were not taken.
- House book Export: the real trigger is `button.btn.row-menu-trigger.small` inside `.action-menu.row-menu.csv-in-filter` (`housebook/templates/housebook.tmpl`). No CSS change was needed for this part.
- Login mockup (`Připraveno` / `UbyPort` badge overlap): not changed. The mockup markup is in `auth/templates/signup/auth_base.tmpl` and `auth/acct_templates/shell.tmpl`, and the overlap was not reproduced in this session.
- Go tests (stayfees, housebook, cleaning, pmsweb, auth, public): all `ok`.
