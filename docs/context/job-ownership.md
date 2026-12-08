# Worker job intervals

These intervals apply to every scheduled kind in production. **Production:** Go
enqueues and executes every kind (`UBYHOST_SCHEDULER=go`; lists in
`ENVIRONMENT.md`). Handlers live in `go/cmd/ubyhost-web/register_job_*.go`.
The unified `jobs.Run` poller also claims on-demand kinds registered with
`registerAlwaysJob` — today `workspace_export` (five-minute poll; not listed in
`UBYHOST_GO_JOB_KINDS`). The Operations page calls a job late when its last
success is older than twice its interval.

| Job | Every | Why |
|---|---|---|
| `ical` | `ICAL_POLL_MINUTES` | Calendar feeds change slowly; the poll rate is set in config. |
| `submit` | `SUBMIT_SWEEP_MINUTES` | UbyPort submission sweep; set in config. |
| `deadlines` | 30 min | The police deadline watch; alerts are due within hours, not minutes. |
| `mail` | 5 min | Drains the mail queue. |
| `meta_capi` | 10 min | Conversion events; no user waits on them. |
| `posthog` | 15 min | Analytics sync; no user waits on it. |
| `door_codes` | 5 min | Reconciles door PINs with the lock gateway. A 5-minute lag is acceptable; the gateway is slow and rate-limited. |
| `push` | 1 min | Drains `push_outbox`, the queue of alerts due now. It must stay at one minute so alerts arrive promptly. |
| `guide_import` | 60 min | Drains queued `guide_import` rows (Booking, Airbnb, and public-page URL). Fetches via Apify, then merges draft guide cards. Handler: `go/internal/guideimport`. |
| `photo_sweep` | 12 h | Cleans up passport photos on a schedule. |
| `retention` | daily | Retention deletions run once a day. |
| `stay_fee_mail`, `billing_snapshot` | daily | Billing jobs run once a day. |
| `stripe_sweep` | daily | Payment expiry and webhook dedupe; skipped (no schedule) when `UBYHOST_PAYMENTS_RETIRED=1`. `billing_snapshot` keeps running. |
| `workspace_export` | 5 min | Host workspace ZIP after deletion is scheduled (`registerAlwaysJob`); polls the job queue without a scheduler trigger. |

Change a value here and in `go/internal/scheduler` together (`scheduler.go`
triggers and `job_intervals()` in `go/internal/web/customers/ops.go` /
`go/internal/web/auth/opspage/data.go`). `go/internal/scheduler/parity_test.go`
locks the schedule against `testdata/python_schedule.json`.