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

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/agentruntime"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ical"
)

// Compile-time checks that PGStore satisfies the sync-side interfaces.
var (
	_ ARIQueue         = (*PGStore)(nil)
	_ ExceptionSink    = (*PGStore)(nil)
	_ PropertyResolver = (*PGStore)(nil)
	_ BookingWriter    = (*PGStore)(nil)
	_ UnmappedRecorder = (*PGStore)(nil)
)

const ariLeaseDuration = 2 * time.Minute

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

func cleanContact(v string) string {
	if strings.Contains(v, "***") {
		return ""
	}
	return strings.TrimSpace(v)
}

func phoneLast4(raw string) string {
	cleaned := cleanContact(raw)
	if cleaned == "" {
		return ""
	}
	var digits []byte
	for i := 0; i < len(cleaned); i++ {
		if cleaned[i] >= '0' && cleaned[i] <= '9' {
			digits = append(digits, cleaned[i])
		}
	}
	if len(digits) < 4 {
		return string(digits)
	}
	return string(digits[len(digits)-4:])
}

func declaredGuests(rev BookingRevision) int {
	n := 0
	for _, r := range rev.Rooms {
		n += r.Occupancy.Adults + r.Occupancy.Children
	}
	return n
}

// Pending returns due pending ARI rows AND expired pushing leases in FIFO order,
// enforcing strict per-apartment FIFO ordering (never returning a newer row if
// an older non-synced row for that apartment is still delayed or leased).
func (s *PGStore) Pending(ctx context.Context, now time.Time, limit int) ([]ARIOutboxItem, error) {
	nowStr := stamp(now)
	// First reclaim any expired pushing leases whose worker died mid-flight.
	_, _ = s.Pool.Exec(ctx, `UPDATE pms_ari_outbox SET state = 'pending', lease_until = '', claimed_by = ''
		WHERE state = 'pushing' AND (lease_until = '' OR lease_until <= $1)`, nowStr)

	rows, err := s.Pool.Query(ctx, `SELECT o.id, o.owner_user_id, o.apartment_id, o.kind, o.payload_json, o.state,
		o.attempts, o.available_at, o.processed_at, o.last_error, o.created_at
		FROM pms_ari_outbox o
		WHERE o.state = 'pending' AND o.available_at <= $1
		  AND NOT EXISTS (
		    SELECT 1 FROM pms_ari_outbox older
		    WHERE older.apartment_id = o.apartment_id
		      AND older.id < o.id
		      AND (
		        older.state = 'pushing'
		        OR (older.state = 'pending' AND older.available_at > $1)
		      )
		  )
		ORDER BY o.id LIMIT $2`, nowStr, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ARIOutboxItem])
}

// MarkPushing atomically claims pending rows with a durable lease so a crash
// cannot strand rows permanently in 'pushing'.
func (s *PGStore) MarkPushing(ctx context.Context, ids []int64) ([]int64, error) {
	lease := stamp(time.Now().Add(ariLeaseDuration))
	rows, err := s.Pool.Query(ctx, `UPDATE pms_ari_outbox SET state = 'pushing', lease_until = $2, claimed_by = 'worker'
		WHERE id = ANY($1) AND state = 'pending' RETURNING id`, ids, lease)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

func (s *PGStore) MarkSynced(ctx context.Context, ids []int64, at time.Time) error {
	_, err := s.Pool.Exec(ctx, `UPDATE pms_ari_outbox SET state = 'synced', processed_at = $2, lease_until = '', claimed_by = '', last_error = ''
		WHERE id = ANY($1) AND state = 'pushing'`, ids, stamp(at))
	return err
}

func (s *PGStore) Retry(ctx context.Context, id int64, attempts int, availableAt time.Time, lastError string) error {
	return outboxExec(ctx, s.Pool, `UPDATE pms_ari_outbox SET state = 'pending', attempts = $2,
		available_at = $3, lease_until = '', claimed_by = '', last_error = $4 WHERE id = $1 AND state = 'pushing'`,
		id, attempts, stamp(availableAt), lastError)
}

func (s *PGStore) Fail(ctx context.Context, id int64, attempts int, lastError string) error {
	return outboxExec(ctx, s.Pool, `UPDATE pms_ari_outbox SET state = 'failed', attempts = $2,
		last_error = $3, lease_until = '', claimed_by = '', processed_at = $4 WHERE id = $1 AND state = 'pushing'`,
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

func (s *PGStore) RecordUnmappedRevision(ctx context.Context, provider string, rev BookingRevision, at time.Time) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO pms_unmapped_revision (revision_id, provider, external_property_id,
		external_booking_id, status, received_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (revision_id) DO NOTHING`,
		rev.ID, provider, rev.PropertyID, rev.BookingID, rev.Status, stamp(at))
	return err
}

func (s *PGStore) RaiseException(ctx context.Context, ownerUserID int64, code, severity, detail string) error {
	return insertException(ctx, s.Pool, ownerUserID, 0, 0, code, severity, detail)
}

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

// FindBooking reports whether the booking has a reservation and whether any
// guest on it has been filed (submit_state IN ('sent', 'accepted')).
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
		WHERE reservation_id = $1 AND submit_state IN ('sent', 'accepted'))`, rec.ReservationID).Scan(&filed)
	return ExistingBooking{Found: true, AlreadyFiledSent: filed}, err
}

// UpsertFromRevision commits booking locking, revision idempotency, monotonic
// revision ordering, UbyPort filed-stay protection, reservation mutation,
// authoritative availability recalculation + ARI outbox enqueue, stay_event,
// exceptions, and revision log inside ONE Postgres transaction.
func (s *PGStore) UpsertFromRevision(ctx context.Context, in BookingInput) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rev := in.Revision
	nowTime := time.Now().UTC()
	now := stamp(nowTime)

	// Serialize concurrent workers touching the same external booking.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`,
		fmt.Sprintf("%d:%s:%s", in.OwnerUserID, in.Provider, rev.BookingID)); err != nil {
		return err
	}

	// Idempotent local application separate from provider ACK: if this exact
	// revision_id was already recorded, do not re-apply mutations.
	var alreadyRecorded bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pms_revision_log WHERE revision_id = $1)`, rev.ID).Scan(&alreadyRecorded); err != nil {
		return err
	}
	if alreadyRecorded {
		return tx.Commit(ctx)
	}

	status := "active"
	isCancel := strings.EqualFold(rev.Status, "cancelled")
	if isCancel {
		status = "cancelled"
	}
	email := cleanContact(rev.Customer.Mail)
	country := cleanContact(rev.Customer.Country)
	last4 := phoneLast4(rev.Customer.Phone)
	guests := declaredGuests(rev)

	var (
		resID          int64
		prevFrom       string
		prevTo         string
		prevStatus     string
		lastRevisionAt string
	)
	err = tx.QueryRow(ctx, `SELECT src.reservation_id, r.date_from, r.date_to, r.status, src.last_revision_at
		FROM reservation_external_source src
		JOIN reservation r ON r.id = src.reservation_id
		WHERE src.owner_user_id = $1 AND src.provider = $2 AND src.external_booking_id = $3`,
		in.OwnerUserID, in.Provider, rev.BookingID).Scan(&resID, &prevFrom, &prevTo, &prevStatus, &lastRevisionAt)
	isNew := errors.Is(err, pgx.ErrNoRows)
	if err != nil && !isNew {
		return err
	}

	// Monotonic ordering guard: never let a stale older revision overwrite a
	// newer cancellation or date change.
	if !isNew && rev.InsertedAt != "" && lastRevisionAt != "" && rev.InsertedAt < lastRevisionAt {
		_, err = tx.Exec(ctx, `INSERT INTO pms_revision_log (revision_id, owner_user_id, provider,
			external_booking_id, status, received_at, acked_at)
			VALUES ($1, $2, $3, $4, $5, $6, NULL) ON CONFLICT (revision_id) DO NOTHING`,
			rev.ID, in.OwnerUserID, in.Provider, rev.BookingID, "stale:"+rev.Status, now)
		if err != nil {
			return err
		}
		return tx.Commit(ctx)
	}

	// Authoritative in-transaction UbyPort filed-stay check (both 'sent' and 'accepted').
	filedConflict := in.FiledConflict
	exceptionsToWrite := append([]ExceptionDraft{}, in.Exceptions...)
	if !isNew && !filedConflict && (isCancel || strings.EqualFold(rev.Status, "modified")) {
		var filed bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM public.guest
			WHERE reservation_id = $1 AND submit_state IN ('sent', 'accepted'))`, resID).Scan(&filed); err != nil {
			return err
		}
		if filed {
			filedConflict = true
			exceptionsToWrite = append(exceptionsToWrite, ExceptionDraft{
				Code: "pms_filed_stay_changed", Severity: "critical",
				Detail: "filed stay changed upstream, reservation left untouched",
			})
		}
	}

	revStamp := rev.InsertedAt
	if revStamp == "" {
		revStamp = now
	}
	cancelledNow := false

	switch {
	case isNew:
		err = tx.QueryRow(ctx, `INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, summary,
			declared_guests, guest_email, phone_last4, status, created_at, updated_at)
			VALUES ($1, 'channex', $2, $3, $4, $5, $6, $7, $8, $9, $10, $10) RETURNING id`,
			in.ApartmentID, "channex:"+rev.BookingID, rev.ArrivalDate, rev.DepartureDate, rev.OTAName,
			guests, email, last4, status, now).Scan(&resID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO reservation_external_source (reservation_id, owner_user_id, provider,
			external_booking_id, ota_name, ota_reservation_code, guest_country_iso, message_thread_id,
			last_revision_id, last_revision_at, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, '', $8, $9, $10, $10)`,
			resID, in.OwnerUserID, in.Provider, rev.BookingID, rev.OTAName, rev.OTAReservationCode, country,
			rev.ID, revStamp, now)
	case !filedConflict:
		_, err = tx.Exec(ctx, `UPDATE reservation SET date_from = $2, date_to = $3, summary = $4,
			declared_guests = $5, guest_email = COALESCE(NULLIF($6, ''), guest_email),
			phone_last4 = COALESCE(NULLIF($7, ''), phone_last4), status = $8, updated_at = $9
			WHERE id = $1`, resID, rev.ArrivalDate, rev.DepartureDate, rev.OTAName, guests, email, last4, status, now)
		if err == nil {
			_, err = tx.Exec(ctx, `UPDATE reservation_external_source
				SET last_revision_id = $2, last_revision_at = $3,
				    guest_country_iso = COALESCE(NULLIF($4, ''), guest_country_iso), updated_at = $5
				WHERE reservation_id = $1`, resID, rev.ID, revStamp, country, now)
		}
		if err == nil && isCancel && prevStatus != "cancelled" {
			cancelledNow = true
		}
	}
	if err != nil {
		return err
	}

	// Recompute authoritative availability and enqueue ARI outbox atomically inside this tx.
	if !filedConflict {
		if err := enqueueBookingAvailabilityTx(ctx, tx, in.OwnerUserID, in.ApartmentID, in.Provider,
			prevFrom, prevTo, rev.ArrivalDate, rev.DepartureDate, nowTime); err != nil {
			return err
		}
	}

	codes := make([]string, 0, len(exceptionsToWrite))
	for _, ex := range exceptionsToWrite {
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
	for _, ex := range exceptionsToWrite {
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
	if err := tx.Commit(ctx); err != nil {
		return err
	}

	// Reuse shared stay cancellation lifecycle outside the commit transaction.
	if cancelledNow {
		_ = ical.ExpireOnCancel(ctx, s.Pool, resID)
		_, _ = agentruntime.Publish(ctx, s.Pool, agentruntime.Event{
			OwnerUserID: in.OwnerUserID, EventType: agentruntime.EventStayCancelled,
			AggregateKind: "reservation", AggregateID: resID,
			ActorType: "system",
			Payload:   map[string]any{"apartment_id": in.ApartmentID, "reservation_id": resID, "source": in.Provider},
		}, nowTime)
	}
	return nil
}

// enqueueBookingAvailabilityTx recomputes canonical availability across every
// touched date >= today (accounting for all active reservations and manual
// calendar blocks) and inserts a compressed availability push into pms_ari_outbox.
func enqueueBookingAvailabilityTx(ctx context.Context, tx pgx.Tx, ownerID, apartmentID int64, provider, oldFrom, oldTo, newFrom, newTo string, now time.Time) error {
	var extPropID, extRoomTypeID string
	err := tx.QueryRow(ctx, `SELECT external_property_id, external_room_type_id
		FROM pms_property_map WHERE owner_user_id = $1 AND apartment_id = $2 AND provider = $3`,
		ownerID, apartmentID, provider).Scan(&extPropID, &extRoomTypeID)
	if errors.Is(err, pgx.ErrNoRows) || extPropID == "" || extRoomTypeID == "" {
		return nil
	}
	if err != nil {
		return err
	}

	today := now.UTC().Format(time.DateOnly)
	daySet := map[string]struct{}{}
	collectNights(daySet, oldFrom, oldTo, today)
	collectNights(daySet, newFrom, newTo, today)
	if len(daySet) == 0 {
		return nil
	}

	days := make([]string, 0, len(daySet))
	for d := range daySet {
		days = append(days, d)
	}
	// Sort chronologically so CompressAvailability merges runs.
	for i := 0; i < len(days); i++ {
		for j := i + 1; j < len(days); j++ {
			if days[j] < days[i] {
				days[i], days[j] = days[j], days[i]
			}
		}
	}

	var updates []AvailabilityUpdate
	for _, day := range days {
		var activeCount int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM reservation
			WHERE apartment_id = $1 AND status = 'active' AND archived_at IS NULL
			  AND date_from <= $2 AND date_to > $2`, apartmentID, day).Scan(&activeCount); err != nil {
			return err
		}
		var manuallyBlocked bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM property_calendar_day
			WHERE owner_user_id = $1 AND apartment_id = $2 AND day = $3 AND availability = 0)`,
			ownerID, apartmentID, day).Scan(&manuallyBlocked); err != nil {
			return err
		}
		avail := 1 - activeCount
		if manuallyBlocked || avail < 0 {
			avail = 0
		}
		updates = append(updates, AvailabilityUpdate{
			PropertyID: extPropID, RoomTypeID: extRoomTypeID,
			DateFrom: day, DateTo: day, Availability: avail,
		})
	}
	compressed := CompressAvailability(updates, today)
	if len(compressed) == 0 {
		return nil
	}
	payload, err := json.Marshal(compressed)
	if err != nil {
		return err
	}
	nowStr := stamp(now)
	_, err = tx.Exec(ctx, `INSERT INTO pms_ari_outbox (owner_user_id, apartment_id, kind, payload_json,
		state, attempts, available_at, processed_at, last_error, created_at)
		VALUES ($1, $2, 'availability', $3, 'pending', 0, $4, NULL, '', $4)`,
		ownerID, apartmentID, string(payload), nowStr)
	return err
}

func collectNights(dst map[string]struct{}, from, to, today string) {
	start, err1 := time.Parse(time.DateOnly, from)
	end, err2 := time.Parse(time.DateOnly, to)
	if err1 != nil || err2 != nil || !end.After(start) {
		return
	}
	for d := start; d.Before(end) && len(dst) < 400; d = d.AddDate(0, 0, 1) {
		iso := d.Format(time.DateOnly)
		if iso >= today {
			dst[iso] = struct{}{}
		}
	}
}
