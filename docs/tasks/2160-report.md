# 2160 report: V2 shell Channels link and ultrawide cap

Status: review
Branch: `cursor/channex-ultra-polish-2a8e` (not committed or pushed, per owner instruction)

## Files changed

- `go/internal/hostweb/layout/shell.html`
  - `layout.shell_v2` desktop side nav: added `Channels` (`/channels`, `nav.channels`, `external-link` icon) after Properties, gated on `{{- if .HasPMS}}`, with `on` and `aria-current` when `.Nav == "channels"`.
  - Phone "More" sheet (`#more-sheet`): added the same link, gated on `.HasPMS`, with `data-ultra-more-channels`.
- `static/pms-channels.css`: added `max-width: 1440px; width: 100%;` to `.ui-channels-frame`, `[data-channels-status-card]` and `.ui-channels-table`.

## Not changed

- The 5-slot `ui-tabbar` (phone bottom bar) is untouched.
- The legacy `.tabs` nav is untouched. It is a fixed bottom bar and adding a sixth slot would break the layout.
- The tablet view uses the desktop `side-nav`, so it gets the link with no separate edit.
- `layout.go` and `ultra_nav.go` already contained `/channels` from PR #1461.

## Commands

```
cd go && UBYHOST_TEST_DATABASE_URL=... go test -count=1 ./internal/hostweb/layout/... ./internal/web/pmsweb/... 2>&1 | tail -30
ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout	1.061s
ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/pmsweb	1.690s
```

## Checklist (brief 7)

- [x] Desktop V2 sidebar shows Channels when `HasPMS`, gated.
- [x] Highlights when `Nav == "channels"`.
- [x] Mobile menu entry gated on `HasPMS`.
- [x] Phone 5-slot tab bar intact.
- [x] Layout and pmsweb tests pass.
- [x] No raw hex, no `<style>`, no `style=""` added. Tokens only.

## Deviations and questions

- The brief names "the channels hub and apartment channels sections" for the width cap but no template paths. The cap targets the existing classes in `pms-channels.css` (`.ui-channels-frame`, `[data-channels-status-card]`, `.ui-channels-table`). Owner should confirm these cover the intended sections.
- No new Go test asserts the Channels link renders. The existing tests passed, but none check it directly.
- No browser or screenshot tests were run. This is a template and CSS change on host pages, so the design-system UX gate (rule 7/10) still applies before merge.

## Owner steps left

- Review the visual result at 390/768/1280 before merging. This is the UX gate for host pages.
