# PR 1463 round 2 — slice 5 (R09/R10) labels

Base: origin/cursor/ubyhost-ultra-autopilot 84c734ad1 (Round 2 slices 1–4)
Files changed:
- go/internal/web/pmsweb/channels_hub.go
- go/internal/web/pmsweb/channels_pills_test.go
- go/internal/web/pmsweb/admin_health.go
- go/internal/web/pmsweb/admin_counters_pg_test.go
- go/internal/web/pmsweb/admin_pms_i18n.json
- go/internal/web/pmsweb/templates/admin_pms.tmpl

## Invariants restored
- R09a: reviews pill comes from pms_review.replied_at (reply_state='replied', 30 d window), gated on an enabled chat channel. Pending map never reads Working; paused and verifying map show their own states.
- R09b: former "OAuth errors" counter (every pms_property_map.status='error') relabelled "Reconnect pending" (en/cs). Key renamed admin.pms.col.ota_oauth → admin.pms.col.reconnect_pending.
- R10: "Escalations (7d)" counts inbox_message rows with sender='leon' and leon_kind in (ask_host, emergency, refuse, about_me, unclear). New "Agent exceptions (7d)" counter shows the agent_exception count separately.

## Deviations from the brief
- R10 filter: the write path (`autodraft.go` → `InsertEscalation`) also writes about_me and unclear, so they are included. The state='draft' filter was dropped because escalation rows are never sendable and the window is on created_at.
- R09a: the reviews pill keeps the chat-enabled gate, so the existing "channel disabled → waiting" expectation still holds.
- R09a: connection error now maps the reviews pill to the reconnect state (was waiting).
- The brief's pms_review migration name (00043_pms_pr1453_review_fixes.sql) does not exist. Columns were verified in 00035/00036.
- The brief's hub screenshot target: /channels rows show aggregate status only, not pills. Pills render on the apartment channels page.

## Commands (go/)
- gofmt -l internal/web/pmsweb: empty
- go vet ./internal/web/pmsweb/... ./internal/web/reviews/...: exit 0
- go test ./internal/web/pmsweb/... -count=1: ok (PG tests SKIP: no UBYHOST_TEST_DATABASE_URL)
- go test ./internal/web/reviews/... -count=1: ok
- go test ./cmd/ubyhost-web/... -count=1: ok
- python3 scripts/migration_guard.py origin/main: OK
- python3 scripts/context_lint.py: OK

## Unverified
- PG tests: TestPGAdminHealthSourceLoadsLeonAndOTACountersPG (extended with an escalation and an answer row) and the other admin PG tests skipped. No Postgres here.
- Browser gate and 390/768/1280 screenshots: not produced in this session.

## Residual risks
- Escalation rows with empty body and leon_kind='answer' are not counted.
- No test asserts the rendered "Reconnect pending" label.

Status: review
