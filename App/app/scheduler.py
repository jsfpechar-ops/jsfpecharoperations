"""Background jobs: calendar polling, automatic submission, deadline watch."""
from __future__ import annotations

import fcntl
import functools
from datetime import datetime, timedelta, timezone
import logging
import os
import threading
import time

import requests
from apscheduler.schedulers.background import BackgroundScheduler

from . import (
    alerts,
    billing_analytics,
    claim,
    booking_checkout,
    config,
    db,
    door_codes,
    fee_update,
    guest_draft,
    guest_guide_import,
    guest_guide_merge,
    guide_photos,
    host_i18n,
    icalsync,
    jobqueue,
    lifecycle_mail,
    mail,
    meta_capi,
    posthog_sync,
    passport_photos,
    push,
    reporting,
    retention,
    signup,
    stay_fee,
    stay_fee_auto,
)

log = logging.getLogger("ubyhost.scheduler")
_scheduler = None
_lock_handle = None

# Losing the deadline watch or the submission sweep loses compliance
# monitoring, so those two failures are critical; the rest are warnings.
_JOB_LEVELS = {
    "ical": "warning",
    "submit": "critical",
    "deadlines": "critical",
    "mail": "warning",
    "photo_sweep": "warning",
    "retention": "warning",
    "meta_capi": "warning",
    "door_codes": "warning",
    "push": "warning",
    "stay_fee_mail": "warning",
    "guide_import": "warning",
    "posthog": "warning",
    "billing": "warning",
    "billing_snapshot": "warning",
    "stripe_sweep": "warning",
    "job_queue": "warning",
}


def _job_failed(job_id: str) -> None:
    """Tell the host a background job died instead of only logging it."""
    lang = host_i18n.DEFAULT_LANGUAGE
    alerts.raise_alert(
        _JOB_LEVELS[job_id],
        "job_failed",
        host_i18n.translate(
            lang,
            "notification.job_failed.title",
            job=host_i18n.translate(lang, f"notification.job_name.{job_id}"),
        ),
        host_i18n.translate(lang, "notification.job_failed.detail"),
        dedupe_key=f"job_failed:{job_id}",
    )


def job_intervals() -> dict:
    """Minutes between two runs of each job, as ``start`` schedules them.

    The admin Operations page reads this to call a job late when its last
    success is older than twice the interval. ``retention`` is a daily cron.
    """
    intervals = {
        "ical": config.ICAL_POLL_MINUTES,
        "submit": config.SUBMIT_SWEEP_MINUTES,
        "deadlines": 30,
        "mail": 5,
        "photo_sweep": 12 * 60,
        "meta_capi": 10,
        "retention": 24 * 60,
        "door_codes": 5,
        "posthog": 15,
        "push": 1,
        "guide_import": 60,
        "stay_fee_mail": 24 * 60,
        "stripe_sweep": 24 * 60,
        "billing_snapshot": 24 * 60,
    }
    if config.PAYMENTS_HIDDEN or config.PAYMENTS_RETIRED:
        intervals.pop("stripe_sweep", None)
    return intervals


JOB_LAST_OK_PREFIX = "job_last_ok:"

# A job that runs more often than this records its last success at most once
# per window. Writing every run turned the settings table into a hot table
# (about 2,200 updates a day, 0990). The Operations page adds the same window
# to its late threshold, see ``late_after_minutes``.
LAST_OK_WRITE_MINUTES = 15


def late_after_minutes(interval_minutes: int) -> int:
    """Age in minutes after which a job's last success counts as late."""
    slack = LAST_OK_WRITE_MINUTES if interval_minutes < LAST_OK_WRITE_MINUTES else 0
    return 2 * interval_minutes + slack


def _last_ok_is_fresh(job_id: str, key: str) -> bool:
    """True when the stored success is younger than the write window."""
    minutes = job_intervals().get(job_id)
    if minutes is None or minutes >= LAST_OK_WRITE_MINUTES:
        return False
    stored = db.get_setting(key)
    if not stored:
        return False
    try:
        parsed = datetime.fromisoformat(stored)
    except ValueError:
        return False
    if parsed.tzinfo is None:
        parsed = parsed.replace(tzinfo=timezone.utc)
    age = (datetime.now(timezone.utc) - parsed).total_seconds()
    return 0 <= age < LAST_OK_WRITE_MINUTES * 60


def _job_ok(job_id: str) -> None:
    alerts.resolve(f"job_failed:{job_id}")
    # Nothing else records a successful run, and a scheduler that silently
    # stopped looks exactly like one with nothing to do (WP10).
    key = f"{JOB_LAST_OK_PREFIX}{job_id}"
    try:
        if _last_ok_is_fresh(job_id, key):
            return
        db.set_setting(key, db.utcnow())
    except Exception:
        log.warning("could not record the last success of job %s", job_id, exc_info=True)


def _log_run(job_id: str, started: float, ok: bool, items: dict | None = None) -> None:
    """One line per job run with its duration and item counts (WP13).

    ``tools/perf_report.py`` reads these: ``job=<id> ok=<0|1> ms=<n>`` then
    ``key=<int>`` pairs. Only numbers, never names or URLs.
    """
    counts = " ".join(
        f"{key}={int(value)}"
        for key, value in (items or {}).items()
        if isinstance(value, (int, float)) and not isinstance(value, bool)
    )
    log.info(
        "job run job=%s ok=%d ms=%d%s",
        job_id,
        1 if ok else 0,
        int((time.perf_counter() - started) * 1000),
        f" {counts}" if counts else "",
    )


def _job_sync_calendars() -> None:
    started = time.perf_counter()
    try:
        totals = icalsync.sync_all()
        log.info("calendar sync: %s", totals)
    except Exception:
        log.exception("calendar sync failed")
        _job_failed("ical")
        _log_run("ical", started, False)
        return
    _job_ok("ical")
    _log_run("ical", started, True, totals)
    _ping(config.HEARTBEAT_ICAL_URL, "ical")


def _job_submit() -> None:
    started = time.perf_counter()
    try:
        summary = reporting.sweep()
        if summary["submitted"] or summary["failed"]:
            log.info("ubyport sweep: %s", summary)
    except Exception:
        log.exception("ubyport sweep failed")
        _job_failed("submit")
        _log_run("submit", started, False)
        return
    _job_ok("submit")
    _log_run("submit", started, True, summary)
    _heartbeat()


def _heartbeat() -> None:
    """Tell an external dead-man switch the submission sweep is alive."""
    _ping(config.HEARTBEAT_URL, "submit")


def _ping(url: str, job_id: str) -> None:
    """Ping one job's dead-man switch; a failed ping is logged, never raised."""
    if not url:
        return
    try:
        requests.get(url, timeout=5)
    except Exception:
        log.warning("heartbeat ping for %s failed", job_id, exc_info=True)


def _job_deadlines_go_only() -> None:
    """The deadlines job runs in Go only (1290); reaching Python is a misconfiguration.

    The deadline watch, the filing watchdog and the filing heartbeat are
    go/internal/calendar/deadlines_job.go. This stub raises the critical
    job_failed alert and sends no heartbeat, so the external monitor alerts on
    the missing ping as well.
    """
    started = time.perf_counter()
    log.error(
        "the deadlines job runs in Go only: put deadlines in both "
        "UBYHOST_JOB_QUEUE_KINDS and UBYHOST_GO_JOB_KINDS (PostgreSQL)"
    )
    _job_failed("deadlines")
    _log_run("deadlines", started, False)


def _job_mail() -> None:
    started = time.perf_counter()
    failed = False
    items: dict = {}
    mail_steps = (
        ("expire_holds", claim.expire_holds),
    )
    if not config.PAYMENTS_HIDDEN:
        mail_steps += (("expire_requests", booking_checkout.expire_requests),)
    for name, step in mail_steps + (
        ("drain", mail.drain),
        ("reminders", claim.sweep_reminders),
        ("fee_updates", fee_update.sweep_fee_updates),
        # Once a day and only with UBYHOST_LIFECYCLE_MAIL=1 (WP12).
        ("lifecycle", lifecycle_mail.run_daily),
        ("purge", mail.purge_old),
    ):
        try:
            result = step()
            if result:
                log.info("mail job %s: %s", name, result)
            if isinstance(result, dict):
                for key, value in result.items():
                    items[f"{name}_{key}"] = value
            elif isinstance(result, int) and not isinstance(result, bool):
                items[name] = result
        except Exception:
            log.exception("mail job step %s failed", name)
            failed = True
    if failed:
        _job_failed("mail")
    else:
        _job_ok("mail")
        _ping(config.HEARTBEAT_MAIL_URL, "mail")
    _log_run("mail", started, not failed, items)


def _job_photo_sweep() -> None:
    """Delete passport images the host never got round to verifying.

    Retention runs here too because it is the same question - what may we still
    hold - and this is the only job that runs on a long enough cycle to be a
    backstop for the Settings button.
    """
    started = time.perf_counter()
    try:
        removed = passport_photos.purge_stale()
        if removed:
            log.info("passport photo sweep deleted %s file(s)", removed)
        orphans = guide_photos.purge_orphans()
        if orphans:
            log.info("guide photo sweep deleted %s orphaned file(s)", orphans)
        blanked = reporting.purge_submission_payloads()
        if blanked:
            log.info("submission payload purge blanked %s envelope(s)", blanked)
        # WP20: unconfirmed sign-ups after 7 days, ad click IDs after the
        # Google Ads import window. Runs with sign-up off too, so switching
        # the feature off never leaves a click ID behind.
        # Brief 1082: the owner rule for unfinished guest forms (7 days after
        # the last change or the day after check-out). Runs with autopurge off too.
        drafts = guest_draft.purge()
        if drafts:
            log.info("guest draft purge deleted %s draft(s)", drafts)
        signup_counts = signup.purge()
        if any(signup_counts.values()):
            log.info("signup purge: %s", signup_counts)
    except Exception:
        log.exception("passport photo sweep failed")
        _job_failed("photo_sweep")
        _log_run("photo_sweep", started, False)
        return
    _job_ok("photo_sweep")
    _log_run("photo_sweep", started, True, {"photos": removed or 0, "payloads": blanked or 0})


def _job_meta_capi() -> None:
    """WP21: send queued Meta sign-up events. Does nothing while Meta is off."""
    started = time.perf_counter()
    try:
        summary = meta_capi.send_pending()
        if any(summary.values()):
            log.info("meta conversions: %s", summary)
    except Exception:
        log.exception("meta conversions job failed")
        _job_failed("meta_capi")
        _log_run("meta_capi", started, False)
        return
    _job_ok("meta_capi")
    # WP13: one run line per job, counts only.
    _log_run(
        "meta_capi", started, True,
        {key: value for key, value in summary.items()
         if isinstance(value, int) and not isinstance(value, bool)},
    )


def _job_posthog() -> None:
    """Send host funnel stages to PostHog. Does nothing while PostHog is off."""
    started = time.perf_counter()
    try:
        summary = posthog_sync.sync()
        if any(summary.values()):
            log.info("posthog sync: %s", summary)
    except Exception:
        log.exception("posthog sync job failed")
        _job_failed("posthog")
        _log_run("posthog", started, False)
        return
    _job_ok("posthog")
    _log_run(
        "posthog",
        started,
        True,
        {key: value for key, value in summary.items() if isinstance(value, int)},
    )


def _job_door_codes() -> None:
    started = time.perf_counter()
    try:
        summary = door_codes.reconcile()
        # All gateway operations stay in this one serial worker.
        from . import cleaning, cleaning_codes
        summary["cleaning_events"] = cleaning.reconcile(all_owners=True)
        summary["cleaning_codes"] = cleaning_codes.process_queue()
        if any(summary.values()):
            log.info("door codes: %s", summary)
    except Exception:
        log.exception("door codes job failed")
        _job_failed("door_codes")
        _log_run("door_codes", started, False)
        return
    _job_ok("door_codes")
    _log_run("door_codes", started, True, summary)


def _job_guide_import() -> None:
    """Brief 0347: run the queued Booking and Airbnb imports, one actor run each."""
    started = time.perf_counter()
    try:
        ran = guest_guide_import.process_queue()
        if ran:
            log.info("guide import: %s run(s)", ran)
        merged = guest_guide_merge.process_pending()
        if merged:
            log.info("guide import: %s merged", merged)
    except Exception:
        log.exception("guide import job failed")
        _job_failed("guide_import")
        _log_run("guide_import", started, False)
        return
    _job_ok("guide_import")
    _log_run("guide_import", started, True, {"runs": ran, "merged": merged})


def _job_push() -> None:
    """Brief 0225: send the urgent alerts that are due."""
    started = time.perf_counter()
    try:
        summary = push.drain()
        if summary:
            log.info("push: %s", summary)
    except Exception:
        log.exception("push job failed")
        _job_failed("push")
        _log_run("push", started, False)
        return
    _job_ok("push")
    _log_run("push", started, True, summary)


def _job_billing() -> None:
    """UbyHost's own billing, daily at 06:00 (0414, 0417): trials, periods, invoices, dunning."""
    from . import billing_jobs

    started = time.perf_counter()
    try:
        counts = billing_jobs.run()
    except Exception:
        log.exception("billing run failed")
        _job_failed("billing")
        _log_run("billing", started, False)
        return
    _job_ok("billing")
    _log_run("billing", started, True, counts)


def _job_billing_snapshot() -> None:
    """Refresh billing_month_snapshot for the current month (0444). Runs daily."""
    started = time.perf_counter()
    try:
        rows = billing_analytics.write_month_snapshot()
    except Exception:
        log.exception("billing snapshot failed")
        _job_failed("billing_snapshot")
        _log_run("billing_snapshot", started, False)
        return
    _job_ok("billing_snapshot")
    _log_run("billing_snapshot", started, True, {"rows": rows})


def _job_stripe_sweep() -> None:
    """Expire stale payment requests and prune webhook dedupe rows (0437)."""
    if config.PAYMENTS_RETIRED:
        log.info("job skipped: payments retired")
        return
    if config.PAYMENTS_HIDDEN:
        return
    import datetime

    from . import payment_request, stripe_connect

    started = time.perf_counter()
    today = datetime.date.today()
    try:
        expired = payment_request.expire_sweep(today)
        swept = stripe_connect.sweep_webhook_events(today)
    except Exception:
        log.exception("stripe sweep run failed")
        _job_failed("stripe_sweep")
        _log_run("stripe_sweep", started, False)
        return
    _job_ok("stripe_sweep")
    _log_run("stripe_sweep", started, True, {"expired": expired, "swept": swept})


def _job_stay_fee_mail() -> None:
    """Seal clean stay-fee periods and email the reports (0223). Runs daily at 07:00."""
    started = time.perf_counter()
    try:
        counts = stay_fee_auto.run()
        try:
            stay_fee.reconcile_all_no_pay_way()
        except Exception:
            log.exception("stay-fee no-pay-way sweep failed")
    except Exception:
        log.exception("stay-fee mail run failed")
        _job_failed("stay_fee_mail")
        _log_run("stay_fee_mail", started, False)
        return
    _job_ok("stay_fee_mail")
    _log_run("stay_fee_mail", started, True, counts)


def _job_retention() -> None:
    """Compute (and, once enabled, apply) the retention schedule.

    Dry-run by default: it audits the exact row set and deletes nothing until
    ``UBYHOST_RETENTION_AUTOPURGE=1`` (see ``retention.run``).
    """
    started = time.perf_counter()
    try:
        summary = retention.run()
        if any(summary["counts"].values()):
            log.info("retention run: %s", summary)
    except Exception:
        log.exception("retention run failed")
        _job_failed("retention")
        _log_run("retention", started, False)
        return
    _job_ok("retention")
    _log_run("retention", started, True, summary.get("counts") or {})


def _acquire_single_instance_lock() -> bool:
    """Hold an exclusive lock on DATA_DIR/scheduler.lock for this process's life.

    A second worker or a second container on the same volume would otherwise
    run its own sweep and file the same guests at the same time.
    """
    global _lock_handle
    handle = open(config.DATA_DIR / "scheduler.lock", "a+")
    try:
        fcntl.flock(handle, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except OSError:
        handle.close()
        return False
    _lock_handle = handle
    return True


JOB_KINDS = {
    "ical": _job_sync_calendars,
    "submit": _job_submit,
    "deadlines": _job_deadlines_go_only,
    "mail": _job_mail,
    "photo_sweep": _job_photo_sweep,
    "meta_capi": _job_meta_capi,
    "retention": _job_retention,
    "stay_fee_mail": _job_stay_fee_mail,
    "stripe_sweep": _job_stripe_sweep,
    "billing": _job_billing,
    "billing_snapshot": _job_billing_snapshot,
    "door_codes": _job_door_codes,
    "posthog": _job_posthog,
    "push": _job_push,
    "guide_import": _job_guide_import,
}
_stopping = threading.Event()
_last_purge = 0.0


def _queued(kind: str) -> bool:
    """True when this kind goes through the job table (PostgreSQL only)."""
    return config.DB_BACKEND == "postgresql" and kind in config.JOB_QUEUE_KINDS


def go_scheduler() -> bool:
    """True when UBYHOST_SCHEDULER says go (J7); go_enqueues() also checks it can be used.

    Same test as go/internal/scheduler Enabled: "go", case and spaces ignored.
    """
    return os.environ.get("UBYHOST_SCHEDULER", "").strip().lower() == "go"


def go_scheduler_problem() -> str:
    """Why UBYHOST_SCHEDULER=go cannot be used here, or "" when it can.

    go/internal/scheduler Setup refuses the same configurations, so both
    sides agree the switch is off and this worker keeps enqueuing. A kind off
    the queue runs here in-process, so a Go row for it would run it twice.
    """
    if config.DB_BACKEND != "postgresql":
        return "UBYHOST_SCHEDULER=go needs PostgreSQL"
    missing = set(JOB_KINDS) - config.JOB_QUEUE_KINDS
    if missing:
        return "UBYHOST_SCHEDULER=go needs every job in UBYHOST_JOB_QUEUE_KINDS; missing: " + ", ".join(sorted(missing))
    for name, value in (
        ("UBYHOST_ICAL_POLL_MINUTES", config.ICAL_POLL_MINUTES),
        ("UBYHOST_SUBMIT_SWEEP_MINUTES", config.SUBMIT_SWEEP_MINUTES),
    ):
        if value <= 0:
            return f"{name} must be a whole number of minutes above 0"
    return ""


def go_enqueues() -> bool:
    """True when the Go service enqueues every job and this worker none."""
    return go_scheduler() and not go_scheduler_problem()


# The daily jobs and their local times, as start() adds them
# (test_scheduler_go_switch checks the two agree).
CRON_TIMES = {
    "retention": (3, 30),
    "stay_fee_mail": (7, 0),
    "stripe_sweep": (4, 15),
    "billing": (6, 0),
    "billing_snapshot": (6, 15),
}
GO_WATCH_SECONDS = 60
# A daily job counts as missed this long after its local time (Go running).
GO_WATCH_CRON_GRACE_MINUTES = 15
# Go counts as enqueuing while it wrote any row this recently (push alone
# writes one a minute, mail and door_codes every 5 minutes).
GO_ALIVE_MINUTES = 6
# The card hosts see ("Background job 'job queue' failed"); the admin
# Operations page shows the message and detail below, with the first step.
GO_WATCH_ALERT = "job_failed:job_queue"
GO_WATCH_MESSAGE = "Go scheduler is not enqueuing"
# Rows this watch writes carry this payload, so "did Go write it" is read
# from the job table itself, never from this process's memory. Both
# consumers ignore the payload (Python passes the kind only, Go reads id,
# kind and attempts).
GO_WATCH_PAYLOAD = '{"enqueued_by": "python_watch"}'


def _utc_stamp(moment: datetime) -> str:
    return moment.astimezone(timezone.utc).replace(microsecond=0).isoformat()


def _go_due_since(kind: str, now: datetime, takeover: bool = False) -> str:
    """The stamp by which kind should have a row.

    Go running (takeover False): a kind is left out after twice its
    interval plus a minute, a daily job 15 minutes after its local time.
    Go not enqueuing (takeover True): this worker keeps the normal schedule,
    one interval (30 s of slack for the one-minute watch tick), a daily job
    at its local time.
    """
    if kind in CRON_TIMES:
        from zoneinfo import ZoneInfo

        hour, minute = CRON_TIMES[kind]
        grace = 0 if takeover else GO_WATCH_CRON_GRACE_MINUTES
        local = (now - timedelta(minutes=grace)).astimezone(ZoneInfo(config.TIMEZONE))
        due = local.replace(hour=hour, minute=minute, second=0, microsecond=0)
        if due > local:
            due -= timedelta(days=1)  # wall-clock arithmetic: the same local time a day earlier
        return _utc_stamp(due)
    minutes = job_intervals()[kind]
    if takeover:
        return _utc_stamp(now - timedelta(minutes=minutes) + timedelta(seconds=30))
    return _utc_stamp(now - timedelta(minutes=2 * minutes + 1))


def _watch_enqueue(kind: str) -> bool:
    """jobqueue.enqueue with the watch payload; True when a row was added."""
    now = db.utcnow()
    added = db.execute(
        "INSERT INTO job (kind, run_at, payload, created_at) VALUES (?, ?, ?, ?) "
        "ON CONFLICT (kind) WHERE done_at IS NULL AND dead_at IS NULL DO NOTHING",
        (kind, now, GO_WATCH_PAYLOAD, now),
    )
    return added == 1


def watch_go_scheduler(now: datetime | None = None) -> list:
    """With UBYHOST_SCHEDULER=go: enqueue what Go leaves out; the kinds enqueued.

    Everything is read from the job and alert tables, so a worker restart
    changes nothing. Go is "enqueuing" while it wrote any row (payload not
    GO_WATCH_PAYLOAD) in the last GO_ALIVE_MINUTES. Then a kind with no open
    row is enqueued here only when it was left out (Go restarted across its
    time, an insert failed). When Go is not enqueuing (down, crash-looping,
    set up wrong), this worker takes over every kind on its normal schedule
    until Go writes again. Either way it keeps the critical alert open; when
    Go is enqueuing and nothing was left out, it resolves the alert (also
    one left open by a process that has since restarted). One open row per
    kind, so this can never add a duplicate.
    """
    now = now or datetime.now(timezone.utc)
    rows = {
        row["kind"]: row
        for row in db.query(
            "SELECT kind, MAX(created_at) AS created, MAX(done_at) AS done, "
            "MAX(CASE WHEN payload <> ? THEN created_at END) AS go_created, "
            "SUM(CASE WHEN done_at IS NULL AND dead_at IS NULL THEN 1 ELSE 0 END) AS open_rows "
            "FROM job GROUP BY kind",
            (GO_WATCH_PAYLOAD,),
        )
    }
    go_last = max([(row["go_created"] or "") for row in rows.values()] or [""])
    takeover = go_last < _utc_stamp(now - timedelta(minutes=GO_ALIVE_MINUTES))
    added = []
    for kind in JOB_KINDS:
        row = rows.get(kind)
        if row and row["open_rows"]:
            continue
        created = (row["created"] if row else None) or ""
        last = created if takeover else max(created, (row["done"] if row else None) or "")
        if last >= _go_due_since(kind, now, takeover):
            continue
        if _watch_enqueue(kind):
            added.append(kind)
    if takeover or added:
        what = "any job" if takeover else ", ".join(added)
        log.error("the Go scheduler is not enqueuing %s; this worker enqueues it (UBYHOST_SCHEDULER=go)", what)
        alerts.raise_alert(
            "critical",
            "job_failed",
            f"{GO_WATCH_MESSAGE} {what}. First check that the ubyhost-go container is running "
            "(docker compose ps ubyhost-go on the server).",
            "The Python worker enqueues these jobs until the Go scheduler writes them again; "
            "jobs the Go service runs, filing included, wait for it.",
            dedupe_key=GO_WATCH_ALERT,
        )
    else:
        stale = alerts.open_alert(GO_WATCH_ALERT)
        if stale is not None and (stale["message"] or "").startswith(GO_WATCH_MESSAGE):
            alerts.resolve(GO_WATCH_ALERT)
            log.info("the Go scheduler enqueues every job again; alert resolved")
    return added


def _job_go_watch() -> None:
    """APScheduler wrapper for watch_go_scheduler. Never raises."""
    try:
        watch_go_scheduler()
    except Exception:
        log.exception("Go scheduler watch failed")


def _target(kind: str):
    """The callable APScheduler runs for kind: enqueue a row, or the job itself."""
    if _queued(kind):
        return functools.partial(jobqueue.enqueue, kind)
    return JOB_KINDS[kind]


def _job_queue() -> None:
    """Run due queued jobs and purge old rows hourly. Never raises."""
    global _last_purge
    try:
        jobqueue.drain(lambda kind: JOB_KINDS[kind](), _stopping)
        if time.monotonic() - _last_purge > 3600:
            jobqueue.purge()
            _last_purge = time.monotonic()
    except Exception:
        log.exception("job queue run failed")
        _job_failed("job_queue")


def start() -> bool:
    """Start the background jobs here; True when this process now runs them.

    False when the scheduler is switched off or another process (or container
    on the same volume) already holds the scheduler lock.
    """
    global _scheduler
    if _scheduler:
        return True
    if not config.ENABLE_SCHEDULER:
        return False
    unknown = config.JOB_QUEUE_KINDS - set(JOB_KINDS)
    if unknown:
        raise RuntimeError(
            "UBYHOST_JOB_QUEUE_KINDS has unknown kinds: " + ", ".join(sorted(unknown))
        )
    go_outside = config.GO_JOB_KINDS - config.JOB_QUEUE_KINDS
    if go_outside:
        raise RuntimeError(
            "UBYHOST_GO_JOB_KINDS must also be in UBYHOST_JOB_QUEUE_KINDS: " + ", ".join(sorted(go_outside))
        )
    if config.JOB_QUEUE_KINDS and config.DB_BACKEND != "postgresql":
        raise RuntimeError("UBYHOST_JOB_QUEUE_KINDS needs PostgreSQL")
    go_on = go_enqueues()
    if go_scheduler() and not go_on:
        log.error("%s; UBYHOST_SCHEDULER=go is ignored and this worker enqueues every job", go_scheduler_problem())
    if config.DB_BACKEND != "postgresql":
        log.warning("no deadline watch runs here: the deadlines job runs only in the Go service (PostgreSQL, 1290)")
    elif "deadlines" not in config.GO_JOB_KINDS:
        log.warning("deadlines is not in UBYHOST_GO_JOB_KINDS: no deadline watch runs (1290)")
    if config.DB_BACKEND == "postgresql" and set(JOB_KINDS) <= config.JOB_QUEUE_KINDS:
        log.info("every job is on the queue; scheduler.lock not taken")
    elif not _acquire_single_instance_lock():
        log.warning("another process holds the scheduler lock; not starting a scheduler here")
        return False
    _scheduler = BackgroundScheduler(timezone=config.TIMEZONE)
    minutes = job_intervals()
    _scheduler.add_job(
        _target("ical"), "interval", minutes=minutes["ical"],
        id="ical", max_instances=1, coalesce=True, next_run_time=_soon(),
    )
    _scheduler.add_job(
        _target("submit"), "interval", minutes=minutes["submit"],
        id="submit", max_instances=1, coalesce=True,
    )
    if config.DB_BACKEND == "postgresql":
        # Without PostgreSQL there is no Go service, so the stub would only
        # raise a critical alert that never clears (Render staging, 1290).
        _scheduler.add_job(
            _target("deadlines"), "interval", minutes=minutes["deadlines"], id="deadlines",
            max_instances=1, coalesce=True,
        )
    _scheduler.add_job(
        _target("mail"), "interval", minutes=minutes["mail"], id="mail", max_instances=1, coalesce=True,
    )
    _scheduler.add_job(
        _target("photo_sweep"), "interval", minutes=minutes["photo_sweep"], id="photo_sweep",
        max_instances=1, coalesce=True, next_run_time=_soon(),
    )
    _scheduler.add_job(
        _target("meta_capi"), "interval", minutes=minutes["meta_capi"], id="meta_capi",
        max_instances=1, coalesce=True,
    )
    _scheduler.add_job(
        _target("retention"), "cron", hour=3, minute=30, id="retention",
        max_instances=1, coalesce=True,
    )
    _scheduler.add_job(
        _target("stay_fee_mail"), "cron", hour=7, minute=0, id="stay_fee_mail",
        max_instances=1, coalesce=True,
    )
    if not config.PAYMENTS_HIDDEN:
        _scheduler.add_job(
            _target("stripe_sweep"), "cron", hour=4, minute=15, id="stripe_sweep",
            max_instances=1, coalesce=True,
        )
    _scheduler.add_job(
        _target("billing"), "cron", hour=6, minute=0, id="billing",
        max_instances=1, coalesce=True,
    )
    _scheduler.add_job(
        _target("billing_snapshot"), "cron", hour=6, minute=15, id="billing_snapshot",
        max_instances=1, coalesce=True,
    )
    _scheduler.add_job(
        _target("door_codes"), "interval", minutes=minutes["door_codes"],
        id="door_codes", max_instances=1, coalesce=True,
    )
    _scheduler.add_job(
        _target("posthog"), "interval", minutes=minutes["posthog"],
        id="posthog", max_instances=1, coalesce=True,
    )
    _scheduler.add_job(
        _target("push"), "interval", minutes=minutes["push"],
        id="push", max_instances=1, coalesce=True,
    )
    _scheduler.add_job(
        _target("guide_import"), "interval", minutes=minutes["guide_import"],
        id="guide_import", max_instances=1, coalesce=True,
    )
    if go_on:
        # J7: the Go service enqueues every kind on this same schedule; this
        # process drains the queued rows Python claims (not in
        # UBYHOST_GO_JOB_KINDS) and watches that Go keeps enqueuing.
        # Rollback: unset UBYHOST_SCHEDULER.
        for kind in JOB_KINDS:
            if _scheduler.get_job(kind):
                _scheduler.remove_job(kind)
        _scheduler.add_job(
            _job_go_watch, "interval", seconds=GO_WATCH_SECONDS, id="go_watch",
            max_instances=1, coalesce=True,
        )
        log.info("UBYHOST_SCHEDULER=go: the Go service enqueues every job; this worker enqueues none")
    if any(_queued(kind) for kind in JOB_KINDS):
        _scheduler.add_job(
            _job_queue, "interval", seconds=15, id="job_queue",
            max_instances=4, coalesce=True, next_run_time=_soon(),
        )
    _scheduler.start()
    log.info(
        "scheduler started (ical every %s min, submit every %s min)",
        config.ICAL_POLL_MINUTES,
        config.SUBMIT_SWEEP_MINUTES,
    )
    return True


def running() -> bool:
    """Whether this process runs the scheduler and its thread is alive."""
    return bool(_scheduler and _scheduler.running)


def _soon():
    from datetime import datetime, timedelta
    from zoneinfo import ZoneInfo

    return datetime.now(ZoneInfo(config.TIMEZONE)) + timedelta(seconds=20)


def shutdown() -> None:
    global _scheduler, _lock_handle
    if _scheduler:
        _stopping.set()
        # wait=True: a batch already on the wire must record its answer (compose stop_grace_period is 90 s).
        _scheduler.shutdown(wait=True)
        _stopping.clear()
        _scheduler = None
    if _lock_handle:
        _lock_handle.close()
        _lock_handle = None
