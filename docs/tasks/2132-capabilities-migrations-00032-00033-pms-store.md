# 2132: `billing.Capabilities` Gate, Migrations `00032` + `00033`, State Machines & Channex Provisioning Store

Status: blocked
Depends on: 2131 | Base commit: 0e12117af | Branch: cursor/pms-whitelabel-nextpax-plan-074c
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

1. Add the central `billing.Capabilities` resolver (`HasPMS`, `HasInbox`, `HasARI`, `HasReviews`) in `go/internal/billing/capabilities.go` so `Standard`/`Max` remain 100% untouched while `Ultra` (or flag-enabled pilot accounts via `UBYHOST_PMS_ENABLED` + `UBYHOST_PMS_EMAILS`) unlocks PMS features cleanly.
2. Create additive PostgreSQL migrations `migrations_pg/00032_pms_core.sql` and `migrations_pg/00033_pms_ari.sql`, update `go/internal/schema/testdata/goose_statements_golden.json`, and register new state machines in `go/internal/statemachine/tables.go`.
3. Create `go/internal/pms/store.go` and `go/internal/pms/provision.go` for tenant-scoped Postgres persistence and Channex `Group` / `Property` / `RoomType` / `RatePlan` provisioning with strict cross-tenant isolation.

## 2. Context

Plan: `docs/plans/pms-whitelabel-channex-20261208.md`.
Hard rules: SQL via `pgxpool` `$1..$n` only (#5), additive goose migrations (#5), explicit state machines (#5), never call external APIs inside a DB transaction (#5), zero PII logged (#2), `go/internal/schema/golden_test.go` verifies SHA-256 hashes of every `UpStatements` in `migrations_pg/*.sql`.

Exact anchors (verify before editing):
- `go/internal/billing/quote.go:22`: `var plans = map[string]bool{"standard": true, "max": true}`
- `go/internal/statemachine/tables.go:121`: `"submission.state": {`
- `go/internal/schema/testdata/goose_statements_golden.json:416`: `"00031_agentic_spine.sql": {`

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/billing/capabilities.go` | create | `Capabilities{HasPMS, HasInbox, HasARI, HasReviews}` + `ResolveCapabilities(plan, status, email string, getenv func(string) string) Capabilities` + `PMSEnabled(getenv)` |
| `go/internal/billing/capabilities_test.go` | create | Unit tests for Standard/Max/Ultra, trial/paused/canceling states, `UBYHOST_PMS_ENABLED=0/1`, and `UBYHOST_PMS_EMAILS` pilot allowlist |
| `migrations_pg/00032_pms_core.sql` | create | Additive tables: `pms_workspace`, `pms_property_map`, `pms_revision_log`, `reservation_external_source` (all cascade on `user_account`/`apartment`/`reservation` delete, zero card/passport fields) |
| `migrations_pg/00033_pms_ari.sql` | create | Additive tables: `property_rate_plan`, `property_calendar_day`, `pms_ari_outbox` (with FIFO index `(owner_user_id, property_id, state, available_at, id)`) |
| `go/internal/schema/testdata/goose_statements_golden.json` | edit | Add exact SHA-256 statement hash entries for `00032_pms_core.sql` and `00033_pms_ari.sql` matching `schema.UpStatements` |
| `go/internal/statemachine/tables.go` | edit | Add alphabetical machines: `pms_ari_outbox.state` (`pending/pushing/synced/failed`) and `pms_property_map.status` (`pending/active/paused/error`) |
| `go/internal/pms/store.go` | create | `PGStore` CRUD for `pms_workspace`, `pms_property_map`, `property_rate_plan`, `property_calendar_day`, `pms_revision_log`, `reservation_external_source`, `pms_ari_outbox` — EVERY query enforces `owner_user_id = $1` |
| `go/internal/pms/provision.go` | create | `ProvisionWorkspace` and `ProvisionApartment` (calls `Provider` outside DB tx, persists UUID mappings idempotently, never creates duplicate Channex properties if already mapped) |
| `go/internal/pms/store_test.go` | create | Unit + mock-provider tests (plus PG integration tests skipped cleanly when `UBYHOST_TEST_DATABASE_URL` is unset): idempotent provisioning, state transitions via `statemachine.Allowed`, cross-tenant isolation checks |

## 4. Steps

1. Create `go/internal/billing/capabilities.go` and `capabilities_test.go`:
   - `HasPMS` is `false` whenever `UBYHOST_PMS_ENABLED` is off (`0`/empty) unless the host's lowercased email is in `UBYHOST_PMS_EMAILS` AND `UBYHOST_PMS_ENABLED` is not explicitly `"0"`.
   - When `UBYHOST_PMS_ENABLED=1`: active/trialing `plan == "ultra"` (or email in `UBYHOST_PMS_EMAILS`) gets `HasPMS=true, HasInbox=true, HasARI=true, HasReviews=true`. `standard` and `max` get all `false`. `paused` accounts get all `false` (fail closed).
   - Do NOT modify `quote.go` or break `quote_fixtures.json` yet (`ultra` pricing lands in Brief `2141`).
2. Create `migrations_pg/00032_pms_core.sql` (`-- +goose Up` / `-- +goose Down`):
   - `pms_workspace(owner_user_id bigint PRIMARY KEY REFERENCES user_account(id) ON DELETE CASCADE, provider text NOT NULL, external_group_id text NOT NULL, created_at text NOT NULL, updated_at text NOT NULL)`.
   - `pms_property_map(apartment_id bigint PRIMARY KEY REFERENCES apartment(id) ON DELETE CASCADE, owner_user_id bigint NOT NULL REFERENCES user_account(id) ON DELETE CASCADE, provider text NOT NULL, external_property_id text NOT NULL, external_room_type_id text NOT NULL, external_rate_plan_id text NOT NULL, chat_enabled boolean NOT NULL DEFAULT false, status text NOT NULL DEFAULT 'pending', last_sync_at text, last_error text NOT NULL DEFAULT '', created_at text NOT NULL, updated_at text NOT NULL, CONSTRAINT pms_property_map_status_check CHECK (status IN ('pending','active','paused','error')))` + unique index `(provider, external_property_id)`.
   - `pms_revision_log(revision_id text PRIMARY KEY, owner_user_id bigint NOT NULL REFERENCES user_account(id) ON DELETE CASCADE, provider text NOT NULL, external_booking_id text NOT NULL, status text NOT NULL, received_at text NOT NULL, acked_at text)` + index `(received_at)`.
   - `reservation_external_source(reservation_id bigint PRIMARY KEY REFERENCES reservation(id) ON DELETE CASCADE, owner_user_id bigint NOT NULL REFERENCES user_account(id) ON DELETE CASCADE, provider text NOT NULL, external_booking_id text NOT NULL, ota_name text NOT NULL DEFAULT '', ota_reservation_code text NOT NULL DEFAULT '', guest_country_iso text NOT NULL DEFAULT '', message_thread_id text NOT NULL DEFAULT '', created_at text NOT NULL, updated_at text NOT NULL)` + unique index `(owner_user_id, provider, external_booking_id)`.
3. Create `migrations_pg/00033_pms_ari.sql`:
   - `property_rate_plan(id bigint GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY, owner_user_id bigint NOT NULL REFERENCES user_account(id) ON DELETE CASCADE, apartment_id bigint NOT NULL REFERENCES apartment(id) ON DELETE CASCADE, title text NOT NULL, currency text NOT NULL DEFAULT 'CZK', external_rate_plan_id text NOT NULL DEFAULT '', base_price_minor bigint NOT NULL DEFAULT 0, default_min_stay integer NOT NULL DEFAULT 1, is_default boolean NOT NULL DEFAULT true, created_at text NOT NULL, updated_at text NOT NULL)`.
   - `property_calendar_day(apartment_id bigint NOT NULL REFERENCES apartment(id) ON DELETE CASCADE, rate_plan_id bigint NOT NULL REFERENCES property_rate_plan(id) ON DELETE CASCADE, owner_user_id bigint NOT NULL REFERENCES user_account(id) ON DELETE CASCADE, day text NOT NULL, availability integer NOT NULL DEFAULT 1, price_minor bigint NOT NULL DEFAULT 0, min_stay integer NOT NULL DEFAULT 1, max_stay integer NOT NULL DEFAULT 0, cta boolean NOT NULL DEFAULT false, ctd boolean NOT NULL DEFAULT false, stop_sell boolean NOT NULL DEFAULT false, updated_at text NOT NULL, PRIMARY KEY (apartment_id, rate_plan_id, day))`.
   - `pms_ari_outbox(id bigint GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY, owner_user_id bigint NOT NULL REFERENCES user_account(id) ON DELETE CASCADE, apartment_id bigint NOT NULL REFERENCES apartment(id) ON DELETE CASCADE, kind text NOT NULL CHECK (kind IN ('availability','restrictions')), payload_json text NOT NULL, state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','pushing','synced','failed')), attempts integer NOT NULL DEFAULT 0, available_at text NOT NULL, processed_at text, last_error text NOT NULL DEFAULT '', created_at text NOT NULL)` + index `(apartment_id, state, available_at, id)`.
4. Update `go/internal/schema/testdata/goose_statements_golden.json` with exact SHA-256 hashes computed by `schema.UpStatements` for `00032_pms_core.sql` and `00033_pms_ari.sql`, and verify `go test ./internal/schema/...` passes!
5. Update `go/internal/statemachine/tables.go` with `pms_ari_outbox.state` and `pms_property_map.status` in alphabetical order (`gofmt` aligned) and verify `go test ./internal/statemachine/...`.
6. Create `go/internal/pms/store.go`, `provision.go`, and `store_test.go`. Ensure every provider HTTP call happens OUTSIDE any Postgres transaction.
7. Run §6 commands and commit each step (`2132 step k`).

## 5. Do not touch

- `go/internal/billing/quote.go` and `quote_fixtures.json` (untouched until Brief `2141`).
- No existing migration files `00001`–`00031`.

## 6. Commands

```bash
cd go && GOTOOLCHAIN=auto go test -race ./internal/billing/... ./internal/schema/... ./internal/statemachine/... ./internal/pms/... 2>&1 | tail -30
cd go && GOTOOLCHAIN=auto go vet ./internal/billing/... ./internal/schema/... ./internal/statemachine/... ./internal/pms/... 2>&1 | tail -20
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance criteria

- [ ] `billing.ResolveCapabilities` keeps `Standard`/`Max` completely disabled for PMS and fails closed when paused or flag off.
- [ ] `migrations_pg/00032_pms_core.sql` and `00033_pms_ari.sql` are valid additive goose migrations and `go test ./internal/schema/...` passes.
- [ ] `pms_ari_outbox.state` and `pms_property_map.status` are registered in `go/internal/statemachine/tables.go` and `go test ./internal/statemachine/...` passes.
- [ ] `ProvisionWorkspace` and `ProvisionApartment` never make HTTP calls inside a DB tx and are idempotent on re-run.
- [ ] All §6 commands pass cleanly.

## 8. Stop and ask

- Any anchor in §2 not found verbatim.
- `schema` golden test fails twice after recomputing hashes.

## 9. Report

Write `docs/tasks/2132-report.md` (<= 600 tokens): files changed, §6 command tails, §7 ticked, deviations. Set `Status: review`.
