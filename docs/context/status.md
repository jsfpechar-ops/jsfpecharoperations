# Status

Updated: 2026-11-30.

## Go cutover (11-25)
- PR #1319: 2040–2085 done, `parity_gate.sh` PASS. Owner: merge #1319, deploy (autopurge off week 1).

## Production
- Magic-link 1–2 done; `/healthz` 1.1.0; Postgres + Billing ON (`COMPOSE_PROFILES=walg,monitoring,go`); SQLite rollback: pg-cutover.
- Payments retired (`UBYHOST_PAYMENTS_RETIRED`); Stripe off; code/data kept.
- Go jobs: billing_snapshot, ical, push, submit, posthog, meta_capi, deadlines. Python: mail, door_codes.
- AI: `havel,leon,guide_import` (`guide_translate` off); Go AI Gateway + Havel Copilot (`00030`) done. Backups: daily pg_dump + WAL-G 7-day PITR.

## Next
- Email design & i18n (Go): `user_account.lang` (00029, default `cs`), `RenderShell`, property-first guest headers, `cs`/`en`/`vi` host/billing mails done.
- TTLock (Go): 30d + DST sweep, `door_code_buffer_hours` (00025); owner: add `door_codes` to `UBYHOST_GO_JOB_KINDS`.
- Stay journey 5-step ([2097](../tasks/2097-go-stay-journey-5step-ses-and-manual-paths.md)), check-in auto-filing ([plan](../plans/checkin-anchored-auto-filing.md), 2091–2096), Comfy UX ([plan](../plans/host-ux-comfy-refresh.md), #1335) done.
- 2001: invoice Wolt-simple ([brief](../tasks/2001-invoice-wolt-simple.md)); 2000: no police nags without UbyPort login.
- PDF & stay-fee/invoice next-level ([plan](../plans/pdf-and-stay-fee-next-level.md)): briefs 2098–2103 ready (post-#1319).
- Go parity: **GATE: PASS** (#1319, 2040–2085); 2011–2018 (#1252).
- Go queue ([plan](../plans/go-cutover-executor-queue.md)): **1793**, **0852**; **1730**/**1770** wait on sidecars. [Autopilot](../plans/autopilot-agentic.md): A2 done (2029); A6 waits on Python retirement.
- Guest isolation ([plan](../plans/guest-form-isolation.md)): 1834-1839 (#1070); drafts #1072-1073; 1835 (#1071); owner 1837 Q4-5.
- Entry code + guide (Go): [plan](../plans/entry-code-external-guide.md); runnable 2032, 2035, 1668, 1664. CI 1413-1415, README 1416.
- Go move ([remaining](../plans/go-full-move-remaining.md), [SQLite](../plans/sqlite-retirement.md)): #1010 merged; #1021 open; W1, W1b, W6-W8 Go. [go-sqlite-final]: 1474-1480, 1700-1790 (#1081); done 1702e1-3, next 1703, 1705.
- Go photo volume: `/data` + x/image; 1640-1641, 1447, 1603, 1650-1652; 1597 waits on claim. 1630: drop `guest_details_host`. Door codes 0037-0038 staging; TTLock 0008-0016 after lawyer.
- File-retention: decided. Login wording: 1762-1764 (blocked on 1704).

## Blocked: needs owner, lawyer or council
- Lawyer: legal texts (0005, K-L). Stale signed dates (K-F18). Filing K-F03, K-F07: AI-reviewed 11-15, not lawyer items (see go-sqlite-final §7); secrets K-S10.
- Owner: `uk` in `UBYHOST_GUEST_LANGS`; phone/passkey deploy; crawler Terms §11.

## Owner done
- SES, Turnstile, monitoring, staging, backup drill, 0001 done.
