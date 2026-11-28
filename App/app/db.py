"""SQLite access layer plus at-rest encryption of secrets and guest fields."""
from __future__ import annotations

import base64
import fcntl
import hashlib
import json
import logging
import os
import re
import sqlite3
import threading
import time
import weakref
from contextlib import contextmanager
from contextvars import ContextVar
from datetime import datetime, timezone
from pathlib import Path
from functools import lru_cache
from typing import Any, Dict, Iterable, List, Optional, Sequence, Tuple

from cryptography.fernet import Fernet, InvalidToken, MultiFernet

from . import config

log = logging.getLogger("ubyhost.db")
_current_owner_id: ContextVar[Optional[int]] = ContextVar("ubyhost_owner_id", default=None)
# (user_id, username, impersonator_id) of whoever is acting in this request.
_current_actor: ContextVar[Optional[tuple]] = ContextVar("ubyhost_actor", default=None)


class RequestStats:
    """What one request cost the database (WP13, review 7.3.4).

    ``queries`` counts statements run on the request's connections, without
    the connection PRAGMAs and the BEGIN/COMMIT around a transaction.
    ``db_seconds`` is wall time inside the helpers below, connection opening
    included; for ``cursor()``/``immediate()`` it is the whole block.
    ``lock_seconds`` is the time ``BEGIN IMMEDIATE`` waited for the write lock.

    The object is mutable on purpose: a sync route runs in a worker thread with
    a *copy* of the request's context, so the copy has to point at the same
    object for the middleware to read the totals afterwards.
    """

    __slots__ = ("queries", "db_seconds", "lock_seconds")

    def __init__(self) -> None:
        self.queries = 0
        self.db_seconds = 0.0
        self.lock_seconds = 0.0


_request_stats: ContextVar[Optional[RequestStats]] = ContextVar(
    "ubyhost_request_stats", default=None
)
# "--" is how SQLite reports a statement run inside a trigger.
_UNCOUNTED_PREFIXES = ("PRAGMA", "BEGIN", "COMMIT", "ROLLBACK", "--")


def start_request_stats() -> RequestStats:
    """Give the current context a fresh counter and return it."""
    stats = RequestStats()
    _request_stats.set(stats)
    return stats


def current_request_stats() -> Optional[RequestStats]:
    return _request_stats.get()


def _count_statement(statement: str) -> None:
    stats = _request_stats.get()
    if stats is not None and not statement.lstrip().upper().startswith(_UNCOUNTED_PREFIXES):
        stats.queries += 1


@contextmanager
def _timed():
    stats = _request_stats.get()
    if stats is None:
        yield
        return
    started = time.perf_counter()
    try:
        yield
    finally:
        stats.db_seconds += time.perf_counter() - started

SCHEMA = """
CREATE TABLE IF NOT EXISTS settings (
    key   TEXT PRIMARY KEY,
    value TEXT
);

CREATE TABLE IF NOT EXISTS user_account (
    id                   INTEGER PRIMARY KEY AUTOINCREMENT,
    username             TEXT NOT NULL COLLATE NOCASE UNIQUE,
    display_name         TEXT,
    password_hash        TEXT NOT NULL,
    role                 TEXT NOT NULL DEFAULT 'host' CHECK (role IN ('admin', 'host')),
    active               INTEGER NOT NULL DEFAULT 1,
    must_change_password INTEGER NOT NULL DEFAULT 1,
    session_version      INTEGER NOT NULL DEFAULT 1,
    created_at           TEXT NOT NULL,
    last_login_at        TEXT,
    deletion_due_at      TEXT,
    totp_secret_enc      TEXT,
    totp_enabled         INTEGER NOT NULL DEFAULT 0,
    recovery_codes_hash  TEXT
);

CREATE TABLE IF NOT EXISTS legal_entity (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    name          TEXT NOT NULL,
    seat          TEXT,
    ico           TEXT,
    dic           TEXT,
    contact_email TEXT,
    contact_phone TEXT,
    bank_account  TEXT,
    iban          TEXT,
    bic           TEXT,
    signature_png_enc TEXT,
    signature_name TEXT,
    vat_status               TEXT NOT NULL DEFAULT 'non_payer',
    registry_entry           TEXT,
    invoice_prefix           TEXT,
    invoice_next_number      INTEGER,
    invoice_next_number_year INTEGER,
    invoice_due_days         INTEGER NOT NULL DEFAULT 14,
    owner_user_id INTEGER REFERENCES user_account(id),
    created_at    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS apartment (
    id                    INTEGER PRIMARY KEY AUTOINCREMENT,
    legal_entity_id       INTEGER REFERENCES legal_entity(id),
    data_controller_entity_id INTEGER REFERENCES legal_entity(id),
    owner_user_id         INTEGER REFERENCES user_account(id),
    internal_name         TEXT NOT NULL,
    city_en               TEXT,
    addr_okres            TEXT,
    addr_obec             TEXT,
    addr_obec_cast        TEXT,
    addr_street           TEXT,
    addr_house_no         TEXT,
    addr_orient_no        TEXT,
    addr_zip              TEXT,
    uby_idub              TEXT,
    uby_mark              TEXT,
    uby_name              TEXT,
    uby_contact           TEXT,
    uby_ws_user           TEXT,
    uby_ws_password_enc   TEXT,
    automation_mode       TEXT NOT NULL DEFAULT 'scheduled',
    submit_after_hours    INTEGER NOT NULL DEFAULT 24,
    permalink_token       TEXT UNIQUE,
    permalink_window_days INTEGER NOT NULL DEFAULT 2,
    permalink_reachback_days INTEGER NOT NULL DEFAULT 365,
    default_purpose       TEXT NOT NULL DEFAULT '10',
    checkin_info          TEXT,
    checkout_info         TEXT,
    guest_message         TEXT,
    notes                 TEXT,
    passport_photo_policy TEXT NOT NULL DEFAULT 'off',
    stay_fee_rate_czk     INTEGER NOT NULL DEFAULT 0,
    stay_fee_cadence      TEXT NOT NULL DEFAULT 'monthly',
    stay_fee_council_account TEXT,
    stay_fee_council_iban TEXT,
    stay_fee_vs           TEXT,
    stay_fee_authority_name TEXT,
    stay_fee_authority_address TEXT,
    stay_fee_authority_contact TEXT,
    stay_fee_payee        TEXT,
    stay_fee_instruction  TEXT,
    active                INTEGER NOT NULL DEFAULT 1,
    created_at            TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS ical_feed (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    apartment_id  INTEGER NOT NULL REFERENCES apartment(id) ON DELETE CASCADE,
    url           TEXT NOT NULL,
    label         TEXT,
    own_name      TEXT,
    last_sync_at  TEXT,
    last_status   TEXT,
    last_error    TEXT,
    active        INTEGER NOT NULL DEFAULT 1,
    created_at    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS reservation (
    id                      INTEGER PRIMARY KEY AUTOINCREMENT,
    apartment_id            INTEGER NOT NULL REFERENCES apartment(id) ON DELETE CASCADE,
    ical_feed_id            INTEGER REFERENCES ical_feed(id) ON DELETE SET NULL,
    source                  TEXT NOT NULL DEFAULT 'ical',
    uid                     TEXT NOT NULL,
    date_from               TEXT NOT NULL,
    date_to                 TEXT NOT NULL,
    summary                 TEXT,
    reservation_url         TEXT,
    phone_last4             TEXT,
    declared_guests         INTEGER,
    expected_guests_override INTEGER,
    registration_completed_at TEXT,
    guest_email             TEXT,
    host_note               TEXT,
    status                  TEXT NOT NULL DEFAULT 'active',
    created_at              TEXT NOT NULL,
    updated_at              TEXT NOT NULL,
    UNIQUE (apartment_id, uid)
);

CREATE TABLE IF NOT EXISTS guest (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    reservation_id INTEGER NOT NULL REFERENCES reservation(id) ON DELETE CASCADE,
    surname        TEXT,
    first_name     TEXT,
    birth_date     TEXT,
    nationality    TEXT,
    doc_number     TEXT,
    visa_number    TEXT,
    doc_number_enc TEXT,
    visa_number_enc TEXT,
    res_street     TEXT,
    res_city       TEXT,
    res_country    TEXT,
    purpose        TEXT,
    note           TEXT,
    stay_from      TEXT,
    stay_to        TEXT,
    is_lead        INTEGER NOT NULL DEFAULT 0,
    signature_png  TEXT,
    signature_png_enc TEXT,
    restricted_at  TEXT,
    restricted_reason TEXT,
    doc_type       TEXT,
    fee_host_decision TEXT,
    fee_host_reason TEXT,
    signed_at      TEXT,
    notice_version TEXT,
    notice_lang    TEXT,
    notice_ack_at  TEXT,
    filled_at      TEXT,
    filled_ip      TEXT,
    entered_by     TEXT NOT NULL DEFAULT 'guest',
    submit_state   TEXT NOT NULL DEFAULT 'pending',
    submitted_at   TEXT,
    -- The latest submission that carried this guest: the current pointer, and
    -- the authority for "which submission filed this guest". Overwritten on
    -- every send, so it cannot say who was in an older batch; that is what
    -- submission.guest_ids is for.
    submission_id  INTEGER REFERENCES submission(id) ON DELETE SET NULL,
    last_errors    TEXT,
    -- Consecutive failed submissions for this guest, counted only on the
    -- unattended sweep. It is the brake that stops a record the register keeps
    -- refusing from being re-offered every sweep forever. Reset to 0 on any
    -- accept or duplicate, and by the host saving the form, so correcting the
    -- data restarts the count. Never consulted for a host-initiated send.
    submit_attempts INTEGER NOT NULL DEFAULT 0,
    created_at     TEXT NOT NULL,
    updated_at     TEXT NOT NULL,
    -- The submission whose response holds this guest's Dorucenka, which is not
    -- always the one above: a duplicate answer proves the register already held
    -- the record, so the receipt sits on the submission that first filed it.
    -- NULL when no confirmation was ever stored for this guest.
    receipt_submission_id INTEGER REFERENCES submission(id) ON DELETE SET NULL
);

CREATE TABLE IF NOT EXISTS submission (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    apartment_id  INTEGER NOT NULL REFERENCES apartment(id) ON DELETE CASCADE,
    created_at    TEXT NOT NULL,
    finished_at   TEXT,
    mode          TEXT,
    state         TEXT NOT NULL DEFAULT 'running',
    -- The guests that were in the batch when it went out, frozen at send time.
    -- Not derivable from guest.submission_id: a later resend overwrites that
    -- pointer, so deriving would empty an older submission's guest list. The
    -- two answer different questions - this one "who was in this batch", that
    -- one "what filed this guest" - and both are written by submit_batch.
    guest_ids     TEXT,
    header_errors TEXT,
    record_errors TEXT,
    pseudo_stamp  TEXT,
    receipt_pdf   TEXT,
    error_pdf     TEXT,
    endpoint      TEXT,
    request_xml   TEXT,
    response_xml  TEXT,
    error_text    TEXT
);

CREATE TABLE IF NOT EXISTS alert (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    level          TEXT NOT NULL,
    kind           TEXT NOT NULL,
    apartment_id   INTEGER,
    reservation_id INTEGER,
    owner_user_id  INTEGER REFERENCES user_account(id),
    dedupe_key     TEXT,
    message        TEXT NOT NULL,
    detail         TEXT,
    created_at     TEXT NOT NULL,
    resolved_at    TEXT,
    params         TEXT
);

CREATE TABLE IF NOT EXISTS codelist (
    kind       TEXT NOT NULL,
    code       TEXT NOT NULL,
    text_cs    TEXT,
    text_en    TEXT,
    extra      TEXT,
    fetched_at TEXT,
    PRIMARY KEY (kind, code)
);

CREATE TABLE IF NOT EXISTS audit (
    id     INTEGER PRIMARY KEY AUTOINCREMENT,
    at     TEXT NOT NULL,
    actor  TEXT,
    action TEXT NOT NULL,
    detail TEXT,
    owner_user_id INTEGER REFERENCES user_account(id),
    actor_user_id INTEGER REFERENCES user_account(id) ON DELETE SET NULL,
    impersonator_user_id INTEGER REFERENCES user_account(id) ON DELETE SET NULL
);

CREATE INDEX IF NOT EXISTS idx_res_apartment_dates ON reservation (apartment_id, date_from);
CREATE INDEX IF NOT EXISTS idx_guest_reservation   ON guest (reservation_id);
-- idx_guest_state is dropped, not created: nothing filters on submit_state in
-- SQL - the send gate reads it in Python - so the index was maintained on every
-- guest write and never read.
DROP INDEX IF EXISTS idx_guest_state;
CREATE INDEX IF NOT EXISTS idx_apartment_owner     ON apartment (owner_user_id);
CREATE INDEX IF NOT EXISTS idx_entity_owner        ON legal_entity (owner_user_id);
CREATE INDEX IF NOT EXISTS idx_alert_owner         ON alert (owner_user_id, resolved_at);
CREATE UNIQUE INDEX IF NOT EXISTS idx_alert_dedupe ON alert (dedupe_key) WHERE resolved_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_submission_apartment ON submission (apartment_id);
CREATE INDEX IF NOT EXISTS idx_guest_submission         ON guest (submission_id);
CREATE INDEX IF NOT EXISTS idx_guest_receipt_submission ON guest (receipt_submission_id);
CREATE INDEX IF NOT EXISTS idx_reservation_feed         ON reservation (ical_feed_id);
CREATE INDEX IF NOT EXISTS idx_audit_owner         ON audit (owner_user_id, id);

CREATE TABLE IF NOT EXISTS rate_limit_event (
    id    INTEGER PRIMARY KEY AUTOINCREMENT,
    scope TEXT NOT NULL,
    key   TEXT NOT NULL,
    at    REAL NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_rate_limit_scope_key ON rate_limit_event (scope, key, at);

-- A short-lived cross-process lease prevents a scheduler sweep and a host
-- request from putting the same guest on the wire at the same time.
CREATE TABLE IF NOT EXISTS submission_claim (
    guest_id    INTEGER PRIMARY KEY REFERENCES guest(id) ON DELETE CASCADE,
    claim_token TEXT NOT NULL,
    claimed_at  REAL NOT NULL
);

CREATE TABLE IF NOT EXISTS reservation_claim (
    reservation_id          INTEGER PRIMARY KEY REFERENCES reservation(id) ON DELETE CASCADE,
    state                   TEXT NOT NULL DEFAULT 'unclaimed'
        CHECK (state IN ('unclaimed', 'provisional', 'claimed')),
    email                   TEXT,
    email_masked            TEXT,
    lang                    TEXT,
    token_hash              TEXT,
    token_version           INTEGER NOT NULL DEFAULT 0,
    provisional_until       TEXT,
    claimed_at              TEXT,
    guest_access_locked_at  TEXT,
    guest_access_reopened_at TEXT,
    declared_guests         INTEGER,
    completion_notified_at  TEXT,
    created_at              TEXT NOT NULL,
    updated_at              TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS email_outbox (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    idempotency_key  TEXT NOT NULL UNIQUE,
    kind             TEXT NOT NULL,
    reservation_id   INTEGER REFERENCES reservation(id) ON DELETE SET NULL,
    apartment_id     INTEGER,
    owner_user_id    INTEGER,
    to_email         TEXT,
    cc_email         TEXT,
    subject          TEXT,
    payload          TEXT,
    state            TEXT NOT NULL DEFAULT 'queued',
    attempts         INTEGER NOT NULL DEFAULT 0,
    next_attempt_at  TEXT,
    provider_id      TEXT,
    last_error       TEXT,
    created_at       TEXT NOT NULL,
    updated_at       TEXT NOT NULL,
    sent_at          TEXT
);
CREATE INDEX IF NOT EXISTS idx_outbox_state_attempt ON email_outbox (state, next_attempt_at);

CREATE TABLE IF NOT EXISTS console_mail_log (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    outbox_id  INTEGER,
    to_email   TEXT,
    cc_email   TEXT,
    subject    TEXT,
    body_text  TEXT,
    body_html  TEXT,
    created_at TEXT NOT NULL
);

-- --- invoices (docs/plans/PLAN_GUEST_INVOICE_FEATURE.md; host-only Phase 1) ---

CREATE TABLE IF NOT EXISTS invoice_sequence (
    legal_entity_id INTEGER NOT NULL REFERENCES legal_entity(id),
    year            INTEGER NOT NULL,
    last_no         INTEGER NOT NULL,
    PRIMARY KEY (legal_entity_id, year)
);

CREATE TABLE IF NOT EXISTS invoice (
    id                   INTEGER PRIMARY KEY AUTOINCREMENT,
    legal_entity_id      INTEGER NOT NULL REFERENCES legal_entity(id),
    apartment_id         INTEGER REFERENCES apartment(id),
    reservation_id       INTEGER REFERENCES reservation(id) ON DELETE SET NULL,
    kind                 TEXT NOT NULL CHECK (kind IN ('invoice','storno','corrective')),
    corrects_invoice_id  INTEGER REFERENCES invoice(id),
    correction_reason    TEXT,
    correction_date      TEXT,
    seq_year             INTEGER NOT NULL,
    seq_no               INTEGER NOT NULL,
    number               TEXT NOT NULL,
    vs                   TEXT NOT NULL,
    lang                 TEXT NOT NULL CHECK (lang IN ('cs','en')),
    currency             TEXT NOT NULL DEFAULT 'CZK' CHECK (currency = 'CZK'),
    vat_status           TEXT NOT NULL,
    issue_date           TEXT NOT NULL,
    duzp                 TEXT,
    due_date             TEXT,
    paid_on              TEXT,
    paid_via             TEXT,
    note                 TEXT,
    seller_name TEXT NOT NULL, seller_seat TEXT NOT NULL, seller_ico TEXT, seller_dic TEXT,
    seller_registry TEXT, seller_bank_account TEXT, seller_iban TEXT, seller_bic TEXT,
    seller_email TEXT, seller_phone TEXT,
    buyer_name TEXT NOT NULL, buyer_street TEXT, buyer_city TEXT, buyer_zip TEXT,
    buyer_country TEXT, buyer_ico TEXT, buyer_dic TEXT, buyer_email TEXT,
    stay_from            TEXT, stay_to TEXT, stay_label TEXT,
    total_base_haler     INTEGER,
    total_vat_haler      INTEGER,
    total_haler          INTEGER NOT NULL,
    pdf_blob             BLOB,
    pdf_sha256           TEXT,
    issued_at            TEXT,
    issued_by            INTEGER REFERENCES user_account(id),
    marked_paid_at       TEXT,
    emailed_at           TEXT,
    owner_user_id        INTEGER REFERENCES user_account(id),
    created_at           TEXT NOT NULL,
    UNIQUE (legal_entity_id, number),
    UNIQUE (legal_entity_id, seq_year, seq_no)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_invoice_one_correction
    ON invoice (corrects_invoice_id) WHERE corrects_invoice_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_invoice_reservation ON invoice (reservation_id);
CREATE INDEX IF NOT EXISTS idx_invoice_owner ON invoice (owner_user_id, issue_date);

CREATE TABLE IF NOT EXISTS invoice_item (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    invoice_id   INTEGER NOT NULL REFERENCES invoice(id),
    position     INTEGER NOT NULL,
    kind         TEXT NOT NULL CHECK (kind IN ('accommodation','stay_fee','other')),
    -- 'stay_fee' stays in the CHECK only so the schema never needs a table
    -- rebuild; the feature was reverted and nothing writes the value.
    description  TEXT NOT NULL,
    quantity     INTEGER NOT NULL DEFAULT 1,
    unit         TEXT NOT NULL DEFAULT '',
    vat_rate     INTEGER,
    base_haler   INTEGER,
    vat_haler    INTEGER,
    gross_haler  INTEGER NOT NULL,
    UNIQUE (invoice_id, position)
);

CREATE TRIGGER IF NOT EXISTS invoice_issued_guard
BEFORE UPDATE OF legal_entity_id, apartment_id, kind, corrects_invoice_id, correction_reason,
    correction_date, seq_year, seq_no, number, vs, lang, currency, vat_status, issue_date, duzp,
    due_date, paid_on, paid_via, seller_name, seller_seat, seller_ico, seller_dic, seller_registry,
    seller_bank_account, seller_iban, seller_bic, seller_email, seller_phone, buyer_name,
    buyer_street, buyer_city, buyer_zip, buyer_country, buyer_ico, buyer_dic, buyer_email,
    stay_from, stay_to, stay_label, total_base_haler, total_vat_haler, total_haler,
    pdf_blob, pdf_sha256, issued_at, issued_by
ON invoice
WHEN OLD.issued_at IS NOT NULL
BEGIN
    SELECT RAISE(ABORT, 'invoice is issued and immutable');
END;

-- The note came later; a separate trigger, because CREATE TRIGGER IF NOT
-- EXISTS never updates the column list of invoice_issued_guard.
CREATE TRIGGER IF NOT EXISTS invoice_note_guard
BEFORE UPDATE OF note ON invoice
WHEN OLD.issued_at IS NOT NULL
BEGIN
    SELECT RAISE(ABORT, 'invoice is issued and immutable');
END;

CREATE TRIGGER IF NOT EXISTS invoice_delete_guard
BEFORE DELETE ON invoice
WHEN OLD.issued_at IS NOT NULL
 AND COALESCE((SELECT value FROM settings WHERE key = 'invoice_purge_unlock'), '') <> '1'
BEGIN
    SELECT RAISE(ABORT, 'invoice is issued and immutable');
END;

CREATE TRIGGER IF NOT EXISTS invoice_item_insert_guard
BEFORE INSERT ON invoice_item
WHEN (SELECT issued_at FROM invoice WHERE id = NEW.invoice_id) IS NOT NULL
BEGIN SELECT RAISE(ABORT, 'invoice is issued and immutable'); END;

CREATE TRIGGER IF NOT EXISTS invoice_item_update_guard
BEFORE UPDATE ON invoice_item
WHEN (SELECT issued_at FROM invoice WHERE id = OLD.invoice_id) IS NOT NULL
BEGIN SELECT RAISE(ABORT, 'invoice is issued and immutable'); END;

CREATE TRIGGER IF NOT EXISTS invoice_item_delete_guard
BEFORE DELETE ON invoice_item
WHEN (SELECT issued_at FROM invoice WHERE id = OLD.invoice_id) IS NOT NULL
 AND COALESCE((SELECT value FROM settings WHERE key = 'invoice_purge_unlock'), '') <> '1'
BEGIN SELECT RAISE(ABORT, 'invoice is issued and immutable'); END;

-- Sealed stay-fee period: encrypted PDF/CSV snapshots after host finalization.
CREATE TABLE IF NOT EXISTS stay_fee_filing (
    id                   INTEGER PRIMARY KEY AUTOINCREMENT,
    apartment_id         INTEGER NOT NULL REFERENCES apartment(id),
    period_key           TEXT NOT NULL,
    version              INTEGER NOT NULL DEFAULT 1,
    cadence              TEXT NOT NULL,
    rate_czk             INTEGER NOT NULL,
    liable_days          INTEGER NOT NULL,
    exempt_days          INTEGER NOT NULL,
    total_due_czk        INTEGER NOT NULL,
    total_collected_czk  INTEGER NOT NULL,
    pdf_enc              BLOB,
    csv_enc              BLOB,
    payload_enc          TEXT,
    created_at           TEXT NOT NULL,
    superseded_at        TEXT,
    UNIQUE (apartment_id, period_key, version)
);
CREATE INDEX IF NOT EXISTS idx_stay_fee_filing_lookup
    ON stay_fee_filing (apartment_id, period_key);

-- Aggregate calculation corrections. These are not guests and never enter
-- the statutory register as people. reason_enc holds the host's explanation.
CREATE TABLE IF NOT EXISTS stay_fee_adjustment (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    apartment_id  INTEGER NOT NULL REFERENCES apartment(id),
    period_key    TEXT NOT NULL,
    direction     TEXT NOT NULL CHECK (direction IN ('add', 'remove')),
    mode          TEXT NOT NULL CHECK (mode IN ('people', 'bed_days')),
    people_count  INTEGER,
    nights        INTEGER,
    bed_days      INTEGER NOT NULL,
    reason_enc    TEXT NOT NULL,
    created_by    INTEGER REFERENCES user_account(id),
    created_at    TEXT NOT NULL,
    reversed_at   TEXT,
    reversed_by   INTEGER REFERENCES user_account(id),
    filing_id     INTEGER REFERENCES stay_fee_filing(id)
);
CREATE INDEX IF NOT EXISTS idx_stay_fee_adjustment_period
    ON stay_fee_adjustment (apartment_id, period_key);

-- Evidence that a host accepted the Terms of Service, DPA and Privacy Policy,
-- per document version (BE-1). One row per account and document version; a
-- version bump makes that document pending again without touching old rows.
-- Append-only: rows are never updated or deleted while the account lives.
CREATE TABLE IF NOT EXISTS legal_acceptance (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    user_account_id INTEGER NOT NULL REFERENCES user_account(id),
    document        TEXT NOT NULL CHECK (document IN ('terms','privacy','dpa')),
    version         TEXT NOT NULL,
    accepted_at     TEXT NOT NULL,
    method          TEXT NOT NULL CHECK (method IN ('clickwrap','login_notice','backfill')),
    ip              TEXT,
    user_agent      TEXT,
    UNIQUE (user_account_id, document, version)
);
CREATE INDEX IF NOT EXISTS idx_acceptance_user ON legal_acceptance (user_account_id, document);

-- Security incident register (BE-13 / LD-5). Platform-admin only; the row is the
-- evidence Art 33(5) asks for. `affected_owner_ids` is a JSON array of ids.
CREATE TABLE IF NOT EXISTS security_incident (
    id                      INTEGER PRIMARY KEY AUTOINCREMENT,
    detected_at             TEXT NOT NULL,
    reported_by             TEXT,
    summary                 TEXT NOT NULL,
    data_categories         TEXT,
    affected_owner_ids      TEXT,
    approx_subjects         INTEGER,
    risk_level              TEXT CHECK (risk_level IN ('none','low','high')),
    contained_at            TEXT,
    controllers_notified_at TEXT,
    authority_notified_at   TEXT,
    subjects_notified_at    TEXT,
    closed_at               TEXT,
    notes                   TEXT,
    created_at              TEXT NOT NULL,
    updated_at              TEXT NOT NULL
);

-- Data-subject request register (BE-8): one row per access/erasure/etc. request
-- a host records, with the one-month deadline Art 12(3) sets.
CREATE TABLE IF NOT EXISTS data_subject_request (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    owner_user_id       INTEGER REFERENCES user_account(id),
    received_at         TEXT NOT NULL,
    due_at              TEXT NOT NULL,
    channel             TEXT NOT NULL CHECK (channel IN ('email','post','in_person','support','other')),
    request_type        TEXT NOT NULL CHECK (request_type IN
                          ('access','rectification','erasure','restriction','portability','objection','other')),
    subject_kind        TEXT NOT NULL CHECK (subject_kind IN ('guest','host_user','other')),
    guest_id            INTEGER REFERENCES guest(id) ON DELETE SET NULL,
    reservation_id      INTEGER REFERENCES reservation(id) ON DELETE SET NULL,
    identity_checked_at TEXT,
    status              TEXT NOT NULL DEFAULT 'open'
                          CHECK (status IN ('open','extended','fulfilled','refused','withdrawn')),
    extended_until      TEXT,
    closed_at           TEXT,
    outcome_note        TEXT,
    handled_by          INTEGER REFERENCES user_account(id),
    created_at          TEXT NOT NULL,
    updated_at          TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_dsr_owner_status ON data_subject_request (owner_user_id, status, due_at);

-- WP12: one row per account and lifecycle tip that went out, so no tip is sent
-- twice. Kept apart from email_outbox, which is purged after 14 days.
CREATE TABLE IF NOT EXISTS lifecycle_mail_sent (
    user_account_id INTEGER NOT NULL REFERENCES user_account(id) ON DELETE CASCADE,
    kind            TEXT NOT NULL,
    sent_at         TEXT NOT NULL,
    PRIMARY KEY (user_account_id, kind)
);

-- WP12: addresses that refused a kind of optional mail (scope 'onboarding').
-- Only a keyed hash of the normalised address is kept, never the address and
-- never an account id, so the refusal outlives a deleted workspace.
CREATE TABLE IF NOT EXISTS mail_suppression (
    email_hash TEXT NOT NULL,
    scope      TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY (email_hash, scope)
);
"""


def utcnow() -> str:
    return datetime.now(timezone.utc).replace(microsecond=0).isoformat()


def _open(factory=sqlite3.Connection, check_same_thread: bool = True) -> sqlite3.Connection:
    config.assert_database_authority()
    if getattr(config, "DB_BACKEND", "sqlite") == "postgresql":
        from . import db_postgres

        conn = db_postgres.connect(config.DATABASE_URL)
        if factory is _ThreadConnection or _request_stats.get() is not None:
            conn.set_trace_callback(_count_statement)
        return conn
    conn = sqlite3.connect(
        str(config.DB_PATH),
        timeout=30,
        isolation_level=None,
        factory=factory,
        check_same_thread=check_same_thread,
    )
    try:
        config.DB_PATH.chmod(0o600)
    except OSError:
        pass
    conn.row_factory = sqlite3.Row
    if factory is _ThreadConnection or _request_stats.get() is not None:
        # WP13: count statements per request. A shared per-thread connection
        # (WP14) outlives the request that opened it, so it always carries the
        # callback; _count_statement does nothing outside a request. A private
        # connection only gets it inside a request.
        conn.set_trace_callback(_count_statement)
    conn.execute("PRAGMA foreign_keys = ON")
    conn.execute("PRAGMA journal_mode = WAL")
    # Overwrite freed pages instead of leaving the old bytes behind. Without
    # this, blanking a plaintext document number left it readable in the file
    # until something happened to reuse the page.
    conn.execute("PRAGMA secure_delete = ON")
    return conn


def connect() -> sqlite3.Connection:
    """A new connection of the caller's own, which the caller must close.

    The helpers below do not use this: they share one connection per thread
    (``_thread_conn``). It stays for the schema setup and for code that needs a
    connection outside the shared one.
    """
    return _open()


# --- one connection per thread ---------------------------------------------
#
# Opening a connection and running its three PRAGMAs cost far more than the
# query it was opened for, and every helper call used to do it. Each thread now
# keeps one connection and reuses it. Bound to the thread, not the request:
# FastAPI runs a request's sync dependencies and endpoint in pool threads that
# need not be the same one, and the scheduler has its own threads.
#
# Transaction semantics are unchanged. Connections are in autocommit mode
# (isolation_level=None), so a helper call is its own statement-level
# transaction, and cursor()/immediate() open an explicit one that is always
# committed or rolled back before the block returns. No transaction is ever
# left open on a shared connection; _check_idle enforces it.


class _ThreadConnection(sqlite3.Connection):
    """A shared per-thread connection (a subclass only so it can be weakly referenced)."""


_local = threading.local()
_registry_lock = threading.Lock()
# Every live shared connection, so shutdown can close them. Weak, so a pool
# thread that exits takes its connection with it.
_registry: "weakref.WeakSet[_ThreadConnection]" = weakref.WeakSet()
# Bumped by close_connections(); a thread whose cached connection is from an
# older generation opens a new one.
_generation = 0


def _file_identity(path: str) -> Optional[tuple]:
    """Which file ``path`` is now, so a replaced or deleted database is noticed."""
    try:
        stat = os.stat(path)
    except OSError:
        return None
    return (stat.st_dev, stat.st_ino)


def _connection_key() -> tuple:
    """A non-secret cache identity for the selected backend and database."""
    if getattr(config, "DB_BACKEND", "sqlite") == "postgresql":
        digest = hashlib.sha256(config.DATABASE_URL.encode("utf-8")).hexdigest()
        return ("postgresql", digest)
    path = str(config.DB_PATH)
    return ("sqlite", path, _file_identity(path))


def _discard(conn: sqlite3.Connection) -> None:
    with _registry_lock:
        _registry.discard(conn)
    try:
        conn.close()
    except Exception:
        pass


def _drop_thread_conn() -> None:
    cached = getattr(_local, "conn", None)
    _local.conn = None
    if cached is not None:
        _discard(cached[0])


def _thread_conn() -> sqlite3.Connection:
    """This thread's connection to the selected backend, opened on first use.

    Keyed by the database path and the file behind it: a test (or a restore)
    that points DB_PATH elsewhere, or replaces the file, gets a fresh
    connection instead of one still reading the old file.
    """
    config.assert_database_authority()
    key = _connection_key()
    cached = getattr(_local, "conn", None)
    if cached is not None:
        conn, cached_key, generation = cached
        if (
            cached_key == key
            and generation == _generation
        ):
            if conn.in_transaction and not getattr(_local, "depth", 0):
                # Something left a transaction open outside a block. Never let
                # it swallow the next caller's writes.
                log.error("db: shared connection had an open transaction; rolled back")
                if not _rollback(conn):
                    return _thread_conn()
            return conn
        _drop_thread_conn()
    conn = _open(factory=_ThreadConnection, check_same_thread=False)
    with _registry_lock:
        _registry.add(conn)
    _local.conn = (conn, _connection_key(), _generation)
    return conn


def _rollback(conn: sqlite3.Connection) -> bool:
    """Roll back an open transaction. False when the connection had to be dropped."""
    try:
        if conn.in_transaction:
            conn.execute("ROLLBACK")
    except Exception:
        log.exception("db: rollback failed; dropping the connection")
    if conn.in_transaction:
        _drop_if_cached(conn)
        return False
    return True


def _drop_if_cached(conn: sqlite3.Connection) -> None:
    cached = getattr(_local, "conn", None)
    if cached is not None and cached[0] is conn:
        _drop_thread_conn()
    else:
        _discard(conn)


def _check_idle(conn: sqlite3.Connection) -> None:
    """A helper call must not leave a transaction open on the shared connection."""
    if conn.in_transaction:
        _rollback(conn)
        raise RuntimeError("a database helper left a transaction open; it was rolled back")


@contextmanager
def _helper_conn():
    """The connection a one-statement helper runs on.

    Normally the thread's shared connection. Inside a cursor()/immediate()
    block on the same thread a helper gets a connection of its own, exactly as
    before connections were shared, so a stray helper call never becomes part
    of (or commits) the block's transaction.
    """
    # WP13: the whole helper call counts as database time for the request.
    with _timed():
        if getattr(_local, "depth", 0):
            conn = _open()
            try:
                yield conn
            finally:
                conn.close()
            return
        conn = _thread_conn()
        try:
            yield conn
        finally:
            _check_idle(conn)


@contextmanager
def _transaction(begin: str):
    # WP13: the whole block counts as database time for the request.
    with _timed():
        with _transaction_inner(begin) as cur:
            yield cur


@contextmanager
def _transaction_inner(begin: str):
    nested = bool(getattr(_local, "depth", 0))
    # A block opened inside another block on the same thread gets its own
    # connection, as every block did before connections were shared. (It will
    # wait on the outer block's lock if it writes, exactly as it always did.)
    conn = _open() if nested else _thread_conn()
    cur = conn.cursor()
    try:
        # WP13: lock_ms is the wait for the write lock in BEGIN IMMEDIATE.
        stats = _request_stats.get() if begin == "BEGIN IMMEDIATE" else None
        waited_from = time.perf_counter()
        cur.execute(begin)
        if stats is not None:
            stats.lock_seconds += time.perf_counter() - waited_from
        if not nested:
            _local.depth = 1
        try:
            yield cur
        except BaseException:
            _rollback(conn)
            raise
        try:
            cur.execute("COMMIT")
        except BaseException:
            _rollback(conn)
            raise
        _check_idle(conn)
    finally:
        cur.close()
        if nested:
            conn.close()
        else:
            _local.depth = 0


@contextmanager
def cursor():
    """A deferred transaction on this thread's connection: committed or rolled back."""
    with _transaction("BEGIN") as cur:
        yield cur


@contextmanager
def readonly_cursor():
    """A consistent read transaction opened with SQLite's read-only mode.

    Unlike ``cursor()``, this does not use ``_open()``: opening a regular
    connection can chmod the database and change its persistent journal mode.
    The configured database must already exist.
    """
    if getattr(config, "DB_BACKEND", "sqlite") == "postgresql":
        conn = _open()
        cur = conn.cursor()
        try:
            cur.execute("BEGIN TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY")
            yield cur
            cur.execute("COMMIT")
        except BaseException:
            if conn.in_transaction:
                cur.execute("ROLLBACK")
            raise
        finally:
            cur.close()
            conn.close()
        return
    uri = config.DB_PATH.resolve().as_uri() + "?mode=ro"
    conn = sqlite3.connect(uri, uri=True, timeout=30, isolation_level=None)
    conn.row_factory = sqlite3.Row
    cur = conn.cursor()
    try:
        cur.execute("BEGIN")
        yield cur
        cur.execute("COMMIT")
    except BaseException:
        if conn.in_transaction:
            cur.execute("ROLLBACK")
        raise
    finally:
        cur.close()
        conn.close()


@contextmanager
def immediate():
    """Like cursor(), but takes the write lock before the first read."""
    with _transaction("BEGIN IMMEDIATE") as cur:
        yield cur


def lock_key(cur, name: str, key: int) -> None:
    """Serialise writers of one row (name, key) until this transaction ends.

    PostgreSQL only; on SQLite BEGIN IMMEDIATE already holds the one write lock.
    Take several keys in ascending order to rule out deadlocks.
    """
    if getattr(config, "DB_BACKEND", "sqlite") != "postgresql":
        return
    cur.execute("SELECT pg_advisory_xact_lock(hashtext(?), ?)", (name, int(key)))


def close_connections() -> None:
    """Close every shared connection (shutdown, and between tests).

    Threads that run again afterwards open a new one on first use.
    """
    global _generation
    with _registry_lock:
        _generation += 1
        conns = list(_registry)
        _registry.clear()
    _local.conn = None
    for conn in conns:
        try:
            conn.close()
        except Exception:
            pass


# Columns added after the first release. CREATE TABLE IF NOT EXISTS leaves an
# existing database untouched, so every later column has to be added by hand.
# Frozen since WP18: this list is part of the baseline (schema version 1). A new
# column is a numbered file in app/migrations instead (see init_db).
ADDED_COLUMNS = (
    ("user_account", "totp_secret_enc", "TEXT"),
    ("user_account", "totp_enabled", "INTEGER NOT NULL DEFAULT 0"),
    ("user_account", "recovery_codes_hash", "TEXT"),
    ("user_account", "totp_last_step", "INTEGER"),
    ("legal_entity", "contact_email", "TEXT"),
    ("legal_entity", "contact_phone", "TEXT"),
    ("legal_entity", "owner_user_id", "INTEGER REFERENCES user_account(id)"),
    ("legal_entity", "archived_at", "TEXT"),
    ("apartment", "owner_user_id", "INTEGER REFERENCES user_account(id)"),
    ("apartment", "data_controller_entity_id", "INTEGER REFERENCES legal_entity(id)"),
    ("apartment", "permalink_pin", "TEXT"),
    ("apartment", "archived_at", "TEXT"),
    ("reservation", "archived_at", "TEXT"),
    ("guest", "archived_at", "TEXT"),
    ("guest", "passport_photo_at", "TEXT"),
    ("guest", "identity_verified_at", "TEXT"),
    ("guest", "identity_verified_by", "INTEGER"),
    ("alert", "user_dismissed", "INTEGER NOT NULL DEFAULT 0"),
    ("alert", "owner_user_id", "INTEGER REFERENCES user_account(id)"),
    ("audit", "owner_user_id", "INTEGER REFERENCES user_account(id)"),
    ("apartment", "passport_photo_policy", "TEXT NOT NULL DEFAULT 'off'"),
    ("apartment", "guest_message", "TEXT"),
    ("reservation_claim", "guest_access_reopened_at", "TEXT"),
    ("reservation", "registration_completed_at", "TEXT"),
    ("guest", "doc_number_enc", "TEXT"),
    ("guest", "visa_number_enc", "TEXT"),
    ("apartment", "permalink_reachback_days", "INTEGER NOT NULL DEFAULT 365"),
    ("guest", "receipt_submission_id", "INTEGER REFERENCES submission(id) ON DELETE SET NULL"),
    ("console_mail_log", "body_html", "TEXT"),
    ("guest", "submit_attempts", "INTEGER NOT NULL DEFAULT 0"),
    # The values an alert's card interpolates, as JSON, so the card can be
    # rebuilt in the host's language at render time instead of storing prose.
    ("alert", "params", "TEXT"),
    ("legal_entity", "bank_account", "TEXT"),
    ("legal_entity", "iban", "TEXT"),
    ("legal_entity", "bic", "TEXT"),
    # Invoices (docs/plans/PLAN_GUEST_INVOICE_FEATURE.md)
    ("legal_entity", "vat_status", "TEXT NOT NULL DEFAULT 'non_payer'"),
    ("legal_entity", "registry_entry", "TEXT"),
    ("legal_entity", "invoice_prefix", "TEXT"),
    ("legal_entity", "invoice_next_number", "INTEGER"),
    ("legal_entity", "invoice_next_number_year", "INTEGER"),
    ("legal_entity", "invoice_due_days", "INTEGER NOT NULL DEFAULT 14"),
    # BE-5: proof that the guest saw and acknowledged the privacy notice.
    ("guest", "notice_version", "TEXT"),
    ("guest", "notice_lang", "TEXT"),
    ("guest", "notice_ack_at", "TEXT"),
    # BE-6: who actually acted, and whether they were previewing a workspace.
    # SET NULL keeps the audit row (and its actor name) if the account is ever
    # deleted; the id is history, not a live reference.
    ("audit", "actor_user_id", "INTEGER REFERENCES user_account(id) ON DELETE SET NULL"),
    ("audit", "impersonator_user_id", "INTEGER REFERENCES user_account(id) ON DELETE SET NULL"),
    # BE-12: drawn signatures encrypted at rest, like the document numbers.
    ("guest", "signature_png_enc", "TEXT"),
    # BE-9: processing restriction (Art 18).
    ("guest", "restricted_at", "TEXT"),
    ("guest", "restricted_reason", "TEXT"),
    # BE-10: workspace termination.
    ("user_account", "deletion_due_at", "TEXT"),
    # The free-text note printed on an invoice.
    ("invoice", "note", "TEXT"),
    # Stay-fee remittance, host only
    # (docs/plans/stay-fee-remittance/PLAN_STAY_FEE_REMITTANCE.md).
    ("apartment", "stay_fee_rate_czk", "INTEGER NOT NULL DEFAULT 0"),
    ("apartment", "stay_fee_cadence", "TEXT NOT NULL DEFAULT 'monthly'"),
    ("apartment", "stay_fee_council_account", "TEXT"),
    ("apartment", "stay_fee_council_iban", "TEXT"),
    ("apartment", "stay_fee_vs", "TEXT"),
    ("apartment", "stay_fee_authority_name", "TEXT"),
    ("apartment", "stay_fee_authority_address", "TEXT"),
    ("apartment", "stay_fee_authority_contact", "TEXT"),
    ("apartment", "stay_fee_payee", "TEXT"),
    ("apartment", "stay_fee_instruction", "TEXT"),
    ("legal_entity", "signature_png_enc", "TEXT"),
    ("legal_entity", "signature_name", "TEXT"),
    ("guest", "doc_type", "TEXT"),
    ("guest", "fee_host_decision", "TEXT"),
    ("guest", "fee_host_reason", "TEXT"),
    ("apartment", "stay_fee_scope_rule", "TEXT"),
    ("apartment", "stay_fee_scope_reference", "TEXT"),
    ("guest", "fee_host_reason_enc", "TEXT"),
    ("guest", "fee_host_reason_reference", "TEXT"),
    ("submission", "retried_at", "TEXT"),
    # WP23: when the filing watchdog mailed the host that this stay may miss
    # its police deadline. Set once; the host is warned once per stay.
    ("reservation", "at_risk_mailed_at", "TEXT"),
    # WP23: a guest the host filed by hand in the UbyPort web application. The
    # guest is then ``sent`` like any filed guest, so every "already filed"
    # guard holds; these columns say it was by hand, when (UTC), with which
    # receipt or reference, when the mark was made (for the 24 hour undo) and
    # which state the undo restores.
    ("guest", "manual_filed_at", "TEXT"),
    ("guest", "manual_reference", "TEXT"),
    ("guest", "manual_marked_at", "TEXT"),
    ("guest", "manual_prev_state", "TEXT"),
    # WP15: what the calendar server said last time, so an unchanged feed is
    # neither downloaded in full (ETag / Last-Modified) nor parsed (body hash).
    ("ical_feed", "etag", "TEXT"),
    ("ical_feed", "last_modified", "TEXT"),
    ("ical_feed", "body_sha256", "TEXT"),
    ("ical_feed", "last_checked_at", "TEXT"),
    # WP12: the host refused onboarding e-mails (never service mail). A sign-up
    # WP adds the same two entries; a repeated entry is skipped, so either can
    # land first.
    ("user_account", "onboarding_emails_opt_out", "INTEGER NOT NULL DEFAULT 0"),
    ("user_account", "onboarding_emails_opt_out_at", "TEXT"),
    # WP16: more fields encrypted at rest (see ENCRYPTED_COLUMNS).
    ("guest", "birth_date_enc", "TEXT"),
    ("guest", "res_street_enc", "TEXT"),
    ("guest", "res_city_enc", "TEXT"),
    ("submission", "request_xml_enc", "TEXT"),
)

# The reverted 26 Sep 2026 stay-fee build (AR-55) used some of the same column
# names. A database that ran it may still hold guest-typed claims (possibly
# disability data) and a non-zero rate that would switch the calculator on.
# Everything is cleared once, the first time this release starts.
_REVERTED_STAY_FEE_COLUMNS = (
    ("guest", "fee_claim"),
    ("reservation", "stay_fee_rate_czk"),
    ("reservation", "stay_fee_paid_at"),
    ("reservation", "stay_fee_paid_amount_czk"),
    ("apartment", "stay_fee_payment_link"),
)
_STAY_FEE_RESET_KEY = "stay_fee_remittance_reset_done"


def _reset_reverted_stay_fee(conn: sqlite3.Connection) -> None:
    if conn.execute(
        "SELECT 1 FROM settings WHERE key = ?", (_STAY_FEE_RESET_KEY,)
    ).fetchone():
        return
    conn.execute("UPDATE apartment SET stay_fee_rate_czk = 0")
    conn.execute(
        "UPDATE guest SET doc_type = NULL, fee_host_decision = NULL, fee_host_reason = NULL"
    )
    for table, column in _REVERTED_STAY_FEE_COLUMNS:
        present = _table_columns(conn, table)
        if column in present:
            conn.execute(f"UPDATE {table} SET {column} = NULL")
    conn.execute("INSERT INTO settings (key, value) VALUES (?, '1')", (_STAY_FEE_RESET_KEY,))


def _add_missing_columns(conn: sqlite3.Connection) -> None:
    """Bring a database created by an older release up to the current columns.

    One ``PRAGMA table_info`` per table, not one per column: this used to run on
    every connection and every query opens one, so the schema check was most of
    the statements the process executed. It runs at startup now, from
    ``init_db``.
    """
    columns: Dict[str, set] = {}
    for table, column, decl in ADDED_COLUMNS:
        if table not in columns:
            columns[table] = _table_columns(conn, table)
        if columns[table] and column not in columns[table]:
            statement = f"ALTER TABLE {table} ADD COLUMN {column} {decl}"
            if getattr(config, "DB_BACKEND", "sqlite") == "postgresql":
                from . import db_postgres

                statement = db_postgres.render_ddl(statement)
            conn.execute(statement)
            columns[table].add(column)



def _apply_sqlite_runtime_columns(conn: sqlite3.Connection) -> None:
    """Goose-only columns live after numbered SQLite migrations (same order as goose on PG)."""
    columns: Dict[str, set] = {}
    for table, column, decl in goose_only_columns():
        if table not in columns:
            columns[table] = _table_columns(conn, table)
        if columns[table] and column not in columns[table]:
            conn.execute(f"ALTER TABLE {table} ADD COLUMN {column} {decl}")
            columns[table].add(column)


def _table_columns(conn, table: str) -> set[str]:
    """Column names from the selected backend; table names are trusted source."""
    if getattr(config, "DB_BACKEND", "sqlite") == "postgresql":
        rows = conn.execute_native(
            "SELECT column_name AS name FROM information_schema.columns "
            "WHERE table_schema = current_schema() AND table_name = %s ORDER BY ordinal_position",
            (table,),
        ).fetchall()
    else:
        rows = conn.execute(f"PRAGMA table_info({table})").fetchall()
        return {row["name"] for row in rows}
    return {row["name"] for row in rows}


def column_names(table: str) -> list[str]:
    """Return ordered column names for a trusted application table."""
    with _helper_conn() as conn:
        if getattr(config, "DB_BACKEND", "sqlite") == "postgresql":
            rows = conn.execute_native(
                "SELECT column_name AS name FROM information_schema.columns "
                "WHERE table_schema = current_schema() AND table_name = %s "
                "ORDER BY ordinal_position",
                (table,),
            ).fetchall()
            return [row["name"] for row in rows]
        return [row["name"] for row in conn.execute(f"PRAGMA table_info({table})").fetchall()]


def sqlite_date_expr(expression: str) -> str:
    """Expression matching SQLite date() for the application's stored ISO dates."""
    if getattr(config, "DB_BACKEND", "sqlite") == "postgresql":
        from . import db_postgres

        return db_postgres.sqlite_date_expr(expression)
    return f"date({expression})"


def substring_pos(expression: str) -> str:
    """Position (1-based, 0 absent) of one bound substring, as SQLite instr().

    ``expression`` is trusted SQL written in the code, never user input; the
    searched-for value is the single ``?`` parameter. PostgreSQL spells the
    function ``strpos`` and has no ``instr``.
    """
    if getattr(config, "DB_BACKEND", "sqlite") == "postgresql":
        return f"strpos({expression}, ?)"
    return f"instr({expression}, ?)"


def _table_exists(conn, table: str) -> bool:
    if getattr(config, "DB_BACKEND", "sqlite") == "postgresql":
        return bool(conn.execute_native(
            "SELECT 1 FROM information_schema.tables "
            "WHERE table_schema = current_schema() AND table_name = %s",
            (table,),
        ).fetchone())
    return bool(conn.execute(
        "SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?", (table,)
    ).fetchone())


def _execute_ddl(conn, statement: str) -> None:
    """Execute one frozen SQLite DDL statement or its strict PostgreSQL rendering."""
    if getattr(config, "DB_BACKEND", "sqlite") == "postgresql":
        from . import db_postgres

        statement = db_postgres.render_ddl(statement)
        if statement is None:
            return
    conn.execute(statement)


def current_postgres_schema_name() -> str:
    if getattr(config, "DB_BACKEND", "sqlite") != "postgresql":
        raise RuntimeError("PostgreSQL schema identity requires UBYHOST_DATABASE_URL.")
    conn = connect()
    try:
        return conn.execute_native("SELECT current_schema() AS name").fetchone()["name"]
    finally:
        conn.close()


def current_database_name() -> str:
    """PostgreSQL database identity for an explicit local/owner target guard."""
    if getattr(config, "DB_BACKEND", "sqlite") != "postgresql":
        return str(config.DB_PATH.name)
    with _helper_conn() as conn:
        return str(conn.execute_native("SELECT current_database() AS name").fetchone()["name"])


def expected_schema_version() -> int:
    return max([BASELINE_VERSION, *(version for version, _name, _path in migration_files())])


def _expected_sqlite_columns() -> Dict[str, List[tuple[str, str, int, int]]]:
    """Build frozen expected column order/types in memory, never touching data."""
    conn = sqlite3.connect(":memory:")
    conn.row_factory = sqlite3.Row
    try:
        conn.executescript(SCHEMA)
        for table, column, decl in ADDED_COLUMNS:
            names = {row["name"] for row in conn.execute(f"PRAGMA table_info({table})")}
            if column not in names:
                conn.execute(f"ALTER TABLE {table} ADD COLUMN {column} {decl}")
        conn.executescript(_MIGRATIONS_TABLE)
        for _version, _name, path in migration_files():
            conn.executescript(path.read_text(encoding="utf-8"))
        for table, column, decl in goose_only_columns():
            names = {row["name"] for row in conn.execute(f"PRAGMA table_info({table})")}
            if column not in names:
                conn.execute(f"ALTER TABLE {table} ADD COLUMN {column} {decl}")
        result: Dict[str, List[tuple[str, str, int, int]]] = {}
        names = [row["name"] for row in conn.execute(
            "SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'"
        )]
        for table in names:
            result[table] = [
                (row["name"], (row["type"] or "").upper(), int(row["notnull"]), int(row["pk"]))
                for row in conn.execute(f"PRAGMA table_info({table})")
            ]
        return result
    finally:
        conn.close()


_GOOSE_ADD_COLUMN = re.compile(
    r"^ALTER\s+TABLE\s+([A-Za-z_][A-Za-z_0-9]*)\s+ADD\s+COLUMN\s+"
    r"(?:IF\s+NOT\s+EXISTS\s+)?([A-Za-z_][A-Za-z_0-9]*)\s+(.+)$",
    re.IGNORECASE,
)
_PG_DECL_TO_SQLITE = {
    "bigint": "INTEGER",
    "integer": "INTEGER",
    "smallint": "INTEGER",
    "int": "INTEGER",
    "text": "TEXT",
    "bytea": "BLOB",
    "double": "REAL",
    "real": "REAL",
    "boolean": "INTEGER",
    "jsonb": "TEXT",
    "timestamptz": "TEXT",
    "timestamp": "TEXT",
}


def _goose_file_records_schema_migration(text: str) -> bool:
    return bool(re.search(r"\bINSERT\s+INTO\s+schema_migrations\b", text, re.IGNORECASE))


def _sqlite_type_from_pg_decl(type_clause: str) -> str:
    head = type_clause.strip().rstrip(";").split()[0].lower()
    for prefix, sqlite in _PG_DECL_TO_SQLITE.items():
        if head == prefix or head.startswith(prefix):
            return sqlite
    return head.upper()


@lru_cache(maxsize=1)
def _goose_only_add_column_specs() -> Tuple[Tuple[str, str, str, int, str], ...]:
    """(table, column, sqlite_decl, notnull, pg_type_clause) from goose-only files."""
    specs: List[Tuple[str, str, str, int, str]] = []
    for version, _name, path in goose_files():
        if version <= 17:
            continue
        text = path.read_text(encoding="utf-8")
        if _goose_file_records_schema_migration(text):
            continue
        for statement in _goose_up_statements(text):
            match = _GOOSE_ADD_COLUMN.match(_without_sql_comments(statement).strip())
            if not match:
                continue
            table, column, type_clause = match.group(1), match.group(2), match.group(3).strip().rstrip(";")
            notnull = 1 if re.search(r"\bNOT\s+NULL\b", type_clause, re.IGNORECASE) else 0
            specs.append((table, column, _sqlite_type_from_pg_decl(type_clause), notnull, type_clause))
    return tuple(specs)


def goose_only_columns() -> Tuple[Tuple[str, str, str], ...]:
    """Columns added only in goose files after 17 (no schema_migrations twin row)."""
    return tuple((table, column, decl) for table, column, decl, _notnull, _pg in _goose_only_add_column_specs())


def postgres_expected_columns() -> Dict[str, List[tuple[str, str, int, int]]]:
    """Columns PostgreSQL must have: SCHEMA and ADDED_COLUMNS, plus the goose-only ones."""
    expected = _expected_sqlite_columns()
    for table, column, decl, notnull, pg_type in _goose_only_add_column_specs():
        if column in {c[0] for c in expected.get(table, [])}:
            continue
        if pg_type.strip().lower().startswith("boolean"):
            decl = "BOOLEAN"
        expected[table] = [*expected.get(table, []), (column, decl, notnull, 0)]
    for table, column, _decl, notnull, pg_type in _goose_only_add_column_specs():
        if not pg_type.strip().lower().startswith("boolean"):
            continue
        cols = expected.get(table)
        if not cols:
            continue
        expected[table] = [
            (name, "BOOLEAN" if name == column else typ, notnull if name == column else nn, pk)
            for name, typ, nn, pk in cols
        ]
    return expected


def postgres_schema_status(conn=None) -> Dict[str, Any]:
    """Read-only schema/version/type/index/trigger compatibility summary."""
    if getattr(config, "DB_BACKEND", "sqlite") != "postgresql":
        raise RuntimeError("PostgreSQL schema status requires UBYHOST_DATABASE_URL.")
    own = conn is None
    conn = conn or connect()
    try:
        schema_row = conn.execute_native("SELECT current_schema() AS name").fetchone()
        if not schema_row or schema_row["name"] != "public":
            raise RuntimeError("PostgreSQL runtime requires the public schema search path.")
        expected = postgres_expected_columns()
        expected["schema_migrations"] = [
            ("version", "INTEGER", 1, 1),
            ("name", "TEXT", 1, 0),
            ("applied_at", "TEXT", 1, 0),
        ]
        rows = conn.execute_native(
            "SELECT table_name, column_name, data_type, is_nullable "
            "FROM information_schema.columns WHERE table_schema = current_schema() "
            "AND table_name <> 'goose_db_version' "
            "ORDER BY table_name, ordinal_position"
        ).fetchall()
        actual: Dict[str, list[tuple[str, str, str]]] = {}
        for row in rows:
            actual.setdefault(row["table_name"], []).append(
                (row["column_name"], row["data_type"].lower(), row["is_nullable"])
            )
        expected_types = {
            "INTEGER": "bigint",
            "REAL": "double precision",
            "BLOB": "bytea",
            "TEXT": "text",
            "BOOLEAN": "boolean",
        }
        column_mismatches = 0
        for table in expected.keys():
            expected_cols = expected.get(table, [])
            actual_cols = actual.get(table, [])
            if len(expected_cols) != len(actual_cols):
                column_mismatches += abs(len(expected_cols) - len(actual_cols)) or 1
                continue
            for (exp_name, exp_type, exp_notnull, exp_pk), (act_name, act_type, act_nullable) in zip(expected_cols, actual_cols):
                target_type = expected_types.get(exp_type)
                target_notnull = exp_notnull or exp_pk
                if (exp_name != act_name or target_type != act_type
                        or (target_notnull and act_nullable != "NO")
                        or (not target_notnull and act_nullable != "YES")):
                    column_mismatches += 1
        expected_indexes = {"ubyhost_user_account_username_sqlite_nocase"}
        for source in [SCHEMA, *(path.read_text(encoding="utf-8") for _v, _n, path in migration_files())]:
            expected_indexes.update(re.findall(
                r"\bCREATE\s+(?:UNIQUE\s+)?INDEX\s+(?:IF\s+NOT\s+EXISTS\s+)?([A-Za-z_][A-Za-z_0-9]*)",
                _without_sql_comments(source),
                re.I,
            ))
        index_rows = conn.execute_native(
            "SELECT indexname AS name FROM pg_indexes WHERE schemaname = current_schema()"
        ).fetchall()
        actual_indexes = {row["name"] for row in index_rows}
        missing_indexes = expected_indexes - actual_indexes
        trigger_rows = conn.execute_native(
            "SELECT t.tgname AS name FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid "
            "JOIN pg_namespace n ON n.oid = c.relnamespace "
            "WHERE n.nspname = current_schema() AND NOT t.tgisinternal"
        ).fetchall()
        expected_triggers = {
            "invoice_issued_guard", "invoice_note_guard", "invoice_delete_guard",
            "invoice_item_insert_guard", "invoice_item_update_guard", "invoice_item_delete_guard",
        }
        actual_triggers = {row["name"] for row in trigger_rows}
        actual_version = schema_version(conn)
        return {
            "database": current_database_name() if own else None,
            "expected_version": expected_schema_version(),
            "actual_version": actual_version,
            "expected_tables": len(expected),
            "actual_tables": len(actual),
            "missing_tables": len(expected.keys() - actual.keys()),
            "extra_tables": len(actual.keys() - expected.keys()),
            "column_mismatches": column_mismatches,
            "goose_pending": goose_pending(conn),
            "missing_indexes": len(missing_indexes),
            "missing_triggers": len(expected_triggers - actual_triggers),
            "extra_triggers": len(actual_triggers - expected_triggers),
            "current": (
                expected_schema_version() == actual_version
                and expected.keys() <= actual.keys()
                and column_mismatches == 0
                and not missing_indexes
                and expected_triggers == actual_triggers
            ),
        }
    finally:
        if own:
            conn.close()


def validate_postgres_schema_connection(conn) -> Dict[str, Any]:
    """Check a caller-owned PostgreSQL transaction without opening a second connection."""
    status = postgres_schema_status(conn)
    if not status["current"]:
        raise RuntimeError("PostgreSQL schema is absent, outdated, or incompatible.")
    return status


def table_copy_order(source: sqlite3.Connection, tables: Sequence[str]) -> list[str]:
    """Topologically order real FK edges; self-FKs are deferred in transfer."""
    names = set(tables)
    parents: Dict[str, set[str]] = {}
    for table in tables:
        parents[table] = {
            row[2] for row in source.execute(f'PRAGMA foreign_key_list("{table}")')
            if row[2] in names and row[2] != table
        }
    ordered: list[str] = []
    remaining = set(tables)
    while remaining:
        ready = sorted(table for table in remaining if parents[table].issubset(ordered))
        if not ready:
            raise RuntimeError("source contains a cross-table foreign-key cycle")
        ordered.extend(ready)
        remaining.difference_update(ready)
    return ordered


def restore_postgres_sequence(conn, table: str, source: sqlite3.Connection) -> None:
    """Advance BIGINT identity state to the exact imported maximum (including empty)."""
    from . import db_postgres
    if not db_postgres.is_identity_table(table):
        return
    row = conn.execute_native(
        "SELECT pg_get_serial_sequence(%s, 'id') AS sequence", (table,)
    ).fetchone()
    if not row or not row["sequence"]:
        raise RuntimeError(f"missing identity sequence for {table}")
    maximum = conn.execute_native(f'SELECT MAX(id) AS maximum FROM "{table}"').fetchone()["maximum"]
    highwater_row = source.execute("SELECT seq FROM sqlite_sequence WHERE name = ?", (table,)).fetchone()
    highwater = int(highwater_row[0]) if highwater_row else 0
    next_value = max(int(maximum or 0), highwater)
    if maximum is None and highwater == 0:
        conn.execute_native("SELECT setval(%s, 1, false)", (row["sequence"],))
    else:
        conn.execute_native("SELECT setval(%s, %s, true)", (row["sequence"], next_value))


def validate_postgres_schema() -> Dict[str, Any]:
    config.assert_database_authority()
    status = postgres_schema_status()
    marker_path = getattr(config, "DATABASE_AUTHORITY_FILE", None)
    if marker_path is not None and marker_path.exists():
        marker = json.loads(marker_path.read_text(encoding="utf-8"))
        if status.get("database") != marker.get("database") or marker.get("schema") != "public":
            raise RuntimeError("Connected PostgreSQL database does not match the durable authority marker.")
    if not status["current"]:
        raise RuntimeError(
            "PostgreSQL schema is absent, outdated, or incompatible; run "
            "scripts/pg_schema.py plan/check/apply with the expected database name."
        )
    if status["current"] and 1 in status["goose_pending"]:
        _goose_adopt_baseline()
        status = postgres_schema_status()
    if status["goose_pending"]:
        raise RuntimeError(
            "PostgreSQL schema is behind: goose migrations "
            + ", ".join(map(str, status["goose_pending"]))
            + " are not applied; run scripts/pg_schema.py apply."
        )
    return status


def _without_sql_comments(script: str) -> str:
    """Comment-stripped DDL for extracting its explicitly named indexes."""
    return re.sub(r"(?m)^\s*--.*$", "", script)


# Start-up work that must run in one process at a time (WP06): two uvicorn
# workers and the scheduler worker boot together after every deploy. Without
# this, two of them can both see a column missing and both ALTER TABLE, or both
# insert the one-off settings row or the first administrator, and the loser
# crashes on start. An flock on a file in DATA_DIR, so it also holds across
# containers that share the volume. Reentrant within one process, because
# init_db() takes it and the lifespan wraps init_db() in it as well.
STARTUP_LOCK_NAME = "startup.lock"
_startup_guard = threading.RLock()
_startup_handle = None
_startup_pg_conn = None
_startup_depth = 0


@contextmanager
def startup_lock():
    global _startup_handle, _startup_pg_conn, _startup_depth
    with _startup_guard:
        if _startup_depth == 0:
            config.ensure_data_dir()
            if getattr(config, "DB_BACKEND", "sqlite") == "postgresql":
                from . import db_postgres

                conn = _open()
                try:
                    conn.acquire_startup_lock()
                except BaseException:
                    conn.close()
                    raise
                _startup_pg_conn = conn
            else:
                handle = open(config.DATA_DIR / STARTUP_LOCK_NAME, "a+")
                try:
                    fcntl.flock(handle, fcntl.LOCK_EX)
                except BaseException:
                    handle.close()
                    raise
                _startup_handle = handle
        _startup_depth += 1
        try:
            yield
        finally:
            _startup_depth -= 1
            if _startup_depth == 0:
                if _startup_pg_conn is not None:
                    try:
                        _startup_pg_conn.release_session_lock(db_postgres.STARTUP_LOCK_ID)
                    finally:
                        _startup_pg_conn.close()
                        _startup_pg_conn = None
                else:
                    _startup_handle.close()  # closing the descriptor releases the flock
                    _startup_handle = None


# --- numbered migrations -------------------------------------------------
#
# Every schema change from WP18 on is a numbered SQL file in app/migrations,
# ``NNNN_short_name.sql``, applied once, in order, and recorded in
# schema_migrations. Version 1 is the baseline: SCHEMA plus ADDED_COLUMNS
# above, which stay as they are (idempotent, run on every start) so a database
# from any earlier release still reaches the baseline first. Do not add to
# SCHEMA or ADDED_COLUMNS any more; write the next numbered file instead.
# A database that predates this table is detected by not having a baseline row
# and is marked as at the baseline once the idempotent pass has run.

MIGRATIONS_DIR = Path(__file__).resolve().parent / "migrations"
BASELINE_VERSION = 1
GOOSE_DIR = Path(__file__).resolve().parent.parent / "migrations_pg"
GOOSE_TABLE = "goose_db_version"
_GOOSE_NAME = re.compile(r"^(\d{5})_([a-z0-9_]+)\.sql$")
_MIGRATION_NAME = re.compile(r"^(\d{4})_([a-z0-9_]+)\.sql$")

_MIGRATIONS_TABLE = """
CREATE TABLE IF NOT EXISTS schema_migrations (
    version    INTEGER PRIMARY KEY,
    name       TEXT NOT NULL,
    applied_at TEXT NOT NULL
)
"""


def migration_files(directory: Optional[Path] = None) -> List[tuple]:
    """``(version, name, path)`` for every migration file, in version order."""
    folder = directory or MIGRATIONS_DIR
    found: List[tuple] = []
    if not folder.is_dir():
        return found
    for path in folder.iterdir():
        match = _MIGRATION_NAME.match(path.name)
        if not match:
            continue
        version = int(match.group(1))
        if version <= BASELINE_VERSION:
            raise RuntimeError(
                f"migration {path.name}: versions up to {BASELINE_VERSION} are the baseline"
            )
        found.append((version, match.group(2), path))
    found.sort()
    versions = [version for version, _name, _path in found]
    if len(versions) != len(set(versions)):
        raise RuntimeError("two migration files share a version number")
    return found


def _goose_only() -> None:
    if getattr(config, "DB_BACKEND", "sqlite") != "postgresql":
        raise RuntimeError("goose migrations are PostgreSQL only.")


def goose_files() -> List[tuple]:
    """``(version, name, path)`` for every goose file in ``App/migrations_pg``, in version order."""
    if not GOOSE_DIR.is_dir():
        return []
    found: List[tuple] = []
    for path in GOOSE_DIR.glob("*.sql"):
        match = _GOOSE_NAME.match(path.name)
        if not match:
            raise RuntimeError(f"goose file {path.name} must be NNNNN_name.sql")
        found.append((int(match.group(1)), match.group(2), path))
    found.sort()
    versions = [version for version, _name, _path in found]
    if len(versions) != len(set(versions)):
        raise RuntimeError("two goose files share a version number")
    return found


def _plain_goose_statements(script: str) -> List[str]:
    return [s for s in _statements(script) if re.sub(r"(?m)^\s*--.*$", "", s).strip()]


def _goose_up_statements(text: str) -> List[str]:
    """Up statements of one goose file; a StatementBegin..StatementEnd block is one statement."""
    statements: List[str] = []
    plain = ""
    block: Optional[List[str]] = None
    up = False
    for line in text.splitlines(keepends=True):
        marker = line.strip()
        if block is not None:
            if marker == "-- +goose StatementEnd":
                statements.append("".join(block).strip())
                block = None
            else:
                block.append(line)
        elif marker == "-- +goose Up":
            up = True
        elif marker == "-- +goose Down":
            break
        elif not up:
            continue
        elif marker == "-- +goose StatementBegin":
            statements.extend(_plain_goose_statements(plain))
            plain = ""
            block = []
        else:
            plain += line
    if not up:
        raise RuntimeError("goose file has no '-- +goose Up' line")
    if block is not None:
        raise RuntimeError("goose file ends inside a StatementBegin block")
    statements.extend(_plain_goose_statements(plain))
    return statements


def goose_applied(conn) -> set:
    """Versions whose newest goose_db_version row is applied. Version 0 is goose's own marker."""
    _goose_only()
    if conn.execute_native(f"SELECT to_regclass('public.{GOOSE_TABLE}') AS name").fetchone()["name"] is None:
        return set()
    rows = conn.execute_native(
        "SELECT DISTINCT ON (version_id) version_id, is_applied FROM goose_db_version "
        "ORDER BY version_id, id DESC"
    ).fetchall()
    return {int(row["version_id"]) for row in rows if row["is_applied"] and row["version_id"] != 0}


def _goose_ensure_table(conn) -> None:
    conn.execute_native(
        "CREATE TABLE IF NOT EXISTS goose_db_version (id integer PRIMARY KEY GENERATED BY DEFAULT AS IDENTITY, "
        "version_id bigint NOT NULL, is_applied boolean NOT NULL, tstamp timestamp NOT NULL DEFAULT now())"
    )
    if conn.execute_native("SELECT count(*) AS n FROM goose_db_version").fetchone()["n"] == 0:
        conn.execute_native("INSERT INTO goose_db_version (version_id, is_applied) VALUES (0, true)")


def goose_pending(conn) -> List[int]:
    applied = goose_applied(conn)
    return [version for version, _name, _path in goose_files() if version not in applied]


def _goose_adopt_baseline() -> None:
    """A current PostgreSQL schema with no goose table is goose baseline 1; recorded once."""
    _goose_only()
    conn = connect()
    try:
        conn.acquire_writer_session_lock()
        try:
            conn.execute("BEGIN IMMEDIATE")
            try:
                if conn.execute_native(f"SELECT to_regclass('public.{GOOSE_TABLE}') AS name").fetchone()["name"] is None:
                    _goose_ensure_table(conn)
                    conn.execute_native("INSERT INTO goose_db_version (version_id, is_applied) VALUES (1, true)")
                conn.execute("COMMIT")
            except BaseException:
                if conn.in_transaction:
                    conn.execute("ROLLBACK")
                raise
        finally:
            conn.release_writer_session_lock()
    finally:
        conn.close()


def _statements(script: str) -> List[str]:
    """Split a migration script into statements, the way sqlite3 itself does."""
    statements: List[str] = []
    buffer = ""
    for line in script.splitlines(keepends=True):
        buffer += line
        if sqlite3.complete_statement(buffer):
            if buffer.strip():
                statements.append(buffer.strip())
            buffer = ""
    if buffer.strip() and not all(
        part.strip().startswith("--") or not part.strip() for part in buffer.splitlines()
    ):
        raise RuntimeError("migration ends with an incomplete statement")
    return statements


def schema_version(conn: Optional[sqlite3.Connection] = None) -> int:
    """The highest applied migration, 0 when the database has none recorded."""
    own = conn is None
    conn = conn or connect()
    try:
        if not _table_exists(conn, "schema_migrations"):
            return 0
        row = conn.execute("SELECT MAX(version) AS v FROM schema_migrations").fetchone()
        return int(row["v"] or 0)
    finally:
        if own:
            conn.close()


def apply_migrations(conn: sqlite3.Connection, directory: Optional[Path] = None) -> List[int]:
    """Apply every migration file not yet recorded; the versions applied.

    Each file runs in its own write transaction together with its
    schema_migrations row, so a failing file leaves nothing behind and is
    retried on the next start. The check runs inside the lock, so two
    processes starting together apply a file once.
    """
    applied: List[int] = []
    for version, name, path in migration_files(directory):
        script = path.read_text(encoding="utf-8")
        conn.execute("BEGIN IMMEDIATE")
        try:
            done = conn.execute(
                "SELECT 1 FROM schema_migrations WHERE version = ?", (version,)
            ).fetchone()
            if not done:
                for statement in _statements(script):
                    _execute_ddl(conn, statement)
                conn.execute(
                    "INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)",
                    (version, name, utcnow()),
                )
                applied.append(version)
            conn.execute("COMMIT")
        except Exception:
            conn.execute("ROLLBACK")
            raise
    return applied


def init_db() -> None:
    # PostgreSQL DDL is explicit owner work. Normal app startup only verifies
    # the completed schema; it never upgrades or seeds a PG target.
    config.ensure_data_dir()
    if getattr(config, "DB_BACKEND", "sqlite") == "postgresql":
        validate_postgres_schema()
        return
    with startup_lock():
        _init_db_locked()


def _init_db_locked() -> None:
    if getattr(config, "DB_BACKEND", "sqlite") == "postgresql":
        raise RuntimeError("Use apply_postgresql_schema() for explicit PostgreSQL DDL.")
    conn = connect()
    try:
        # Migrate before the schema, because SCHEMA also creates indexes over
        # columns a legacy database is missing and CREATE TABLE IF NOT EXISTS
        # will not add them. Migrate again after it, because SCHEMA's own table
        # definitions do not carry every later column - a fresh database gets
        # those from ADDED_COLUMNS. Both passes are one PRAGMA per table, once.
        _add_missing_columns(conn)
        conn.executescript(SCHEMA)
        _add_missing_columns(conn)
        _reset_reverted_stay_fee(conn)
        _resolve_legacy_resign_alerts(conn)
        # The baseline is reached; record it, then apply the numbered files.
        _execute_ddl(conn, _MIGRATIONS_TABLE)
        conn.execute(
            "INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?) "
            "ON CONFLICT (version) DO NOTHING",
            (BASELINE_VERSION, "baseline", utcnow()),
        )
        apply_migrations(conn)
        # WP19: every apartment gets a readable guest link. After the
        # migrations, because 0002 creates the apartment_slug table.
        # Imported here: guest_slug uses this module's helpers.
        from . import guest_slug

        guest_slug.backfill(conn)
        _apply_sqlite_runtime_columns(conn)
    finally:
        conn.close()


def _postgres_schema_ddl(conn, *, record_history: bool, include_triggers: bool) -> None:
    """Build the current PG schema on an already locked transaction."""
    from . import db_postgres

    statements = db_postgres.order_table_ddl(_statements(SCHEMA))
    for statement in statements:
        if re.match(r"\s*CREATE\s+TABLE\b", _without_sql_comments(statement), re.I):
            _execute_ddl(conn, statement)
    _add_missing_columns(conn)
    _execute_ddl(conn, _MIGRATIONS_TABLE)
    for statement in statements:
        clean = _without_sql_comments(statement)
        if re.match(r"\s*CREATE\s+TABLE\b", clean, re.I):
            continue
        if re.match(r"\s*CREATE\s+TRIGGER\b", clean, re.I):
            continue  # exact PostgreSQL equivalents installed below
        _execute_ddl(conn, statement)
    if record_history:
        conn.execute(
            "INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?) "
            "ON CONFLICT (version) DO NOTHING",
            (BASELINE_VERSION, "baseline", utcnow()),
        )
    for version, name, path in migration_files():
        done = (
            conn.execute("SELECT 1 FROM schema_migrations WHERE version = ?", (version,)).fetchone()
            if record_history
            else None
        )
        if done:
            continue
        for statement in db_postgres.order_table_ddl(_statements(path.read_text(encoding="utf-8"))):
            _execute_ddl(conn, statement)
        if record_history:
            conn.execute(
                "INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)",
                (version, name, utcnow()),
            )
    # Goose-only columns (App/migrations_pg) are not in the SQLite files. Add them here so a
    # schema built in Python (the transfer bootstrap) matches goose. Idempotent.
    for table, column, _decl, _notnull, pg_type in _goose_only_add_column_specs():
        _execute_ddl(conn, f"ALTER TABLE {table} ADD COLUMN IF NOT EXISTS {column} {pg_type}")
    db_postgres.install_pg_support(conn, include_triggers=include_triggers)


def apply_postgresql_schema() -> Dict[str, Any]:
    """Owner-invoked, atomic PostgreSQL schema/migration command."""
    if getattr(config, "DB_BACKEND", "sqlite") != "postgresql":
        raise RuntimeError("PostgreSQL schema apply requires UBYHOST_DATABASE_URL.")
    config.ensure_data_dir()
    with startup_lock():
        conn = connect()
        conn.acquire_writer_session_lock()
        try:
            conn.execute("BEGIN IMMEDIATE")
            try:
                _postgres_schema_ddl(conn, record_history=True, include_triggers=True)
                _goose_ensure_table(conn)
                if 1 not in goose_applied(conn):
                    conn.execute_native("INSERT INTO goose_db_version (version_id, is_applied) VALUES (1, true)")
                applied = goose_applied(conn)
                for version, _name, path in goose_files():
                    if version == 1 or version in applied:
                        continue
                    for statement in _goose_up_statements(path.read_text(encoding="utf-8")):
                        conn.execute_native(statement)
                    conn.execute_native(
                        "INSERT INTO goose_db_version (version_id, is_applied) VALUES (%s, true)", (version,)
                    )
                conn.execute("COMMIT")
            except BaseException:
                if conn.in_transaction:
                    conn.execute("ROLLBACK")
                raise
        finally:
            conn.release_writer_session_lock()
            conn.close()
    return validate_postgres_schema()


def bootstrap_empty_postgresql_schema(conn) -> None:
    """Create current DDL without app rows/history/triggers inside transfer tx.

    Caller must hold an open target transaction and must already have proved
    the selected schema contains no user objects. Transfer installs triggers
    before committing copied raw data.
    """
    if getattr(config, "DB_BACKEND", "sqlite") != "postgresql":
        raise RuntimeError("PostgreSQL transfer bootstrap requires UBYHOST_DATABASE_URL.")
    if not conn.in_transaction:
        raise RuntimeError("PostgreSQL transfer bootstrap requires an open target transaction.")
    _postgres_schema_ddl(conn, record_history=False, include_triggers=False)


def _resolve_legacy_resign_alerts(conn: sqlite3.Connection) -> None:
    """Date-change re-sign alerts are retired; clear any still open."""
    from datetime import datetime, timezone

    now = datetime.now(timezone.utc).replace(microsecond=0).isoformat()
    conn.execute(
        "UPDATE alert SET resolved_at = ? WHERE kind = 'dates_changed_resign' "
        "AND resolved_at IS NULL",
        (now,),
    )


# --- small query helpers -------------------------------------------------

class _HydratedRow(dict):
    """A row that still answers to both a column name and a position.

    Decrypted values are merged into the row so templates, exports and the
    police payload keep reading ``row["doc_number"]`` unchanged. Indexing and
    iteration follow ``sqlite3.Row`` rather than ``dict``: an integer or slice
    yields values, and iterating the row yields values in column order, because
    that is what a caller holding a plain row would have got.
    """

    __slots__ = ("_order",)

    def __init__(self, mapping: Dict[str, Any], order: Iterable[str]) -> None:
        super().__init__(mapping)
        self._order = tuple(order)

    def __getitem__(self, key: Any) -> Any:
        if isinstance(key, (int, slice)):
            return tuple(dict.__getitem__(self, name) for name in self._order)[key]
        return dict.__getitem__(self, key)

    def __iter__(self):
        return iter(dict.__getitem__(self, name) for name in self._order)


def is_decrypted(row: Any) -> bool:
    """True when ``row`` came from a helper that already decrypted its guest fields."""
    return isinstance(row, _HydratedRow)


def _hydrate(row: sqlite3.Row) -> Any:
    """Merge decrypted fields into a row, leaving other rows untouched.

    A row only qualifies when it actually selected one of the encrypted
    columns, so the cost is paid by guest and submission reads and nothing
    else. A query that wants a decrypted field selects its ``*_enc`` column
    under its own name (``SELECT *`` does that).
    """
    keys = row.keys()
    present = [(name, enc) for name, enc in _ENCRYPTED_PAIRS if enc in keys]
    if not present:
        return row
    values: Dict[str, Any] = dict(row)
    for name, enc in present:
        values[name] = decrypt_field(row[enc], row[name] if name in keys else None)
    return _HydratedRow(values, keys)


def _write_values(table: str, values: Dict[str, Any]) -> Dict[str, Any]:
    """Redirect an encrypted field to its ``*_enc`` column and blank the plaintext.

    Blanking on write means an existing row loses the copy the backfill has not
    reached yet the first time anything saves it again. Tables with no
    encrypted fields pass through unchanged.
    """
    columns = ENCRYPTED_COLUMNS.get(table)
    if not columns:
        return values
    out: Dict[str, Any] = {}
    for key, value in values.items():
        enc = columns.get(key)
        if enc is None:
            out[key] = value
        else:
            out[enc] = encrypt_field(value)
            out[key] = None
    return out


def query(sql: str, params: Iterable[Any] = ()) -> List[sqlite3.Row]:
    with _helper_conn() as conn:
        rows = conn.execute(sql, tuple(params)).fetchall()
    return [_hydrate(row) for row in rows]


def query_one(sql: str, params: Iterable[Any] = ()) -> Optional[sqlite3.Row]:
    rows = query(sql, params)
    return rows[0] if rows else None


def execute(sql: str, params: Iterable[Any] = ()) -> int:
    """Run one statement on this thread's connection; the number of rows it changed.

    The row count rather than ``lastrowid`` (WP18): it means the same thing on
    every engine, and ``INSERT ... ON CONFLICT DO NOTHING`` answers 0 when the
    row was already there. Use ``insert()`` for a new row's id. The row count is
    also independent of what the shared per-thread connection (WP14) inserted
    before.
    """
    with _helper_conn() as conn:
        return conn.execute(sql, tuple(params)).rowcount


def execute_rowcount(sql: str, params: Iterable[Any] = ()) -> int:
    """Same as execute() since WP18; kept for the callers WP14 added."""
    return execute(sql, params)


# Tables keyed by something other than an ``id`` column. insert() cannot ask
# them for ``RETURNING id``, and nobody needs an id back from them.
_TABLES_WITHOUT_ID = frozenset({
    "settings", "codelist", "invoice_sequence", "submission_claim",
    "reservation_claim", "schema_migrations",
})


def insert(table: str, values: Dict[str, Any]) -> Optional[int]:
    """INSERT one row; its id, from ``RETURNING id`` (SQLite 3.35+, Postgres).

    ``None`` for the tables in ``_TABLES_WITHOUT_ID``.
    """
    values = _write_values(table, values)
    cols = ", ".join(values)
    marks = ", ".join("?" for _ in values)
    sql = f"INSERT INTO {table} ({cols}) VALUES ({marks})"
    if table in _TABLES_WITHOUT_ID:
        execute(sql, list(values.values()))
        return None
    with _helper_conn() as conn:
        # fetchall, not fetchone: the statement has to run to completion
        # before the autocommit transaction it opened is committed (and before
        # _helper_conn checks that the shared connection is idle again).
        rows = conn.execute(sql + " RETURNING id", list(values.values())).fetchall()
    return int(rows[0][0])


# SQLite's ``IS`` is null-safe equality: ``owner_user_id IS ?`` matches NULL
# when the parameter is None, where ``=`` would match nothing. Postgres spells
# it ``IS NOT DISTINCT FROM`` (SQLite only learnt that spelling in 3.39, newer
# than some hosts this still runs on). Every such comparison goes through this
# helper, so moving engines changes this one constant.
NULL_SAFE_EQ = "IS"


def username_eq(column: str = "username") -> str:
    """SQLite NOCASE equality for ASCII usernames on both supported backends."""
    if getattr(config, "DB_BACKEND", "sqlite") == "postgresql":
        return (
            f"translate({column}, 'ABCDEFGHIJKLMNOPQRSTUVWXYZ', 'abcdefghijklmnopqrstuvwxyz') "
            "= translate(?, 'ABCDEFGHIJKLMNOPQRSTUVWXYZ', 'abcdefghijklmnopqrstuvwxyz')"
        )
    return f"{column} = ?"


def null_safe_eq(column: str) -> str:
    """``column`` compared null-safely with one ``?`` parameter.

    ``column`` is trusted SQL (a column name written in the code), never input.
    Use plain ``column = ?`` where the value can never be None.
    """
    operator = (
        "IS NOT DISTINCT FROM"
        if getattr(config, "DB_BACKEND", "sqlite") == "postgresql"
        else NULL_SAFE_EQ
    )
    return f"{column} {operator} ?"


def integrity_errors() -> tuple[type[BaseException], ...]:
    """Integrity-error types exposed by the selected DB-API backend."""
    if getattr(config, "DB_BACKEND", "sqlite") == "postgresql":
        from . import db_postgres

        return (*db_postgres.integrity_error_types(), sqlite3.IntegrityError)
    return (sqlite3.IntegrityError,)


def is_unique_violation(exc: BaseException) -> bool:
    """True when ``exc`` is a UNIQUE-constraint failure, on SQLite or Postgres.

    Callers catch ``Exception`` around an insert or update and ask this, so no
    route depends on one engine's error text.
    """
    if isinstance(exc, sqlite3.IntegrityError):
        return "UNIQUE" in str(exc).upper()
    # Postgres drivers: SQLSTATE 23505 is unique_violation.
    return (getattr(exc, "sqlstate", None) or getattr(exc, "pgcode", None)) == "23505"


def update(table: str, row_id: int, values: Dict[str, Any]) -> None:
    if not values:
        return
    values = _write_values(table, values)
    sets = ", ".join(f"{k} = ?" for k in values)
    execute(f"UPDATE {table} SET {sets} WHERE id = ?", list(values.values()) + [row_id])


def update_if(
    table: str,
    row_id: int,
    values: Dict[str, Any],
    expected: Dict[str, Any],
    extra_where: str = "",
    extra_params: Iterable[Any] = (),
) -> bool:
    """UPDATE the row only if it still holds ``expected``; True when it did.

    Compare-and-set for rows a background job may change between a request's
    read and its write. ``expected`` values compare null-safely
    (``null_safe_eq``), so None matches NULL. ``extra_where`` is a trusted SQL fragment (never user input).
    Encrypted fields are handled exactly as in update().
    """
    if not values:
        return False
    values = _write_values(table, values)
    sets = ", ".join(f"{k} = ?" for k in values)
    clauses = ["id = ?"] + [null_safe_eq(k) for k in expected]
    if extra_where:
        clauses.append(extra_where)
    sql = f"UPDATE {table} SET {sets} WHERE " + " AND ".join(clauses)
    params = list(values.values()) + [row_id] + list(expected.values()) + list(extra_params)
    with _helper_conn() as conn:
        return conn.execute(sql, params).rowcount == 1


def insert_in(cur, table: str, values: Dict[str, Any]) -> Optional[int]:
    """insert(), but on a cursor from cursor()/immediate(), inside its transaction."""
    values = _write_values(table, values)
    cols = ", ".join(values)
    marks = ", ".join("?" for _ in values)
    sql = f"INSERT INTO {table} ({cols}) VALUES ({marks})"
    if table in _TABLES_WITHOUT_ID:
        cur.execute(sql, list(values.values()))
        return None
    cur.execute(sql + " RETURNING id", list(values.values()))
    rows = cur.fetchall()
    return int(rows[0][0])


def update_in(cur, table: str, row_id: int, values: Dict[str, Any]) -> None:
    """update(), but on a cursor from cursor()/immediate(), inside its transaction."""
    if not values:
        return
    values = _write_values(table, values)
    sets = ", ".join(f"{k} = ?" for k in values)
    cur.execute(f"UPDATE {table} SET {sets} WHERE id = ?", list(values.values()) + [row_id])


def get_setting(key: str, default: Optional[str] = None) -> Optional[str]:
    row = query_one("SELECT value FROM settings WHERE key = ?", (key,))
    return row["value"] if row else default


def get_settings(keys: Iterable[str]) -> Dict[str, Optional[str]]:
    """Several settings in one query; a missing key is absent from the result."""
    keys = list(keys)
    if not keys:
        return {}
    marks = ", ".join("?" for _ in keys)
    return {row["key"]: row["value"] for row in query(f"SELECT key, value FROM settings WHERE key IN ({marks})", keys)}


def set_setting(key: str, value: Optional[str]) -> None:
    execute(
        "INSERT INTO settings (key, value) VALUES (?, ?) "
        "ON CONFLICT(key) DO UPDATE SET value = excluded.value",
        (key, value),
    )


def set_current_owner(owner_user_id: Optional[int]) -> None:
    _current_owner_id.set(owner_user_id)


def set_current_actor(
    user_id: Optional[int], username: str = "host", impersonating: bool = False
) -> None:
    """Remember who is acting, for audit rows written later in the request.

    ``impersonator_user_id`` is the acting user's own id only while they are
    inside another workspace, so an ordinary action records ``NULL`` there.
    """
    if user_id is None:
        _current_actor.set(None)
        return
    _current_actor.set(
        (int(user_id), username, int(user_id) if impersonating else None)
    )


def audit(
    action: str, detail: str = "", actor: str = "host", owner_user_id: Optional[int] = None
) -> None:
    if owner_user_id is None:
        owner_user_id = _current_owner_id.get()
    actor_user_id = None
    impersonator_user_id = None
    current = _current_actor.get()
    if current:
        actor_user_id, username, impersonator_user_id = current
        # A caller that named no actor gets the signed-in username instead of
        # the bare "host" placeholder.
        if actor == "host":
            actor = username
    insert(
        "audit",
        {
            "at": utcnow(),
            "actor": actor,
            "action": action,
            "detail": detail,
            "owner_user_id": owner_user_id,
            "actor_user_id": actor_user_id,
            "impersonator_user_id": impersonator_user_id,
        },
    )


def audit_retention(
    data_class: str,
    count: int,
    cutoff: str,
    *,
    owner_user_id: Optional[int] = None,
    dry_run: bool = False,
) -> None:
    """One audit line per deletion run: which class, how many, up to which cutoff.

    Written on every run, a zero count included, so the audit log shows the
    job ran and which cutoff it applied. Counts only, never personal data. The
    scope goes into the detail, like the ``retention_run`` line, so the system
    record does not hang on an account that a later run may delete.
    """
    insert(
        "audit",
        {
            "at": utcnow(),
            "actor": "system",
            "action": "retention_delete",
            "detail": json.dumps(
                {
                    "class": data_class,
                    "count": int(count),
                    "cutoff": cutoff,
                    "dry_run": bool(dry_run),
                    "owner_user_id": owner_user_id,
                },
                sort_keys=True,
            ),
        },
    )


# --- secret handling -----------------------------------------------------
#
# Everything encrypted at rest goes through one MultiFernet. Its keys, in
# order: every key in UBYHOST_DATA_KEYS (the first one encrypts), then, while
# the migration to those keys is not finished, the legacy key that is the
# SHA-256 of the session secret. With no UBYHOST_DATA_KEYS the legacy key is
# the only key, which is exactly how every release before this one worked.

_fernet_cache: Dict[tuple, MultiFernet] = {}


class DataKeyError(RuntimeError):
    """UBYHOST_DATA_KEYS / UBYHOST_DATA_KEY_LEGACY cannot give a usable key."""


def _legacy_fernet(secret: str) -> Fernet:
    digest = hashlib.sha256(secret.encode("utf-8")).digest()
    return Fernet(base64.urlsafe_b64encode(digest))


def _key_material() -> tuple:
    keys = tuple(config.data_keys())
    legacy = config.legacy_data_key_enabled()
    if not keys and not legacy:
        raise DataKeyError(
            "UBYHOST_DATA_KEY_LEGACY=0 needs at least one key in UBYHOST_DATA_KEYS"
        )
    # Only touch the session secret when the legacy key is actually in use:
    # config.secret_key() can mint a file, and a deployment that has finished
    # the migration has no reason to depend on it for data any more.
    secret = config.secret_key() if (legacy or not keys) else None
    return keys, secret


def _fernet() -> MultiFernet:
    keys, secret = _key_material()
    cache_key = (keys, secret)
    cached = _fernet_cache.get(cache_key)
    if cached is not None:
        return cached
    fernets: List[Fernet] = []
    for position, key in enumerate(keys, start=1):
        try:
            fernets.append(Fernet(key.encode("ascii")))
        except (ValueError, UnicodeEncodeError) as exc:
            # Never echo the value: it is a secret even when it is malformed.
            raise DataKeyError(
                f"UBYHOST_DATA_KEYS entry {position} is not a valid Fernet key"
            ) from exc
    if secret is not None:
        fernets.append(_legacy_fernet(secret))
    cached = MultiFernet(fernets)
    _fernet_cache.clear()
    _fernet_cache[cache_key] = cached
    return cached


def _primary_fernet() -> Fernet:
    keys, secret = _key_material()
    if keys:
        _fernet()  # validates every key with a clear error
        return Fernet(keys[0].encode("ascii"))
    return _legacy_fernet(secret)


def check_data_keys() -> None:
    """Build the key list once, so a bad key stops the app at startup."""
    _fernet()


def token_is_current(token: Any) -> bool:
    """True when ``token`` is encrypted under the key new data is written with.

    Fernet tokens do not name their key, so this tries the primary key alone.
    ``scripts/reencrypt.py`` uses it to skip work already done, which is what
    makes a re-run resume instead of starting over.
    """
    primary = _primary_fernet()
    try:
        raw = token if isinstance(token, bytes) else str(token).encode("ascii")
        primary.decrypt(raw)
        return True
    except (InvalidToken, ValueError):
        return False


def rotate_token(token: Any) -> Any:
    """Re-encrypt ``token`` under the primary key; same type out as in.

    Raises ``DecryptionError`` when no configured key can read it, so the
    caller can count it instead of silently writing garbage back.
    """
    as_bytes = isinstance(token, bytes)
    cipher = _fernet()
    try:
        raw = token if as_bytes else str(token).encode("ascii")
        rotated = cipher.rotate(raw)
    except (InvalidToken, ValueError) as exc:
        raise DecryptionError("stored value could not be decrypted with any key") from exc
    return rotated if as_bytes else rotated.decode("ascii")


def encrypt_secret(plain: str) -> str:
    if not plain:
        return ""
    return _fernet().encrypt(plain.encode("utf-8")).decode("ascii")


def decrypt_secret(token: Optional[str]) -> str:
    if not token:
        return ""
    try:
        return _fernet().decrypt(token.encode("ascii")).decode("utf-8")
    except (InvalidToken, ValueError):
        # Wrong or rotated SECRET_KEY: treat as missing so the UI prompts again.
        return ""


# --- guest travel-document fields ----------------------------------------
#
# A guest's passport and visa numbers are the two fields the police register
# actually turns on, and the audit found them sitting in the clear in every
# copy of the database file. They are now stored Fernet-encrypted in the *_enc
# columns. The plaintext columns are kept only as a read fallback for rows a
# backfill has not reached yet; nothing writes them any more.

ENCRYPTED_GUEST_COLUMNS = {
    "doc_number": "doc_number_enc",
    "visa_number": "visa_number_enc",
    # BE-12: the drawn signature is as sensitive as the document number.
    "signature_png": "signature_png_enc",
    # Stay-fee exemption category (may be disability). Plaintext is a read fallback only.
    "fee_host_reason": "fee_host_reason_enc",
    # WP16: birth date and the street and town of residence. Nothing filters or
    # sorts on them in SQL; the stay-fee age rule reads them in Python. The
    # residence country stays plain, like nationality: it is a country code,
    # and the stay-fee "resident of this municipality" rule reads it.
    "birth_date": "birth_date_enc",
    "res_street": "res_street_enc",
    "res_city": "res_city_enc",
}

# Every table with fields that are stored encrypted, plaintext name -> column.
# The query helpers decrypt any row that selected one of these columns and the
# write helpers encrypt on the way in, so callers keep using the plain name.
ENCRYPTED_COLUMNS: Dict[str, Dict[str, str]] = {
    "guest": ENCRYPTED_GUEST_COLUMNS,
    # WP16: the request envelope carries every reported guest's passport number.
    "submission": {"request_xml": "request_xml_enc"},
}
_ENCRYPTED_PAIRS = tuple(
    (name, enc) for columns in ENCRYPTED_COLUMNS.values() for name, enc in columns.items()
)


def encrypt_blob(data: bytes) -> bytes:
    """Encrypt a file body (used for passport images/PDFs)."""
    return _fernet().encrypt(data)


def decrypt_blob(token: bytes) -> bytes:
    """Decrypt a file body. Raises like ``decrypt_field`` when the key is wrong."""
    try:
        return _fernet().decrypt(token)
    except (InvalidToken, ValueError) as exc:
        raise DecryptionError("stored attachment could not be decrypted") from exc


class DecryptionError(RuntimeError):
    """A stored guest field could not be decrypted with the current key."""


def encrypt_field(plain: Optional[str]) -> Optional[str]:
    """Encrypt one guest field for storage. An absent value stays absent."""
    if not plain:
        return None
    return encrypt_secret(plain)


def decrypt_field(token: Optional[str], fallback: Optional[str] = None) -> Optional[str]:
    """Decrypt one guest field, falling back to its plaintext column.

    Deliberately stricter than decrypt_secret: a value that will not decrypt
    raises instead of becoming empty. An empty cDocN filed with the police is
    worse than an error the host can see and act on.

    With no ciphertext the fallback is returned verbatim, ``None`` included, so
    a column that was never filled in still reads the way it always did.
    """
    if not token:
        return fallback
    try:
        return _fernet().decrypt(token.encode("ascii")).decode("utf-8")
    except (InvalidToken, ValueError) as exc:
        raise DecryptionError("stored guest document field could not be decrypted") from exc
