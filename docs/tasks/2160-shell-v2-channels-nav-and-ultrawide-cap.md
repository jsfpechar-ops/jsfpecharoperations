# 2160 — V2 Shell Sidebar Channels Link (`shell.html`) & Ultrawide Cap

Status: review
Branch: `cursor/channex-ultra-polish-2a8e`

## 1. Objective
Add the `Channels` (`/channels`, `Kanály`) link to the live V2 sidebar in `go/internal/hostweb/layout/shell.html` (desktop sidebar, tablet rail, and mobile menu when `.HasPMS` is true), and cap `/channels` width at `1440px` for ultrawide monitors.

## 2. Context
PR #1461 added `/channels` to `layout.go` and `ultra_nav.go`, but `shell.html` (`layout.shell_v2`) hardcodes its own sidebar nav links separately, so `Kanály` did not appear on `staging.ubyhost.com`.

## 3. Files
- `go/internal/hostweb/layout/shell.html`
- `go/internal/hostweb/layout/*_test.go` (update any test asserting exact V2 sidebar links)
- `static/pms-channels.css`

## 4. Steps
1. In `go/internal/hostweb/layout/shell.html` (`layout.shell_v2`), add the `Channels` link right after `Properties` (`/apartments`), gated on `{{- if .HasPMS}}`:
   `<a class="nav{{if eq .Nav "channels"}} on{{end}}" href="/channels" {{if eq .Nav "channels"}}aria-current="page"{{end}}>{{icon "external-link" 18}}{{t "nav.channels"}}</a>`
2. Also check the tablet rail (`class="tab"`) and mobile menu in `shell.html` and add `/channels` gated on `.HasPMS` where appropriate without breaking the 5-slot phone bottom tab bar.
3. In `static/pms-channels.css`, cap the channels hub and apartment channels sections at `max-width: 1440px; width: 100%;` using token-safe CSS (no raw hex, no `<style>`).

## 5. Do not touch
`go/internal/web/pmscal/*`, `go/internal/web/inbox/*`, `static/pms-calendar.*`, `static/pms-inbox.*`.

## 6. Commands
`cd go && UBYHOST_TEST_DATABASE_URL="postgresql://ubyhost:ubyhost@127.0.0.1:5432/postgres" go test -count=1 ./internal/hostweb/layout/... ./internal/web/pmsweb/... 2>&1 | tail -30`

## 7. Acceptance
`shell.html` renders `Kanály` / `Channels` in the V2 sidebar when `HasPMS` is true, highlights it when `Nav == "channels"`, hides it when `HasPMS` is false, and all layout + pmsweb tests pass.

## 8. Stop and ask
Stop if any non-PMS snapshot test breaks unexpectedly.

## 9. Report
Write `docs/tasks/2160-report.md`.
