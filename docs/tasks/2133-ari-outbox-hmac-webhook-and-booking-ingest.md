# 2133: Event-Driven Batched ARI Outbox (`20 ARI/min`), Global HMAC Webhook & PII-Before-ACK Booking Ingestion

Status: blocked
Depends on: 2132 | Base commit: 0e12117af | Branch: cursor/pms-whitelabel-nextpax-plan-074c
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Build the **Channex certification-grade sync core** inside `go/internal/pms/` and register its webhook route and background worker in `go/cmd/ubyhost-web/`:
1. **Event-driven batched ARI outbox worker (`ari_worker.go`):** Consumes `pms_ari_outbox` in FIFO order per property, run-length compresses consecutive identical dates into `date_from`/`date_to` ranges, strips past dates (`date < today`), clamps negative availability to `0`, batches `availability` separately from `restrictions` (partial field deltas only), enforces `<= 20 ARI/min` token-bucket throttling per property, retries 429/5xx with exponential backoff, ignores Channex `ari` echo webhooks from our own `user_id`, and supports hourly drift-correction reconciliation.
2. **PII-before-ACK booking ingestion (`booking_ingest.go`):** Fetches `GET /api/v1/booking_revisions/:id` (and 15-min fallback poll `GET /api/v1/booking_revisions/feed` — **draining until empty** when `meta.total > meta.limit`, **skip-and-ack** unknown `property_id`s so stray properties never wedge the poller, **never breaking the loop on one bad revision** — alert loudly & continue draining), extracts guest `mail`, `phone`, `country`, `language`, `occupancy`, and room stay dates, commits the reservation + `reservation_external_source` + `pms_revision_log` + `stay_event` + `agent_exception` (for foreign-guest flagging, overbookings, or conflicts/cancellations on `sent` UbyPort stays) **durably to Postgres BEFORE calling `POST /api/v1/booking_revisions/:id/ack`**. Also provides a **manual time-scoped outage recovery** helper (`RecoverBookingsSince(ctx, since)`) using `GET /api/v1/bookings?filter[inserted_at][gte]=...` (never run as a cron).
3. **Global HMAC-SHA256 webhook receiver (`POST /webhooks/channex`):** Fast-acks `200 OK` after verifying signature & enqueuing async processing; handles `booking*`, `non_acked_booking`, `message`, `message_thread_booking_assigned`, `review`, `updated_review`, and `ari` events.

## 2. Context

Plan: `docs/plans/pms-whitelabel-channex-20261208.md`.
Hard rules: UbyPort filing correctness beats every other feature (#1 — cancellations/date moves on `sent` stays raise an `agent_exception` instead of silently mutating filed police records), zero PII logged (#2), atomic state transitions (#5), never call Channex inside a DB transaction (#5).

Exact anchors (verify before editing):
- `go/cmd/ubyhost-web/register_agent_runtime.go:20`: `func init() {`
- `go/cmd/ubyhost-web/register_web_webhooks.go:15`: `func init() { registerRoutes(registerWebWebhooks) }`
- `go/internal/actions/types.go:10`: `const (`

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/pms/ari_worker.go` | create | `ARIWorker`: event-driven FIFO drain of `pms_ari_outbox` with per-property `20/min` rate limiter (`RateLimiter` injectable clock for deterministic tests), separate `availability` vs `restrictions` batching, 429/5xx exponential backoff, atomic `statemachine.Allowed` transitions (`pending->pushing->synced|failed`) |
| `go/internal/pms/booking_ingest.go` | create | `BookingIngestor`: `ProcessRevision(ctx, revID)` & `PollUnackedFeed(ctx)` — **strictly persists booking + guest contact + `country` + `reservation_external_source` + `stay_event` in Postgres BEFORE calling `AckBookingRevision`**; handles `new`/`modified`/`cancelled`; blocks silent overwrite of already-`sent` UbyPort stays by raising `agent_exception` (`pms_filed_stay_changed`); detects masked `***` revisions and raises `agent_exception` (`pms_contact_masked`); auto-enqueues availability decrement into `pms_ari_outbox` |
| `go/internal/pms/webhook_handler.go` | create | `WebhookHandler` (`POST /webhooks/channex`): verifies HMAC-SHA256 (`CHANNEX_WEBHOOK_SECRET`), rejects invalid signatures with `401`, dispatches booking/message/review/ari events asynchronously, returns `200 OK` fast; returns `404` when `UBYHOST_PMS_ENABLED` is off |
| `go/internal/pms/sync_test.go` | create | Rigorous tests: (1) PII-before-ACK ordering proof (fake Provider asserts DB write happened BEFORE `AckBookingRevision` was called, and if DB write fails `AckBookingRevision` is NEVER called!); (2) masked `***` detection raises exception; (3) cancellation of `sent` UbyPort stay preserves filed record & raises exception; (4) `20 ARI/min` rate limiter & batching separation (`availability` vs `restrictions`); (5) 429/5xx retry + backoff; (6) webhook HMAC tamper `401` + valid `200` + own-`user_id` ARI echo ignored |
| `go/cmd/ubyhost-web/register_pms.go` | create | Register `POST /webhooks/channex` via `registerRoutes` and background `pms_worker` (ARI outbox drain + 10-min `booking_revisions/feed` fallback poller) via `registerBackground`, dormant unless `UBYHOST_PMS_ENABLED=1` |

## 4. Steps

1. Implement `go/internal/pms/ari_worker.go`:
   - Build a clean per-property token bucket (`20 tokens / 60s`, injectable `Now` & `Sleep` for instant unit tests).
   - Batch consecutive `pending` rows for the same `(apartment_id, kind)` (never mix `availability` and `restrictions` in one call, per Channex certification test rules).
   - Transition `pending -> pushing` via atomic `UPDATE ... WHERE id = ANY($1) AND state = 'pending'`, release DB connection, call Channex API, then update `synced` or requeue `pending` with backoff (`30s, 2m, 10m, 30m`, `failed` after 8 attempts + raise `agent_exception` `pms_ari_failed`).
2. Implement `go/internal/pms/booking_ingest.go`:
   - Define a minimal `BookingWriter` interface (implemented by Postgres store + fake in tests) so tests can strictly prove call ordering: `UpsertFromRevision` MUST succeed and commit BEFORE `Provider.AckBookingRevision` is invoked.
   - Deduplicate on `pms_revision_log.revision_id`: if already `acked_at IS NOT NULL`, skip mutation and return nil.
   - Flag foreign guests whenever `guest_country_iso != "" && !strings.EqualFold(guest_country_iso, "CZ")`.
   - Protect `sent` UbyPort stays: if a `modified` or `cancelled` revision touches dates/occupancy on a reservation whose guests are already `submit_state = 'sent'`, record the revision, raise a critical `agent_exception` (`pms_filed_stay_changed`), ACK the revision so Channex doesn't loop, and never auto-delete or auto-refile police records.
3. Implement `go/internal/pms/webhook_handler.go` and `go/cmd/ubyhost-web/register_pms.go`:
   - Enforce max body size (`1 MiB`), constant-time HMAC check, zero PII in `slog` logs (log `event`, `property_id`, `revision_id` only).
   - Mount `POST /webhooks/channex` and background worker cleanly via `init()` without editing `main.go`.
4. Write exhaustive unit tests in `go/internal/pms/sync_test.go` covering all 6 scenarios above with `-race`.
5. Run §6 commands and commit each step (`2133 step k`).

## 5. Do not touch

- `go/cmd/ubyhost-web/main.go` (use `registerRoutes` and `registerBackground` in `register_pms.go`).
- `go/internal/ubyport/` (never alter UbyPort SOAP or filing logic).

## 6. Commands

```bash
cd go && GOTOOLCHAIN=auto go test -race -v ./internal/pms/... ./cmd/ubyhost-web/... 2>&1 | tail -30
cd go && GOTOOLCHAIN=auto go vet ./internal/pms/... ./cmd/ubyhost-web/... 2>&1 | tail -20
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance criteria

- [ ] Unit test proves `AckBookingRevision` is NEVER called if Postgres persistence fails, and ALWAYS happens strictly after commit.
- [ ] Cancellations/modifications on already-`sent` UbyPort stays raise `agent_exception` and never corrupt filed records.
- [ ] ARI outbox batches `availability` separately from `restrictions`, enforces `<= 20 ARI/min` per property, and backs off on 429/5xx.
- [ ] `POST /webhooks/channex` rejects invalid HMAC with `401`, ignores own-`user_id` ARI echoes, and stays `404` when `UBYHOST_PMS_ENABLED` is off.
- [ ] `go test -race` and `go vet` pass cleanly across `./internal/pms/...` and `./cmd/ubyhost-web/...`.

## 8. Stop and ask

- Any anchor in §2 not found verbatim.
- Any test fails twice after one fix attempt.

## 9. Report

Write `docs/tasks/2133-report.md` (<= 600 tokens): files changed, §6 command tails, §7 ticked, deviations. Set `Status: review`.
