package pms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Compile-time checks that PGStore satisfies the sync-side interfaces.
var (
	_ ARIQueue         = (*PGStore)(nil)
	_ ExceptionSink    = (*PGStore)(nil)
	_ PropertyResolver = (*PGStore)(nil)
	_ BookingWriter    = (*PGStore)(nil)
)

// sqlExec is satisfied by *pgxpool.Pool and pgx.Tx.
type sqlExec interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// cleanContact drops masked provider values so "***" never reaches a stored column.
func cleanContact(v string) string {
	if strings.Contains(v, "***") {
		return ""
	}
	return v
}

func declaredGuests(rev BookingRevision) int {
	n := 0
	for _, r := range rev.Rooms {
		n += r.Occupancy.Adults + r.Occupancy.Children
	}
	return n
}

// Pending returns due pending ARI rows in FIFO (id) order.
func (s *PGStore) Pending(ctx context.Context, now time.Time, limit int) ([]ARIOutboxItem, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, owner_user_id, apartment_id, kind, payload_json, state,
		attempts, available_at, processed_at, last_error, created_at
		FROM pms_ari_outbox WHERE state = 'pending' AND available_at <= $1
		ORDER BY id LIMIT $2`, stamp(now), limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ARIOutboxItem])
}

// MarkPushing claims only rows still pending, so a row is never pushed twice.
func (s *PGStore) MarkPushing(ctx context.Context, ids []int64) ([]int64, error) {
	rows, err := s.Pool.Query(ctx, `UPDATE pms_ari_outbox SET state = 'pushing'
		WHERE id = ANY($1) AND state = 'pending' RETURNING id`, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

func (s *PGStore) MarkSynced(ctx context.Context, ids []int64, at time.Time) error {
	_, err := s.Pool.Exec(ctx, `UPDATE pms_ari_outbox SET state = 'synced', processed_at = $2, last_error = ''
		WHERE id = ANY($1) AND state = 'pushing'`, ids, stamp(at))
	return err
}

func (s *PGStore) Retry(ctx context.Context, id int64, attempts int, availableAt time.Time, lastError string) error {
	return outboxExec(ctx, s.Pool, `UPDATE pms_ari_outbox SET state = 'pending', attempts = $2,
		available_at = $3, last_error = $4 WHERE id = $1 AND state = 'pushing'`,
		id, attempts, stamp(availableAt), lastError)
}

func (s *PGStore) Fail(ctx context.Context, id int64, attempts int, lastError string) error {
	return outboxExec(ctx, s.Pool, `UPDATE pms_ari_outbox SET state = 'failed', attempts = $2,
		last_error = $3, processed_at = $4 WHERE id = $1 AND state = 'pushing'`,
		id, attempts, lastError, stamp(time.Now()))
}

func outboxExec(ctx context.Context, db sqlExec, sql string, args ...any) error {
	tag, err := db.Exec(ctx, sql, args...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PGStore) ResolveProperty(ctx context.Context, provider, externalPropertyID string) (PropertyRef, bool, error) {
	rec, err := s.GetPropertyMapByExternal(ctx, provider, externalPropertyID)
	if errors.Is(err, ErrNotFound) {
		return PropertyRef{}, false, nil
	}
	if err != nil {
		return PropertyRef{}, false, err
	}
	return PropertyRef{OwnerUserID: rec.OwnerUserID, ApartmentID: rec.ApartmentID}, true, nil
}

// RaiseException records an owner-level exception with no reservation attached.
func (s *PGStore) RaiseException(ctx context.Context, ownerUserID int64, code, severity, detail string) error {
	return insertException(ctx, s.Pool, ownerUserID, 0, 0, code, severity, detail)
}

// insertException dedupes on (owner, code, reservation) while the exception is open or snoozed.
func insertException(ctx context.Context, db sqlExec, owner, apartment, reservation int64, code, severity, detail string) error {
	dedupe := code
	if reservation != 0 {
		dedupe = fmt.Sprintf("%s:%d", code, reservation)
	}
	now := stamp(time.Now())
	_, err := db.Exec(ctx, `INSERT INTO agent_exception (owner_user_id, apartment_id, reservation_id, code,
		dedupe_key, state, severity, summary_cs, summary_en, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, 'open', $6, $7, $7, $8, $8)
		ON CONFLICT (owner_user_id, dedupe_key) WHERE state IN ('open', 'snoozed') DO NOTHING`,
		owner, nullID(apartment), nullID(reservation), code, dedupe, severity, detail, now)
	return err
}

func (s *PGStore) IsAcked(ctx context.Context, ownerUserID int64, revisionID string) (bool, error) {
	return s.IsRevisionAcked(ctx, ownerUserID, revisionID)
}

func (s *PGStore) MarkAcked(ctx context.Context, ownerUserID int64, revisionID string, at time.Time) error {
	return s.MarkRevisionAcked(ctx, ownerUserID, revisionID, stamp(at))
}

// FindBooking reports whether the booking has a reservation and whether any guest on it was filed.
func (s *PGStore) FindBooking(ctx context.Context, ownerUserID int64, provider, externalBookingID string) (ExistingBooking, error) {
	rec, err := s.GetExternalSourceByBooking(ctx, ownerUserID, provider, externalBookingID)
	if errors.Is(err, ErrNotFound) {
		return ExistingBooking{}, nil
	}
	if err != nil {
		return ExistingBooking{}, err
	}
	var filed bool
	err = s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM public.guest
		WHERE reservation_id = $1 AND submit_state = 'sent')`, rec.ReservationID).Scan(&filed)
	return ExistingBooking{Found: true, AlreadyFiledSent: filed}, err
}

// UpsertFromRevision commits the reservation, its external source, the stay event,
// exceptions and the revision log in one transaction. A filed conflict records the
// revision and exceptions but leaves the reservation row untouched.
func (s *PGStore) UpsertFromRevision(ctx context.Context, in BookingInput) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rev := in.Revision
	now := stamp(time.Now())
	status := "active"
	if strings.EqualFold(rev.Status, "cancelled") {
		status = "cancelled"
	}
	email := cleanContact(rev.Customer.Mail)
	country := cleanContact(rev.Customer.Country)
	guests := declaredGuests(rev)

	var resID int64
	err = tx.QueryRow(ctx, `SELECT reservation_id FROM reservation_external_source
		WHERE owner_user_id = $1 AND provider = $2 AND external_booking_id = $3`,
		in.OwnerUserID, in.Provider, rev.BookingID).Scan(&resID)
	isNew := errors.Is(err, pgx.ErrNoRows)
	if err != nil && !isNew {
		return err
	}
	switch {
	case isNew:
		err = tx.QueryRow(ctx, `INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, summary,
			declared_guests, guest_email, status, created_at, updated_at)
			VALUES ($1, 'channex', $2, $3, $4, $5, $6, $7, $8, $9, $9) RETURNING id`,
			in.ApartmentID, "channex:"+rev.BookingID, rev.ArrivalDate, rev.DepartureDate, rev.OTAName,
			guests, email, status, now).Scan(&resID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO reservation_external_source (reservation_id, owner_user_id, provider,
			external_booking_id, ota_name, ota_reservation_code, guest_country_iso, message_thread_id, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, '', $8, $8)`,
			resID, in.OwnerUserID, in.Provider, rev.BookingID, rev.OTAName, rev.OTAReservationCode, country, now)
	case !in.FiledConflict:
		_, err = tx.Exec(ctx, `UPDATE reservation SET date_from = $2, date_to = $3, summary = $4,
			declared_guests = $5, guest_email = COALESCE(NULLIF($6, ''), guest_email), status = $7, updated_at = $8
			WHERE id = $1`, resID, rev.ArrivalDate, rev.DepartureDate, rev.OTAName, guests, email, status, now)
	}
	if err != nil {
		return err
	}

	codes := make([]string, 0, len(in.Exceptions))
	for _, ex := range in.Exceptions {
		codes = append(codes, ex.Code)
	}
	if isNew || len(codes) > 0 {
		stage := "exception_raised"
		if isNew {
			stage = "created"
		}
		meta, err := json.Marshal(map[string]any{"foreign_guest": in.ForeignGuest, "country": country, "exceptions": codes})
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO stay_event (owner_user_id, apartment_id, reservation_id, stage,
			actor_type, grant_id, meta_json, occurred_at)
			VALUES ($1, $2, $3, $4, 'system', '', $5, $6)`,
			in.OwnerUserID, in.ApartmentID, resID, stage, string(meta), now)
		if err != nil {
			return err
		}
	}
	for _, ex := range in.Exceptions {
		if err := insertException(ctx, tx, in.OwnerUserID, in.ApartmentID, resID, ex.Code, ex.Severity, ex.Detail); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO pms_revision_log (revision_id, owner_user_id, provider,
		external_booking_id, status, received_at, acked_at)
		VALUES ($1, $2, $3, $4, $5, $6, NULL) ON CONFLICT (revision_id) DO NOTHING`,
		rev.ID, in.OwnerUserID, in.Provider, rev.BookingID, rev.Status, now)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
