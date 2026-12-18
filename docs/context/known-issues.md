# Known issues

**HR**: owner decides.

**Sources:** [map](known-issue-sources.md).

| ID | Sev/status | Where | Issue | Src |
|---|---|---|---|---|
| K-DOM01 | Pending | App URLs | CI + phone check | owner |
| K-F01 | Closed | go/internal/ubyport/backoff.go | Fixed in Go: `http4xx` backed off 10/30/60 min, capped 24/day | P A28-29 |
| K-F03 | Med accepted | go/internal/ical/syncfeed.go | Lone vanished future booking stays "suspect" for host review (never auto-cancel; owner 2026-12-18) | P A19 |
| K-F04 | Med mitigated | go/internal/ical/doublebooking.go | Duplicate URL blocked (`feedAlreadyAdded`); overlapping stays across feeds alert host (1172) | P A22 |
| K-F05 | Closed | go/internal/ical/syncfeed.go | Fixed: `ON CONFLICT (apartment_id, uid) DO NOTHING` + reload on concurrent syncs | P A23 |
| K-F06 | Low open | go/internal/countries/countries.json | Kosovo is `XXK`; validation still reads static JSON rather than live police `codelist` | P A27 |
| K-F11 | Closed | go/internal/ubyport/collect.go | Fixed (1070): per-guest `CollectSendable` + deadline-6h cap files complete co-guests | F |
| K-F12 | Med accepted | reporting.py | ID check dropped (PR #331); host verifies documents | F |
| K-F13 | Med open | production | 112 = accepted late; never resend. `reconcile_accepted_codes.py` dry run, then `--apply`. | F |
| K-F14 | Closed | go/internal/ubyport/schedule.go | Fixed: `ScheduledSendAt` clamps send time at `ReportingDeadline - 6h` | AR-06 |
| K-F15 | Closed | go/internal/ical/syncfeed.go | Fixed: vanished bookings call `expireOnCancel` (clears token, locks link, fails queued mail) | AR-27 |
| K-F16 | Closed | go/internal/ical/syncfeed.go | Fixed: date move, window fit, and `moved_after_report` alert commit atomically via `RaiseAlertTx` | AR-38 |
| K-F18 | High decision HR | reporting.py:859 signature_dates_stale | Stale signed dates: safety net or re-signing (T48–T50)? | P Q6 |
| K-L01 | High decision | retention.py:218,237 | Deletion 30+30 days; Terms s19 export wording: lawyer needed | P Q9, G G-D11 |
| K-L02 | High decision | retention.py ~306 | Termination deletes legal_acceptance rows; G-D7 says keep 3 yrs | F BE-10 |
| K-L03 | High decision | retention.py, housebook.py expired_guest_ids | Retention anchor: per guest vs 6 y from last entry | G G-D4 |
| K-L04 | High decision | reporting.py guest_signature_issue | Foreigners under 15 may be exempt; signature forced | C |
| K-L05 | High decision | passport_photos.py | Legal basis: ID image copies, drawn signatures | C P0 2-3 |
| K-L06 | High decision | deadlines.py add_working_days | §100(c) inclusive working-day reading needs counsel | F D3 |
| K-L07 | Med decision | privacy_policy_i18n.py §8 | Logging section describes old logging | G OPS-3 |
| K-L08 | Med decision | cookie and banner copy | Cloudflare cookie names unverified; no-banner wording unapproved | G MK-2/3 |
| K-L09 | Med decision | UbyHost_workplan/compliance/00_README.md | DSR/incident retention; Terms §17.2 liability floor | compliance |
| K-L10 | Med decision | stay_fee.py | 60-night boundary; GDPR Art. 9 for disability exemptions | X |
| K-P01 | High decision | access.py, auth.py (#280) | Admin preview unmasked, reason optional; align DPIA/DPA text | AR |
| K-P02 | High open | docs/vendors/README.md, ROPA | Support-mailbox provider: no subprocessor row, no DPA | G LD-4 |
| K-P03 | High open | backup-gdrive.sh | Drive backups need Workspace DPA or removal; DPA §11 lists Render | G OPS-2 |
| K-P04 | Med open | db.py guests | Names, birth date, address in plaintext at rest | F W2.2 |
| K-P05 | Med open | db.py | Dead plaintext doc_number/visa_number columns remain | G BE-11 |
| K-P07 | Med open | docs/vendors/README.md | Vendor DPA evidence is only a README | G LD-9 |
| K-P08 | Med decision | posthog_sync.py | Account deletion leaves the PostHog person; manual for now | 0039 |
| K-S01 | Med open | .cursor/mcp.json | Agents held a production Cloudflare MCP (removed by 0001) | AR-41 |
| K-S02 | Med open | server egress | SSRF DNS-rebinding residual; needs egress deny rules | S UH-11 |
| K-S03 | Med accepted | routes/guest.py | One link + PIN reveals dates of overlapping stays | S UH-21 |
| K-S04 | Med unverified | routes/guest.py claim routes | Claim routes skip the reach-back bound (id oracle) | R #106 |
| K-S05 | Med unverified | admin console | Admin console shows working guest claim links | F W2.4 |
| K-S10 | High decision | server .env | Owner: confirm UBYHOST_SECRET_KEY rotated after history leak | AR-01 |
| K-S11 | Med owner step | server .env | Run pg-app-role.sh, then set ubyhost_app in the DSN; remove row when done | 1206 |
| K-S12 | Low accepted | routes/admin.py update_entity | Bank edit allowed on a stale session | owner 11-13 |
| K-S13 | Low accepted | payments.py, paylink_routes.go | Pay link live after expiry/paid | owner 11-13 |
| K-S14 | Med owner | Caddyfile.cloudflare | Any Cloudflare account reaches origin | 1208 zone AOP; owner sets enforce |
| K-S15 | Med owner | GitHub environments | Confirm `production` deploys only from `main` | #966 |
| K-I08 | Low open | stay_fee.py _day_liability | "Charge" files a minor with a blank reason | P A08 |
| K-I09 | Med unverified | invoices.py:validate_for_issue | Buyer address unchecked; verify VAT invoice requirements | UI §3 |
| K-U01 | High decision | product.html:49,113, landing.html:72,189 | CTAs dead-end at /login while sign-up is off | UX UX-9 |
| K-U02 | Med unverified | routes/guest.py PIN gate | A wrong PIN loses the #c= claim secret | UX M-3 |
| K-U03 | Med open | signature.js:515, settings.html:250 | Back skips validation; iOS recovery-code field numeric-only | UX M-5, M-1 |
| K-U04 | Med unverified | mail_notify.py, signature.js, reservations | UX majors M-4 to M-9 | UX |
| K-U05 | Med unverified | test_guest_browser_e2e.py | Local browser pass; CI pending | X |
| K-U07 | Low decision | entities.html | Visible Delete/explanation; guard kept; CI | UI §4 |
| K-U11 | Med open | host.css | Geometry checked locally; CI/staging pending | 0040 |
| K-U12 | Med open | reservations.html, dashboard.html | 1280px overflow; mobile menu closes | 0041 |
| K-U13 | Med review | browser tests | CI import 0042; UI fails | 0042 |
| K-U14 | Med open | needs_you.py, dashboard.html | "What needs you" lists Police overdue/not sent for properties with no UbyPort login (contradicts 1171) → 17 lines on unfinished setups | 2000 |
| K-O01 | High open | server crontab | Backup and off-site crons are not in the repo; verify on server | AR-04 |
| K-O02 | Med open | docker-compose.yml:14 | Floating image tag; check rollback on real deploy | AR-03 |
| K-O03 | Med open | reporting.py:702 dashboard_rows | N+1 queries and double decrypts | P A50-51 |
| K-O04 | Low open | requirements.txt, Caddyfile | dev deps use >=; no HSTS includeSubDomains | P A59, A61 |
| K-O05 | Med open | db.py periodic scans | Scans cover all stays ever; cost grows with retention | AR-43 |
| K-O06 | Closed | Python retired (#1428) | `App/requirements.lock` deleted with Python | #966 |
| K-W01 | Med decision | GitHub repo | ~30 stale PRs; owner task 0001 step 12 APPLY=1; keep #278 #279 | 0001 |
| K-ML02 | Closed | Python retired (#1428) | `App/app/host_i18n.py` deleted with Python | magic-link HANDOFF |
| K-ML03 | Low open | UbyHost_workplan/compliance/01, 03 | Compliance docs partly updated; lawyer review due | task 0005 |
| K-ML04 | Low open | login limit | Address 3/15 min budget exhaustible; account-only limits leak accounts | 0006 |
| K-D02 | Low open | door_codes `_handle_moves` | Move replace: gateway retried every 15 min, uncapped; guest keeps old PIN | 0037 |
| K-D03 | Med decision | door_codes `_handle_moves` | Move permission/reauth/config/disabled: no retry once access fixed (0037) | 0037 |
| K-D04 | Closed | go/internal/doorcodes/issue.go | Fixed in Go: `periodHeldByOther` checked in `createRandom` and `FindCodeByName` | 0069 |
| K-U15 | Med review | Host forms/navigation | Owner review (0084) | [plan](../plans/host-ux-combined-staging.md) |
| K-T01 | Closed | Python retired (#1428) | Python `App/tests/` suite deleted | 0080 |
| K-U16 | Review | Host UI | #389 polish; CI pending | 0102 |
| K-PG04 | Closed | go/internal/ops/reencrypt.go | Fixed in Go: `ubyhost-web reencrypt-data-key` rotates all PG `*_enc` columns, webhook secrets, queued outbox payloads and passport photos | 2167 |
| K-U17 | Low open | Property page | #sec-messages deep link lands on calendars after late layout shifts; re-scroll. | 0995 |


Entries added after 2026-10-30, and every subsequent one, are in
[known-issues-recent](known-issues-recent.md) — grep both files for an ID.
