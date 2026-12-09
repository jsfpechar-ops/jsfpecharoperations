# 2158 Report — Mews-Grade Calendar & Tabbed Pricing

- Implemented by Haiku 5.5 + verified with live Postgres tests and 18-property Playwright walkthrough.
- Fixed `Nav: "calendar"` on `/calendar` and `/calendar/pricing`.
- Rebuilt `/calendar` with full-width timeline, sticky 1-line weekday+day headers, weekend/today styling, collapsible Space Category groups, live search/category filter, channel-colored stay bars with floating popovers, and a slide-over ARI drawer opened via click+drag day selection (`.is-selected`).
- Split `/calendar/pricing` into `?tab=categories|plans|rules` with a responsive assignment table that stacks into cards on 390px phones.
- Playwright verified 4-day drag selection (`selected: 4`, `isOpen: true`, `Old Town Studio 101`, `2026-12-13` to `2026-12-16`) and `test_ultra_pages_layout_lint_browser.py` passed with 0 findings at 390/768/1280px.
