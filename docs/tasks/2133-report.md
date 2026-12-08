# 2133 report

Status: blocked

## Files changed (commits 02e1ecf8a, step 2, step 3, step 5)

- `go/internal/pms/rate_limiter.go` (86 lines): per-key token bucket, 20 per 60s, injectable Now and Sleep.
- `go/internal/pms/ari_worker.go` (229): FIFO drain, batches by apartment and kind, compress, clamp, backoff, 8-attempt fail.
- `go/internal/pms/ari_worker_test.go` (248), `rate_limiter_test.go` (31).
- `go/internal/pms/booking_ingest.go` (162): PII-before-ACK ordering, masked, filed-stay, foreign, skip-and-ack, feed drain.
- `go/internal/pms/webhook_handler.go` (69): 404 when disabled, 405, 1 MiB limit, 401, own-user ARI echo ignored.
- `go/internal/pms/booking_webhook_test.go` (220), `webhook_handler_test.go` (73).

## Commands (last 5 lines)

- `go test -race -count=1 ./internal/pms/... ./cmd/ubyhost-web/...`: `ok` for pms, pms/channex, ubyhost-web.
- `go vet ./internal/pms/... ./cmd/ubyhost-web/...`: no output (clean).
- `gofmt -l internal/pms`: no output.
- `python3 scripts/context_lint.py`: `context lint: OK` (WARN lines are pre-existing, other briefs).

## Section 7

- [x] `AckBookingRevision` never runs after a failed write, and runs after commit (tests).
- [x] Filed-stay change raises critical `pms_filed_stay_changed`, records and ACKs, and never mutates (ingestor level; the adapter must honour `FiledConflict`).
- [x] Availability and restrictions are never mixed, `<= 20/min` per property, 429/5xx backoff (tests).
- [ ] `POST /webhooks/channex` is NOT mounted. The handler is tested (401, 404, echo), but `register_pms.go` is not written.
- [x] `go test -race` and `go vet` clean.

## Deviations

- Read scope: only the 5 named files plus brief. Did not open `register_web_webhooks.go`, `statemachine`, `billing`. Brief §2 anchor 2 is unverified.
- `webhook_handler.go` cannot import `channex` (cycle: channex imports pms). Verify and Parse are injected. Wiring must pass `channex.VerifyWebhookSignature` and `channex.ParseWebhookEvent`.
- Backoff is capped at 30m for attempts 4 to 7. Attempt 8 fails and raises `pms_ari_failed`.
- Masked contact: raises `pms_contact_masked` and does NOT ACK, so the revision stays in the feed.
- Added exception code `pms_foreign_guest` (info). It was not in the brief.
- Not done: `register_pms.go`, all Postgres adapters (ARIQueue, BookingWriter, PropertyResolver, ExceptionSink), `RecoverBookingsSince` (Provider has no bookings-list call), hourly drift reconciliation, the cross-tick FIFO guard (needs SQL), and a reaper for rows stuck in `pushing`.

## Questions

1. Columns of reservation, guest contact, `stay_event`, `agent_exception`, and where the filed flag (`submit_state = 'sent'`) lives, for `FindBooking`.
2. `registerRoutes` signature and the `billing.PMSEnabled` import path.
3. `pms_ari_outbox.payload_json` format. I assumed a JSON array of `AvailabilityUpdate` or `RestrictionUpdate`.
4. Channex signature header name. I assumed `X-Channex-Signature`.
5. Does `ListBookingRevisionsFeed(ctx, "")` return all properties?
6. Confirm: masked contact should stay un-ACKed.

## Owner steps left

None yet. Next session: write `register_pms.go` and the Postgres adapters after Questions 1 to 4 are answered.
