# 2110: Phase 3 — Signed outbound webhooks engine (`go/internal/webhooks`, Go-only)

Status: review
Depends on: none | Base commit: 686270296 | Branch: cursor/phase3-ai-discovery-and-webhooks-6ff9
Executor: Haiku 5.5 | Fits one session: 20 tool calls, 40k tokens

## 1. Objective

Create pure-Go package `go/internal/webhooks` implementing SSRF-safe, HMAC-SHA256-signed, zero-PII outbound webhook delivery for PMS, Zapier, Make, and custom integrations.

## 2. Context

Hard rules: privacy first (#2 — reject any payload key containing guest PII such as passport, doc_number, birth_date, password, secret, email, phone, token), no new dependencies (#4 — Go stdlib only), Go first (#11), never push to `main` (#8).

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/webhooks/webhooks.go` | create | `EventPayload`, `ValidateTargetURL`, `ValidatePayload`, `SignPayload`, `VerifySignature`, `NextRetryDelay`, `Deliver` |
| `go/internal/webhooks/webhooks_test.go` | create | Unit tests for HMAC sign/verify, SSRF URL blocking (http, localhost, 127.0.0.1, 10.x, 169.254.169.254, ::1, fc00::), PII key blocking, backoff cap, and HTTP delivery against `httptest.Server` |

No other file may change.

## 4. Steps

1. **Create `go/internal/webhooks/webhooks.go`.**
   - `EventPayload` struct (snake_case JSON tags):
     `DeliveryID string`, `EventType string`, `OwnerUserID int64`, `OccurredAt string`, `Data map[string]any`.
   - `ValidateTargetURL(rawURL string) error`:
     - Parse URL; require `https` scheme (unless `allowInsecureLocal` is explicitly passed in internal test helper, public `ValidateTargetURL` requires `https` only!), non-empty host, no userinfo.
     - Reject hostnames `"localhost"`, `*.local`, `*.internal`.
     - If host is an IP literal (`net.ParseIP`), reject loopback, private (`IsPrivate`), link-local unicast/multicast, unspecified, and multicast IPs.
   - `ValidatePayload(data map[string]any) error`:
     - Recursively inspect map keys (case-insensitive substring match); reject any key containing `"passport"`, `"doc_number"`, `"document"`, `"birth"`, `"surname"`, `"first_name"`, `"password"`, `"secret"`, `"token"`, `"email"`, `"phone"`, `"iban"`, `"card"`.
   - `SignPayload(secret string, timestampUnix int64, body []byte) string`:
     - Compute `HMAC-SHA256(secret, fmt.Sprintf("%d.%s", timestampUnix, body))` and return `"t=<ts>,v1=<hex>"`.
   - `VerifySignature(secret string, header string, body []byte, now time.Time, maxSkew time.Duration) bool`:
     - Parse `t=<ts>,v1=<hex>`, verify `|now.Unix() - ts| <= int64(maxSkew.Seconds())` (default `5 * time.Minute` if `maxSkew <= 0`), and compare HMAC using `hmac.Equal`.
   - `NextRetryDelay(attempt int) time.Duration`:
     - Exponential backoff: `30s * 2^(attempt-1)` clamped to `[30s, 4h]`.
   - `Deliver(ctx context.Context, client *http.Client, targetURL, secret string, ev EventPayload, now time.Time) (int, error)`:
     - Validate `ValidatePayload(ev.Data)` (always enforced) and `secret != ""`.
     - Marshal `ev` to JSON, compute signature with `SignPayload`, send `POST` with headers:
       - `Content-Type: application/json`
       - `User-Agent: UbyHost-Webhooks/1.0`
       - `X-UbyHost-Event: <ev.EventType>`
       - `X-UbyHost-Delivery: <ev.DeliveryID>`
       - `X-UbyHost-Signature-256: <sig>`
     - Return `(resp.StatusCode, nil)` for 2xx; `(resp.StatusCode, error)` for non-2xx.
     - Use a 10s timeout default client if `client == nil` and disable redirects (`CheckRedirect` returns error so redirects cannot bypass SSRF validation).
2. **Create `go/internal/webhooks/webhooks_test.go`.**
   - Test `ValidateTargetURL` rejects `http://`, `https://localhost/hook`, `https://127.0.0.1/hook`, `https://10.0.0.1/hook`, `https://169.254.169.254/latest`, `https://[::1]/hook`, and accepts `https://hooks.example.com/ubyhost`.
   - Test `ValidatePayload` rejects nested `passport_number`, `guest_email`, `password` and accepts `{"reservation_id": 42, "state": "sent"}`.
   - Test `SignPayload` + `VerifySignature` (valid, tampered body, wrong secret, expired timestamp > 5m).
   - Test `NextRetryDelay` progression and 4h cap.
   - Test `Deliver` against `httptest.Server` verifying all 5 headers and valid `VerifySignature` on the received body.
   - Run §6 commands and commit: `2110 step 1`.

## 5. Do not touch

- No Python edits, no migrations, no existing Go files, no new `UBYHOST_*` env vars.

## 6. Commands

```bash
cd go && gofmt -l internal/webhooks/ && go vet ./internal/webhooks/... && go test -count=1 ./internal/webhooks/... 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -15
```

## 7. Acceptance criteria

- [ ] `ValidateTargetURL` blocks non-HTTPS and private/loopback/link-local SSRF targets.
- [ ] `ValidatePayload` blocks guest PII and credential keys recursively.
- [ ] `SignPayload` / `VerifySignature` use constant-time `hmac.Equal` with replay skew check.
- [ ] All §6 commands pass with 0 errors.

## 8. Stop and ask

- Any test fails twice after one fix attempt.
- Reached 20 tool calls or ~40k tokens.

## 9. Report

Write `docs/tasks/2110-report.md` (<= 400 tokens), set `Status: review`, and commit (`2110 report`).
