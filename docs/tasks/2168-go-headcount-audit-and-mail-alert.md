# 2168: Emit headcount lowered/restored audit rows (K-GO-HCAUDIT) and alert immediately on missing-stay mail (K-GO-MAILMISS)

Status: review
Depends on: none | Base commit: 88bb5cba2 | Branch: task/2168-go-headcount-audit-and-mail-alert
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens | Tier: B

## 1. Objective

Close the two remaining Go parity follow-ups in `docs/context/known-issues-recent.md`: write zero-PII `reservation_headcount_lowered` / `reservation_headcount_restored` audit rows when a lead guest changes headcount (`K-GO-HCAUDIT`), and fail/alert immediately on attempt 1 when an `email_outbox` row references a stay details marker with no stay ID (`K-GO-MAILMISS`).

## 2. Context

Hard rules (`AGENTS.md`): 2 privacy first (zero guest PII in `audit.detail` or `alert`); 4 no new dependencies; 5 parameterised PostgreSQL (`$n`); 8 never push to `main`.

Verified anchors on `main`:
- `go/internal/web/guest/party.go:378-397`: `changeByLead` commits the `reservation` update and returns `codeLowered` (`"lowered"`) or `codeRestored` (`"restored"`).
- `go/internal/web/guest/party.go:610-618`: `leadCountHandler` calls `code, err := d.changeByLead(r.Context(), resID, count, shown)` and when `code == codeLowered || code == codeRestored`, calls `d.afterLeadChange(r.Context(), stay.apartmentID, resID)`.
- `go/internal/web/guest/form_save.go:626-643`: `auditHeadcountCount` inserts into `audit (at, actor, action, detail, owner_user_id)` with `actor = "guest"` and `detail = "id=%d from=%s to=%d source=..."` (zero PII).
- `go/internal/mail/outbox_markers.go:234-236`:
  `if !ok { return "", fmt.Errorf("%w: outbox payload has a %s with no stay", ErrDecryption, strings.Trim(marker, "{}")) }`
- `go/internal/mail/outbox_drain.go:185-190`:
  `attempts := r.Attempts + 1`
  `terminal := attempts >= obMaxAttempts`
  Currently retries missing-stay errors 8 times before setting `state = 'failed'` and raising `mail_failed`.

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/web/guest/party.go` | edit | Write zero-PII `reservation_headcount_lowered` / `reservation_headcount_restored` audit row after `changeByLead` commits |
| `go/internal/web/guest/party_lead_hooks_test.go` | edit | Assert `reservation_headcount_lowered` and `reservation_headcount_restored` audit rows (actor, detail, owner_user_id, zero PII) |
| `go/internal/mail/outbox_markers.go` | edit | Wrap missing-stay error with sentinel `errPermanentMailPayload` (still wrapping `ErrDecryption`) |
| `go/internal/mail/outbox_drain.go` | edit | Treat `errors.Is(sendErr, errPermanentMailPayload)` as `terminal = true` on attempt 1 so `state = 'failed'` and `mail_failed` alert fire immediately |
| `go/internal/mail/outbox_drain_test.go` | edit | Add test verifying missing-stay outbox row fails and raises `mail_failed` on attempt 1 (not attempt 8) |
| `docs/context/known-issues-recent.md` | edit | Mark `K-GO-HCAUDIT` and `K-GO-MAILMISS` closed |
| `docs/tasks/2168-report.md` | create | Report (§9) |

No other file may change.

## 4. Steps

1. Read `go/internal/web/guest/party.go` (lines 310–400 and 595–625) and `go/internal/web/guest/party_lead_hooks_test.go`.
2. In `go/internal/web/guest/party.go`:
   - Have `changeByLead` return `(code string, oldCount int, err error)` (or add a small helper writing the audit row right after `tx.Commit()` while `current` and `count` and `owner_user_id` are known — look up `owner_user_id` from `apartment` via `stay.apartmentID` or inside the stay query).
   - On `codeLowered`, insert `audit (at, actor, action, detail, owner_user_id)` with `actor = "guest"`, `action = "reservation_headcount_lowered"`, `detail = fmt.Sprintf("id=%d from=%d to=%d", resID, current, count)`.
   - On `codeRestored`, insert with `action = "reservation_headcount_restored"`, same zero-PII detail format.
   - Log and do not fail the guest HTTP response if the audit write fails (matching `confirm_registration.go:76`).
3. Update `go/internal/web/guest/party_lead_hooks_test.go` to assert both `reservation_headcount_lowered` and `reservation_headcount_restored` rows exist with `actor = 'guest'`, expected `detail`, and `owner_user_id`.
4. Read `go/internal/mail/outbox_markers.go` (lines 225–255), `go/internal/mail/outbox_drain.go` (lines 170–225), and `go/internal/mail/outbox_drain_test.go` (lines 85–130).
5. In `go/internal/mail/outbox_markers.go`, define `var errPermanentMailPayload = errors.New("permanent outbox payload error")` and in `withDetails` when `!ok`, return `fmt.Errorf("%w: %w: outbox payload has a %s with no stay", errPermanentMailPayload, ErrDecryption, strings.Trim(marker, "{}"))` (preserves `errors.Is(err, ErrDecryption)` for any existing callers/tests).
6. In `go/internal/mail/outbox_drain.go`, change `terminal := attempts >= obMaxAttempts` to `terminal := attempts >= obMaxAttempts || errors.Is(sendErr, errPermanentMailPayload)`.
7. Add a test in `go/internal/mail/outbox_drain_test.go` queuing a row with `{{guest_details}}` and no `guest_details_reservation_id` at `attempts = 0`; assert `Drain` marks it `state = 'failed'`, `attempts = 1`, and raises `mail_failed:<id>` immediately on the first drain.
8. Mark `K-GO-HCAUDIT` and `K-GO-MAILMISS` closed in `docs/context/known-issues-recent.md`.
9. Run §6 commands, write `docs/tasks/2168-report.md`, set `Status: review`, commit, and open a draft PR.

## 5. Do not touch

`migrations_pg/`, `static/`, templates, `go/internal/ubyport/`, or `deploy/`. Do not change retry backoff (`obMaxAttempts = 8`) for transient SES/network errors.

## 6. Commands

- `cd go && test -z "$(gofmt -l .)"` — prints nothing
- `cd go && go vet ./internal/web/guest ./internal/mail 2>&1 | tail -30` — exit 0
- `cd go && go test ./internal/web/guest -run 'TestLeadLowered|TestAuditCritical1' -count=1 2>&1 | tail -30` — PASS
- `cd go && go test ./internal/mail -count=1 2>&1 | tail -30` — PASS
- `python3 scripts/context_lint.py 2>&1 | tail -30` — `context lint: OK`

## 7. Acceptance

- [ ] Lowering headcount writes `reservation_headcount_lowered` audit row with zero PII and right `owner_user_id`.
- [ ] Restoring headcount writes `reservation_headcount_restored` audit row with zero PII and right `owner_user_id`.
- [ ] An `email_outbox` row with `{{guest_details}}` or `{{receipt_details}}` and no stay ID fails (`state = 'failed'`, `attempts = 1`) and raises `mail_failed:<id>` on the first drain.
- [ ] Transient mail errors still retry up to `obMaxAttempts = 8`.
- [ ] All §6 commands pass.

## 8. Stop and ask

Stop and write the report if: any excerpt is not found; a test fails twice; you reach 25 tool calls or ~50k tokens; a new dependency seems needed; a file outside §3 needs changing; §5 would be touched; or a step is unclear.

## 9. Report

Write `docs/tasks/2168-report.md` (<= 600 tokens) and set `Status: review`: (1) `git diff --stat`, (2) each §6 command + last 5 output lines, (3) §7 ticked, (4) deviations, (5) questions, (6) owner steps left.

## Risk list (for the reviewer)

- `go/internal/web/guest/party.go` (audit action names, zero PII, non-fatal error handling)
- `go/internal/mail/outbox_drain.go` & `outbox_markers.go` (permanent error only for missing stay, `ErrDecryption` compatibility preserved)

## Owner steps

1. Review PR and merge via `scripts/merge-pr-on-green.sh`.
