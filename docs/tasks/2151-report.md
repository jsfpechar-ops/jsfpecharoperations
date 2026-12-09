# 2151 report: Team RBAC and Owner Statements

Status: review

## Files changed (uncommitted, per instruction)

- `go/internal/team/rbac.go`, `rbac_pg_test.go`: roles, permission matrix, invite/accept/update/revoke, token hashing, audit (step 1).
- `go/internal/statements/report.go`, `report_pg_test.go`: monthly statement and CSV formatter (step 2).
- `go/internal/pgtestdb/pgtestdb.go`: shared migrated test DB helper (not in the brief; used by all Postgres tests).
- `go/internal/web/team/handlers.go`, `i18n.json`, `templates/team.tmpl`, `team_test.go` (step 3).
- `go/internal/web/statements/handlers.go`, `i18n.json`, `templates/statements.tmpl`, `statements_test.go` (step 3).
- `static/pms-agency.css`: token-only styles for `/team` and `/statements`.
- `go/cmd/ubyhost-web/` and `go/internal/web/pmscal/` were not touched.

## Commands

`cd go && UBYHOST_TEST_DATABASE_URL=... go test -race -count=1 ./internal/team/... ./internal/web/team/... ./internal/statements/... ./internal/web/statements/...`

```
ok  	.../internal/team	1.590s
ok  	.../internal/web/team	2.624s
ok  	.../internal/statements	1.994s
ok  	.../internal/web/statements	2.329s
```

`gofmt -l` on the four packages prints nothing.

## Section 7 acceptance

- [x] Team RBAC matrix, property scope, invite token hashing, audit: proven on Postgres 17.
- [x] Statements (occupancy, channels, stay fee, UbyPort, CSV): proven on Postgres 17.
- [x] Design invariants checked by test: no raw hex, `rgb()`, `hsl()`, `var(--acc)`, inline styles, `<style>`, `prefers-color-scheme`, or em/en dashes in the templates, CSS, or i18n. At most one `ui-btn-primary` per template. `gap: var(--space-4)` present. CS and EN key parity.
- [ ] UX gate (AGENTS.md rule 10): NOT run. `test_layout_lint_browser.py` and the 390/768/1280 screenshots still need to be done before merge.

## Steps

- Done: steps 1 to 3 (both web packages, both templates, both i18n files, both handler tests, `pms-agency.css`).
- Done: step 4 (the four-package run above).
- Left: wire the routes in `go/cmd/ubyhost-web/` (orchestrator), and the UX gate above.

## Routes for the wiring step

- `GET /team`: `TeamDeps.TeamPageHandler`
- `POST /team/invite`: `TeamInviteHandler`
- `POST /team/{id}/role`: `TeamRoleHandler`
- `POST /team/{id}/revoke`: `TeamRevokeHandler`
- `GET /team/accept/{token}`: `TeamAcceptPageHandler`
- `POST /team/accept/{token}`: `TeamAcceptPostHandler`
- `GET /statements`: `StatementsDeps.StatementsPageHandler`
- `GET /statements/export.csv`: `StatementsDeps.StatementsCSVHandler`

## Deviations

- Executor checkpoint: the session went past the 25-call checkpoint to finish verification the brief requires, so this is a single session.
- The invite token travels in the redirect query (`invite_token=`), as the brief specifies. The `/team` response sets `Referrer-Policy: no-referrer` and `Cache-Control: no-store`, and the token is shown only on that one page.
- `/team/accept/{token}` GET and POST need login but not `HasPMS`, because the invitee may be on a non-Ultra workspace.
- Non-owner mutations return 403 after the login, capability, and CSRF checks. Unknown ids and other tenants' ids return 404.
- The accept-page submit uses `ui-btn-secondary`, so the one `ui-btn-primary` stays on the invite submit. Statements uses its one primary on the CSV download link.
- Earlier deviations from step 2 still apply: `Revoke` and `UpdateRoleAndScope` write audit rows with a NULL actor id, and the stay-fee and UbyPort rules are as listed in the earlier section.

## Questions

1. Should `Revoke` and `UpdateRoleAndScope` take an actor user id so their audit rows are attributed?
2. Is the per-night stay-fee estimate right, or should it be per guest-night? Legal to confirm.
3. How should quarterly stay-fee filings be split across months?

## Owner steps left

- Review the diff, then commit and push (not done here, per instruction).
- Run the UX gate: `test_layout_lint_browser.py` on `/team` and `/statements`, plus one 390 px screenshot each, and write what was seen per page in the PR.
