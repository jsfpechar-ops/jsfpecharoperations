# 2151: Team Accounts & Property-Scoped RBAC (/team) + Owner Monthly Performance Statements (/statements) (Phase M4.1–M4.2)

Status: done
Depends on: 2155 | Base commit: f429a3bcf | Branch: cursor/ultra-m1-inbox-leon-compose-4302
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Deliver agency-scale multi-user Team Accounts with property-scoped RBAC (`owner`, `manager`, `reception`, `cleaner`, `read_only`) and full actor audit logging (`/team`), plus Owner Monthly Performance Statements (`/statements` + CSV export) reporting occupancy %, channel mix, Czech stay-fee totals, and UbyPort filing compliance rate.

## 2. Context

Migration `00042_pms_m4_team_rbac_and_ultra_billing.sql` (`workspace_member` table) is ALREADY applied.
Design rules (`docs/design/design-system.md`):
- Tokens only (`static/tokens.css`), ZERO raw hex/rgb/hsl, ZERO `<style>` or `style=""`, ZERO em dashes, at most 1 `ui-btn-primary` per page, `ui-page-narrow` + `ui-section-card` for `/team`, clean responsive cards-on-phone/table-on-desktop for `/statements`, CS & EN i18n parity.
- Security: every route checks login + `HasPMS` (404 when off/non-Ultra) + CSRF on POST + strict `owner_user_id` tenant scoping; invite tokens are 32-byte crypto/rand stored ONLY as SHA-256 hex in `invite_token_hash`; every mutation writes an `audit` row with actor username and `owner_user_id`.

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/team/rbac.go` | create | Role constants (`owner`, `manager`, `reception`, `cleaner`, `read_only`), permission matrix `Can(role, perm)`, `Member` struct, Postgres `PGStore` (invite, accept token, list, update role/property scope, revoke, `AllowedApartmentIDs`, `ActorRole`, audit writes). |
| `go/internal/team/rbac_pg_test.go` | create | Real Postgres 17 tests proving permission matrix, invite->accept->role change->revoke lifecycle, property scope filtering, cross-tenant isolation, and audit log rows. |
| `go/internal/web/team/handlers.go` | create | `GET /team`, `POST /team/invite`, `POST /team/{id}/role`, `POST /team/{id}/revoke`, `GET /team/accept/{token}`, `POST /team/accept/{token}` (CSRF + capability + owner-only role checks). |
| `go/internal/web/team/templates/team.tmpl` | create | Wolt-calm Team management UI (members list, role/property-scope controls, invite form). |
| `go/internal/web/team/i18n.json` | create | CS & EN parity keys (zero em dashes). |
| `go/internal/web/team/team_test.go` | create | HTTP/security/design-system invariant tests (non-Ultra 404, CSRF 403, cross-tenant 404, CS/EN parity, zero inline styles/raw hex/em dashes). |
| `go/internal/statements/report.go` | create | Real Postgres monthly statement generator (`GenerateMonthlyStatement(ctx, pool, ownerID, yearMonth, apartmentID)`): available nights, booked nights, occupancy %, channel mix breakdown, stay-fee CZK due/collected summary, UbyPort compliance %, and CSV formatter `FormatCSV`. |
| `go/internal/statements/report_pg_test.go` | create | Real Postgres 17 tests proving occupancy math, multi-channel breakdown, stay-fee totals, UbyPort rate, tenant isolation, and CSV export. |
| `go/internal/web/statements/handlers.go` | create | `GET /statements` (month & apartment filters) and `GET /statements/export.csv` (RFC 4180 CSV download with safe Content-Disposition & formula-injection neutralizing). |
| `go/internal/web/statements/templates/statements.tmpl` | create | Calm Owner Statement page (month/property selector, quiet summary KPIs, channel mix table/cards, stay-fee & compliance table/cards, CSV download button). |
| `go/internal/web/statements/i18n.json` | create | CS & EN parity keys (zero em dashes). |
| `go/internal/web/statements/statements_test.go` | create | HTTP/security/design-system invariant tests (non-Ultra 404, CSV formula safety, CS/EN parity, zero raw hex/inline styles/em dashes). |
| `static/pms-agency.css` | create | Shared token-only CSS for `/team` and `/statements` (390/768/1280px responsive, cards on phone, tables on desktop, >= 16px button gaps). |

## 4. Steps

1. Implement `go/internal/team/` + Postgres 17 tests.
2. Implement `go/internal/statements/` + Postgres 17 tests.
3. Implement `go/internal/web/team/`, `go/internal/web/statements/`, and `static/pms-agency.css` strictly obeying `docs/design/design-system.md`.
4. Run `go test -race -count=1 ./internal/team/... ./internal/web/team/... ./internal/statements/... ./internal/web/statements/...` against real Postgres 17.

## 5. Do not touch

- Do NOT modify `go/cmd/ubyhost-web/` (orchestrator wires routes after reviewing diffs).

## 6. Commands

```bash
cd go && UBYHOST_TEST_DATABASE_URL="postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable" go test -race -count=1 ./internal/team/... ./internal/web/team/... ./internal/statements/... ./internal/web/statements/... 2>&1 | tail -30
```

## 7. Acceptance

- [ ] Team RBAC matrix, property-scoped access, invite token hashing, and audit logging proven on real Postgres 17.
- [ ] Monthly Owner Statements (occupancy %, channel mix, stay-fee CZK, UbyPort compliance %, CSV export) proven on real Postgres 17.
- [ ] Both UIs follow `docs/design/design-system.md` (zero raw colors/inline styles/em dashes, CS/EN parity, responsive 390/768/1280px).

## 8. Stop and ask

- Any ambiguity in `audit` table schema (verify via `migrations_pg/00001_baseline.sql`).

## 9. Report

Write `docs/tasks/2151-report.md` and set `Status: review`.
