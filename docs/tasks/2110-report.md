# 2110 report: signed outbound webhooks engine

Status: review

## Files changed

- `go/internal/webhooks/webhooks.go` (new): `EventPayload`, `ValidateTargetURL`, `ValidatePayload`, `SignPayload`, `VerifySignature`, `NextRetryDelay`, `Deliver`. Stdlib only.
- `go/internal/webhooks/webhooks_test.go` (new): SSRF URL cases, PII key cases, HMAC sign/verify (valid, tampered, wrong secret, expired), backoff progression and 4h cap, `Deliver` headers and signature against `httptest.Server`, non-2xx error.
- `docs/tasks/2110-signed-outbound-webhooks.md`: Status set to `review`.
- `docs/tasks/2110-report.md` (this file).

## Section 6 results

- `gofmt -l internal/webhooks/`: no output (clean). `gofmt -w` was run once on the package before the check.
- `go vet ./internal/webhooks/...`: no output (clean).
- `go test -count=1 ./internal/webhooks/...`: `ok ... go/internal/webhooks 0.010s`
- `python3 scripts/context_lint.py`: `context lint: OK`. WARN lines about open briefs and status.md staleness were already present and are unrelated to this change.

## Section 7

- [x] `ValidateTargetURL` blocks non-HTTPS and private, loopback, and link-local targets.
- [x] `ValidatePayload` blocks guest PII and credential keys recursively.
- [x] `SignPayload` / `VerifySignature` use `hmac.Equal` with a replay skew check.
- [x] All §6 commands pass with 0 errors.

## Deviations

- The executor doc asks for a PR at the end. Not done, per the owner's instruction: no push, no PR.
- `Deliver` validates the payload and secret but does not call `ValidateTargetURL`, as the brief specifies. Callers must validate the URL.

## Questions

- None.

## Owner steps left

- Review the commits on `cursor/phase3-ai-discovery-and-webhooks-6ff9`, then push and open the PR when ready.
