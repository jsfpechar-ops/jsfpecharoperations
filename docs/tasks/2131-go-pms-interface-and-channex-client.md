# 2131: Provider-Agnostic `go/internal/pms` Interface, Channex v1 Client & Redacted Golden Fixtures

Status: review
Depends on: none | Base commit: 0e12117af | Branch: cursor/pms-whitelabel-nextpax-plan-074c
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Create the provider-agnostic PMS domain package (`go/internal/pms/`) and the **Channex WhiteLabel API v1** HTTP client (`go/internal/pms/channex/`) with redacted golden fixtures verified against live `staging.channex.io` schemas (`groups`, `properties`, `room_types`, `rate_plans`, `availability`, `restrictions`, `booking_revisions`, `message_threads`, `reviews`, and one-time Channel iFrame session tokens). Pure Go — zero external dependencies, zero DB access, 100% table-driven unit tests using `httptest.Server`.

## 2. Context

Plan: `docs/plans/pms-whitelabel-channex-20261208.md`.
Hard rules: Go-first (#11), privacy first / zero PII in logs (#2), never commit secrets/API keys (#3), no new dependencies (#4).
Channex v1 verified contracts:
- Auth header: `user-api-key: <key>`, JSON:API payloads (`data.id`, `data.type`, `data.attributes`, `data.relationships`).
- Never use `GET /api/v1/bookings` for sync — use `GET /api/v1/booking_revisions/:id`, `GET /api/v1/booking_revisions/feed`, and `POST /api/v1/booking_revisions/:id/ack`.
- Critical Nov 16, 2026 rule: guest `mail`, `phone`, `country`, `address`, `notes` are masked as `***` immediately after `/ack`. The client parses every `customer.*` and `rooms[].occupancy` field cleanly before ACK.
- Separate ARI endpoints: `POST /api/v1/availability` (`{"values":[...]}`) and `POST /api/v1/restrictions` (`{"values":[...]}`). Use pointer fields (`*int64`, `*int`, `*bool` with `omitempty`) on restriction updates so partial updates (e.g. rate-only) never clobber `min_stay_arrival`/`stop_sell`. ARI rates are **minor units (int64 cents/halere)** on write; inbound booking amounts are major-unit decimal strings (`"230.00"`). Filter out past dates (`date < today`) before sending. Provide pure `CompressAvailability` and `CompressRestrictions` run-length range encoders (`date_from`/`date_to` comparing the whole value struct).
- Errors shape: `{"errors":{"code","title","details"}}` where `details` is optional (`[]any` on 400/422, absent on 401 — never assume present).
- Content sync uses `POST` when unmapped and `PUT` when mapped (`{"property":...}`, `{"room_type":...}`, `{"rate_plan":...}` with `sell_mode:"per_room"`, `rate_mode:"manual"`, `options:[{"occupancy":N,"is_primary":true,"rate":0}]`). Note `GET /restrictions` requires `filter[restrictions]=...` or returns 400.
- Global webhook verification: HMAC-SHA256 signature verification (constant-time `hmac.Equal`).
- Retry/backoff on HTTP 429 and 5xx (respecting `Retry-After` when present, bounded exponential backoff, context-cancellation safe); never retry 4xx (except 429).

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/pms/types.go` | create | Provider-agnostic domain types (`Provider`, `Group`, `Property`, `RoomType`, `RatePlan`, `AvailabilityUpdate`, `RestrictionUpdate`, `BookingRevision`, `GuestContact`, `RoomStay`, `Occupancy`, `MessageThread`, `Message`, `Review`, `WebhookEvent`, `IFrameSession`) and `ErrRateLimited`, `ErrNotFound`, `ErrForbidden`, `ErrUpstream` |
| `go/internal/pms/channex/client.go` | create | `Client` (`BaseURL`, `APIKey`, `HTTPClient`, `MaxRetries`, `Sleep`), JSON:API request helper with 429/5xx backoff, PII-safe error wrapping (never includes API key or guest PII in error strings) |
| `go/internal/pms/channex/provision.go` | create | `CreateGroup`, `CreateProperty`, `CreateRoomType`, `CreateRatePlan`, `InstallApplication`, `CreateOneTimeToken` + `ChannelIFrameURL(baseURL, token, propertyID, groupID, channels)` |
| `go/internal/pms/channex/ari.go` | create | `PushAvailability` (`POST /api/v1/availability`), `PushRestrictions` (`POST /api/v1/restrictions`), `GetAvailability`, `GetRestrictions` |
| `go/internal/pms/channex/bookings.go` | create | `GetBookingRevision`, `ListBookingRevisionsFeed`, `AckBookingRevision` (`POST /api/v1/booking_revisions/:id/ack`), full mapping of `customer` (`name`, `surname`, `mail`, `phone`, `country`, `language`) & `rooms[].occupancy` |
| `go/internal/pms/channex/messaging.go` | create | `ListMessageThreads`, `GetMessageThread`, `ListThreadMessages`, `SendBookingMessage`, `SendThreadMessage`, `ListReviews`, `ReplyReview` |
| `go/internal/pms/channex/webhook.go` | create | `VerifyWebhookSignature(secret, headerSig string, body []byte) bool` (HMAC-SHA256 constant-time), `ParseWebhookEvent(body []byte) (pms.WebhookEvent, error)` supporting `booking`, `booking_new`, `booking_modification`, `booking_cancellation`, `non_acked_booking`, `ari`, `message`, `message_thread_booking_assigned`, `review`, `updated_review` |
| `go/internal/pms/channex/testdata/booking_revision.json` | create | Redacted golden fixture matching live Channex `booking_revision` schema (synthetic names/emails only) |
| `go/internal/pms/channex/testdata/message_thread.json` | create | Redacted golden fixture for `message_thread` (booking-linked + Airbnb inquiry without booking) |
| `go/internal/pms/channex/testdata/review_webhook.json` | create | Redacted golden fixture for Channex `review` webhook payload |
| `go/internal/pms/channex/client_test.go` | create | Thorough unit tests (`httptest.Server`): auth headers, 429/5xx retry + Retry-After + non-retry 400/403/404, provision + iFrame URL escaping, ARI availability/restrictions payloads, booking revision parsing (unmasked vs masked `***` detection, occupancy, multi-room, cancellation), messaging/reviews, HMAC webhook verification & tamper rejection, error string PII/secret redaction check |

## 4. Steps

1. Create `go/internal/pms/types.go` with clean, provider-agnostic Go structs and the `Provider` interface (so future adapters like NextPax implement the same contract without touching callers). Include a `HasMaskedContact() bool` helper on `GuestContact` that detects `***` masking.
2. Create `go/internal/pms/channex/client.go`:
   - Enforce `user-api-key` header and `Accept: application/json`.
   - Implement bounded retries (default 3 retries) ONLY for network errors, HTTP 429, and HTTP 5xx; honor `Retry-After` seconds header when valid; respect `ctx.Done()` during sleep.
   - Ensure `Client` errors NEVER leak `APIKey` or raw response guest PII (return status code + Channex `errors.code`/`errors.title` only).
3. Create `provision.go`, `ari.go`, `bookings.go`, `messaging.go`, and `webhook.go` implementing `pms.Provider` on `*channex.Client` (verify with `var _ pms.Provider = (*Client)(nil)`).
   - In `ChannelIFrameURL`, URL-encode all query parameters (`oauth_session_key`, `app_mode=headless`, `redirect_to=/channels`, `property_id`, `group_id`, `channels`).
   - In `bookings.go`, parse `customer` (`name`, `surname`, `mail`, `phone`, `country`, `language`, `address`, `city`, `zip`), `rooms[]` (`room_type_id`, `rate_plan_id`, `booking_room_id`, `checkin_date`, `checkout_date`, `is_cancelled`, `amount`, `days`, `occupancy`), `ota_name`, `ota_reservation_code`, `status`, `arrival_date`, `departure_date`, `arrival_hour`, `currency`, `amount`, `acknowledge_status`.
   - In `webhook.go`, accept both raw hex and `sha256=<hex>` HMAC headers using constant-time `hmac.Equal`, reject empty secrets or malformed signatures cleanly.
4. Create the 3 synthetic redacted golden fixtures in `go/internal/pms/channex/testdata/` (zero real PII, zero API keys).
5. Write comprehensive tests in `go/internal/pms/channex/client_test.go` covering every endpoint, edge case, retry/backoff path, masked `***` detection, HMAC signature tamper/rotation, and context cancellation.
6. Run §6 commands and commit each logical step (`2131 step k`).

## 5. Do not touch

- No existing files outside `go/internal/pms/`.
- Never commit any API key, token, or real staging guest data.

## 6. Commands

```bash
cd go && GOTOOLCHAIN=auto go test -race -v ./internal/pms/... 2>&1 | tail -30
cd go && GOTOOLCHAIN=auto go vet ./internal/pms/... 2>&1 | tail -20
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance criteria

- [ ] `var _ pms.Provider = (*channex.Client)(nil)` compiles cleanly.
- [ ] All Channex endpoints (groups, properties, room_types, rate_plans, iFrame token/URL, availability, restrictions, booking_revisions/feed/ack, message_threads, booking messages, reviews, HMAC webhooks) are implemented and tested against `httptest.Server`.
- [ ] 429/5xx retry respects `Retry-After` and `ctx.Done()`; 400/403/404 never retry; API key never appears in returned errors.
- [ ] Booking revision parser handles both unmasked pre-ACK customer fields and detects post-ACK `***` masked fields.
- [ ] `go test -race ./internal/pms/...` and `go vet ./internal/pms/...` pass with 0 failures and 0 race warnings.

## 8. Stop and ask

- Any dependency not already in `go/go.mod` seems needed.
- Any test fails twice after one fix attempt.

## 9. Report

Write `docs/tasks/2131-report.md` (<= 600 tokens): files changed, §6 command tails, §7 ticked, deviations. Set `Status: review`.
