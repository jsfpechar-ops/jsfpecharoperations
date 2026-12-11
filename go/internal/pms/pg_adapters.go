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
)

// Compile-time checks that PGStore satisfies the sync-side interfaces.
var (
	_ ARIQueue          = (*PGStore)(nil)
	_ ExceptionSink     = (*PGStore)(nil)
	_ VerifyingMapStore = (*PGStore)(nil)
	_ PropertyResolver  = (*PGStore)(nil)
	_ BookingWriter     = (*PGStore)(nil)
	_ UnmappedRecorder  = (*PGStore)(nil)
	_ UnmappedResolver  = (*PGStore)(nil)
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
		  AND EXISTS (
		    SELECT 1 FROM pms_property_map pm
		    WHERE pm.owner_user_id = o.owner_user_id AND pm.apartment_id = o.apartment_id
		      AND pm.status IN ('active', 'verifying')
		  )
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

// MarkPushing atomically claims pending rows with a unique per-worker claim
// token and durable lease so a crash cannot strand rows and an expired worker
// can never complete or reschedule a replacement worker's claim. A row is
// claimed only while its property map is still eligible (active or verifying)
// and was not updated after the list was read at listedAt.
func (s *PGStore) MarkPushing(ctx context.Context, ids []int64, listedAt time.Time) ([]int64, error) {
	lease := stamp(time.Now().Add(ariLeaseDuration))
	rows, err := s.Pool.Query(ctx, `UPDATE pms_ari_outbox o SET state = 'pushing', lease_until = $2, claimed_by = $3, claimed_reconnect_gen = pm.reconnect_gen
		FROM pms_property_map pm
		WHERE o.id = ANY($1) AND o.state = 'pending'
		  AND pm.owner_user_id = o.owner_user_id AND pm.apartment_id = o.apartment_id
		  AND pm.status IN ('active', 'verifying')
		  AND pm.updated_at <= $4
		RETURNING o.id`, ids, lease, s.claimID(), stamp(listedAt))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// RelocateOrphanedOutboxRows moves pending outbox rows whose apartment has no
// pms_property_map onto the canonical pooled sibling that does. Returns the
// number of rows moved. Safe to call repeatedly.
func (s *PGStore) RelocateOrphanedOutboxRows(ctx context.Context) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `WITH orphan AS (
  SELECT o.id, o.owner_user_id, o.apartment_id, c.external_property_id
    FROM pms_ari_outbox o
    JOIN apartment a ON a.id = o.apartment_id AND a.owner_user_id = o.owner_user_id
    JOIN pms_space_category c ON c.id = a.space_category_id
     AND c.owner_user_id = a.owner_user_id
   WHERE o.state = 'pending'
     AND NOT EXISTS (SELECT 1 FROM pms_property_map pm
                     WHERE pm.owner_user_id = o.owner_user_id
                       AND pm.apartment_id = o.apartment_id)
     AND c.external_property_id <> ''
), target AS (
  SELECT orphan.id, pm.apartment_id AS canonical_apt
    FROM orphan
    JOIN pms_property_map pm ON pm.owner_user_id = orphan.owner_user_id
     AND pm.external_property_id = orphan.external_property_id
   ORDER BY orphan.id, pm.apartment_id LIMIT 10000
)
UPDATE pms_ari_outbox SET apartment_id = target.canonical_apt
  FROM target WHERE pms_ari_outbox.id = target.id`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// MarkSynced persists the outcome of a claimed batch. The verifying->active
// promotion runs only when verified is true, i.e. a non-empty update reached the provider.
func (s *PGStore) MarkSynced(ctx context.Context, ids []int64, at time.Time, verified bool) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `UPDATE pms_ari_outbox SET state = 'synced', processed_at = $2, lease_until = '', claimed_by = '', last_error = ''
		WHERE id = ANY($1) AND state = 'pushing' AND claimed_by = $3`, ids, stamp(at), s.claimID())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 && len(ids) > 0 {
		return ErrNotFound
	}
	if !verified {
		return tx.Commit(ctx)
	}
	if _, err := tx.Exec(ctx, `UPDATE pms_property_map pm SET status = 'active', last_error = '', updated_at = $2
		WHERE pm.status = 'verifying' AND EXISTS (
		  SELECT 1 FROM pms_ari_outbox o
		  WHERE o.id = ANY($1) AND o.owner_user_id = pm.owner_user_id AND o.apartment_id = pm.apartment_id AND o.state = 'synced' AND o.claimed_reconnect_gen = pm.reconnect_gen
		)`, ids, stamp(at)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ReleaseStale returns claimed rows whose reconnect generation no longer matches
// the property map to pending at once, so the new generation picks them up.
func (s *PGStore) ReleaseStale(ctx context.Context, ids []int64) ([]int64, error) {
	rows, err := s.Pool.Query(ctx, `UPDATE pms_ari_outbox o SET state = 'pending', lease_until = '', claimed_by = ''
		WHERE o.id = ANY($1) AND o.state = 'pushing' AND o.claimed_by = $2
		  AND o.claimed_reconnect_gen <> (SELECT pm.reconnect_gen FROM pms_property_map pm
		    WHERE pm.owner_user_id = o.owner_user_id AND pm.apartment_id = o.apartment_id)
		RETURNING o.id`, ids, s.claimID())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

func (s *PGStore) Retry(ctx context.Context, id int64, attempts int, availableAt time.Time, lastError string) error {
	return outboxExec(ctx, s.Pool, `UPDATE pms_ari_outbox SET state = 'pending', attempts = $2,
		available_at = $3, lease_until = '', claimed_by = '', last_error = $4
		WHERE id = $1 AND state = 'pushing' AND claimed_by = $5`,
		id, attempts, stamp(availableAt), lastError, s.claimID())
}

func (s *PGStore) Fail(ctx context.Context, id int64, attempts int, lastError string) error {
	return outboxExec(ctx, s.Pool, `UPDATE pms_ari_outbox SET state = 'failed', attempts = $2,
		last_error = $3, lease_until = '', claimed_by = '', processed_at = $4
		WHERE id = $1 AND state = 'pushing' AND claimed_by = $5`,
		id, attempts, lastError, stamp(time.Now()), s.claimID())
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
	return PropertyRef{
		OwnerUserID:        rec.OwnerUserID,
		ApartmentID:        rec.ApartmentID,
		ExternalRoomTypeID: rec.ExternalRoomTypeID,
	}, true, nil
}

func (s *PGStore) RecordUnmappedRevision(ctx context.Context, provider string, rev BookingRevision, at time.Time) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO pms_unmapped_revision (revision_id, provider, external_property_id,
		external_booking_id, status, received_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (revision_id) DO NOTHING`,
		rev.ID, provider, rev.PropertyID, rev.BookingID, rev.Status, stamp(at))
	return err
}

func (s *PGStore) ListUnmappedRevisions(ctx context.Context, provider, externalPropertyID string) ([]string, error) {
	rows, err := s.Pool.Query(ctx, `SELECT revision_id FROM pms_unmapped_revision
		WHERE provider = $1 AND external_property_id = $2 AND resolved_at IS NULL
		ORDER BY received_at ASC, revision_id ASC`, provider, externalPropertyID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (s *PGStore) MarkUnmappedResolved(ctx context.Context, revisionID string, at time.Time) error {
	_, err := s.Pool.Exec(ctx, `UPDATE pms_unmapped_revision SET resolved_at = $2 WHERE revision_id = $1`, revisionID, stamp(at))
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

	// Serialize concurrent workers touching the same external booking AND the
	// same apartment inventory so booking ingestion and calendar edits never race.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`,
		fmt.Sprintf("%d:%s:%s", in.OwnerUserID, in.Provider, rev.BookingID)); err != nil {
		return err
	}
	if err := LockApartmentInventoryTx(ctx, tx, in.ApartmentID); err != nil {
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

	// Monotonic ordering guard using parsed UTC timestamps (not raw string comparison).
	// Missing provider timestamps never overwrite a known newer provider timestamp.
	revTime, hasRevTime := parseProviderTime(rev.InsertedAt)
	lastTime, hasLastTime := parseProviderTime(lastRevisionAt)
	if !isNew && hasLastTime && (!hasRevTime || revTime.Before(lastTime)) {
		_, err = tx.Exec(ctx, `INSERT INTO pms_revision_log (revision_id, owner_user_id, provider,
			external_booking_id, status, received_at, acked_at)
			VALUES ($1, $2, $3, $4, $5, $6, NULL) ON CONFLICT (revision_id) DO NOTHING`,
			rev.ID, in.OwnerUserID, in.Provider, rev.BookingID, "stale:"+rev.Status, now)
		if err != nil {
			return err
		}
		return tx.Commit(ctx)
	}

	// Acquire the shared per-guest filing advisory locks (matching ical.lockStayGuests
	// and ubyport.ClaimSendable) before checking in-flight submission claims and
	// submit_state IN ('sent', 'accepted').
	filedConflict := in.FiledConflict
	exceptionsToWrite := append([]ExceptionDraft{}, in.Exceptions...)
	if !isNew {
		if err := lockStayGuestsTx(ctx, tx, resID); err != nil {
			return err
		}
		// Expire stale submission claims (same 5-minute TTL as ubyport.ClaimSendable)
		// before checking for an active in-flight filing claim.
		cutoff := float64(nowTime.UnixNano())/1e9 - submissionClaimTTLSeconds
		if _, err := tx.Exec(ctx, `DELETE FROM public.submission_claim WHERE claimed_at < $1`, cutoff); err != nil {
			return err
		}
		var claimInFlight bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM public.guest g
			JOIN public.submission_claim sc ON sc.guest_id = g.id
			WHERE g.reservation_id = $1
		)`, resID).Scan(&claimInFlight); err != nil {
			return err
		}
		if claimInFlight {
			return ErrFilingClaimInFlight
		}
	}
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

	revStamp := lastRevisionAt
	if hasRevTime {
		revStamp = revTime.UTC().Format(time.RFC3339Nano)
	} else if revStamp == "" {
		revStamp = nowTime.UTC().Format(time.RFC3339Nano)
	}
	cancelledNow := false

	var spaceCatID *int64
	if err := tx.QueryRow(ctx, `SELECT space_category_id FROM apartment WHERE id = $1`, in.ApartmentID).Scan(&spaceCatID); err != nil {
		return err
	}

	poolInventory := false
	if spaceCatID != nil && !isCancel {
		var perr error
		poolInventory, perr = apartmentUsesPooledInventoryTx(ctx, tx, in.OwnerUserID, in.ApartmentID)
		if perr != nil {
			return perr
		}
	}

	switch {
	case isNew:
		targetAptID := in.ApartmentID
		assignState := "assigned"
		var assignedAt any = now
		if poolInventory {
			freeUnit, found, aerr := allocatePooledUnitTx(ctx, tx, in.OwnerUserID, *spaceCatID, rev.ArrivalDate, rev.DepartureDate, 0)
			if aerr != nil {
				return aerr
			}
			if found {
				targetAptID = freeUnit
			} else {
				assignState = "unassigned"
				assignedAt = nil
				exceptionsToWrite = append(exceptionsToWrite, ExceptionDraft{
					Code:     "pms_unit_unassigned",
					Severity: "warning",
					Detail:   "pooled booking held unassigned; no single physical unit free for full stay",
				})
			}
		}
		if !isCancel && assignState == "assigned" {
			overlaps, oerr := findLegacyICalOverlapsTx(ctx, tx, targetAptID, rev.ArrivalDate, rev.DepartureDate)
			if oerr != nil {
				return oerr
			}
			if len(overlaps) > 0 {
				exceptionsToWrite = append(exceptionsToWrite, ExceptionDraft{
					Code:     "pms_ical_overlap",
					Severity: "warning",
					Detail:   fmt.Sprintf("channex booking overlaps %d active legacy iCal stay(s)", len(overlaps)),
				})
			}
		}
		err = tx.QueryRow(ctx, `INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, summary,
			declared_guests, guest_email, phone_last4, status, space_category_id, unit_assignment_state, assigned_unit_at, created_at, updated_at)
			VALUES ($1, 'channex', $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $13) RETURNING id`,
			targetAptID, "channex:"+rev.BookingID, rev.ArrivalDate, rev.DepartureDate, rev.OTAName,
			guests, email, last4, status, spaceCatID, assignState, assignedAt, now).Scan(&resID)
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
		var curAptID int64
		var curAssignState string
		if err := tx.QueryRow(ctx, `SELECT apartment_id, unit_assignment_state FROM reservation WHERE id = $1`, resID).Scan(&curAptID, &curAssignState); err != nil {
			return err
		}
		nextAptID := curAptID
		nextAssignState := curAssignState
		if poolInventory {
			// Check whether the currently assigned unit still fits the amended dates cleanly.
			var hasConflict bool
			if curAssignState == "assigned" {
				if err := tx.QueryRow(ctx, `SELECT EXISTS (
					SELECT 1 FROM reservation other
					WHERE other.apartment_id = $1 AND other.id <> $2
					  AND other.unit_assignment_state = 'assigned'
					  AND other.status NOT IN ('cancelled', 'canceled') AND other.archived_at IS NULL
					  AND other.date_from < $4 AND other.date_to > $3
				) OR EXISTS (
					SELECT 1 FROM property_calendar_day pcd
					WHERE pcd.owner_user_id = $5 AND pcd.apartment_id = $1
					  AND pcd.availability = 0 AND pcd.day >= $3 AND pcd.day < $4
				)`, curAptID, resID, rev.ArrivalDate, rev.DepartureDate, in.OwnerUserID).Scan(&hasConflict); err != nil {
					return err
				}
			}
			if curAssignState != "assigned" || hasConflict {
				freeUnit, found, aerr := allocatePooledUnitTx(ctx, tx, in.OwnerUserID, *spaceCatID, rev.ArrivalDate, rev.DepartureDate, resID)
				if aerr != nil {
					return aerr
				}
				if found {
					nextAptID = freeUnit
					nextAssignState = "assigned"
				} else {
					nextAssignState = "unassigned"
					exceptionsToWrite = append(exceptionsToWrite, ExceptionDraft{
						Code:     "pms_unit_unassigned",
						Severity: "warning",
						Detail:   "amended pooled booking held unassigned; no single physical unit free for full stay",
					})
				}
			}
		}
		dateMoved := prevFrom != rev.ArrivalDate || prevTo != rev.DepartureDate
		if !isCancel && dateMoved && nextAssignState == "assigned" {
			overlaps, oerr := findLegacyICalOverlapsTx(ctx, tx, nextAptID, rev.ArrivalDate, rev.DepartureDate)
			if oerr != nil {
				return oerr
			}
			if len(overlaps) > 0 {
				exceptionsToWrite = append(exceptionsToWrite, ExceptionDraft{
					Code:     "pms_ical_overlap",
					Severity: "warning",
					Detail:   fmt.Sprintf("amended channex booking overlaps %d active legacy iCal stay(s)", len(overlaps)),
				})
			}
		}
		_, err = tx.Exec(ctx, `UPDATE reservation SET apartment_id = $2, date_from = $3, date_to = $4, summary = $5,
			declared_guests = $6, guest_email = COALESCE(NULLIF($7, ''), guest_email),
			phone_last4 = COALESCE(NULLIF($8, ''), phone_last4), status = $9,
			unit_assignment_state = $10, updated_at = $11
			WHERE id = $1`, resID, nextAptID, rev.ArrivalDate, rev.DepartureDate, rev.OTAName, guests, email, last4, status, nextAssignState, now)
		if err == nil {
			_, err = tx.Exec(ctx, `UPDATE reservation_external_source
				SET last_revision_id = $2, last_revision_at = $3,
				    guest_country_iso = COALESCE(NULLIF($4, ''), guest_country_iso), updated_at = $5
				WHERE reservation_id = $1`, resID, rev.ID, revStamp, country, now)
		}
		if err == nil {
			var threadApt any
			if nextAssignState == "assigned" {
				threadApt = nextAptID
			}
			_, err = tx.Exec(ctx, `UPDATE inbox_thread SET apartment_id = $2, updated_at = $3
				WHERE owner_user_id = $1 AND reservation_id = $4`,
				in.OwnerUserID, threadApt, now, resID)
		}
		if err == nil && isCancel && prevStatus != "cancelled" {
			cancelledNow = true
		}
	}
	if err != nil {
		return err
	}

	// Execute cancellation side effects (guest claim expiry, email cancellation,
	// audit, domain_outbox) INSIDE the same transaction BEFORE commit/ACK so a
	// crash can never leave an ACKed cancellation with live guest access.
	if cancelledNow {
		if err := expireOnCancelTx(ctx, tx, in.OwnerUserID, in.ApartmentID, resID, in.Provider, now); err != nil {
			return err
		}
	}

	// Recompute authoritative availability and enqueue ARI outbox atomically inside this tx.
	if !filedConflict {
		today := nowTime.UTC().Format(time.DateOnly)
		daySet := map[string]struct{}{}
		CollectNightRange(daySet, prevFrom, prevTo, today)
		CollectNightRange(daySet, rev.ArrivalDate, rev.DepartureDate, today)
		if err := EnqueueEffectiveAvailabilityTx(ctx, tx, in.OwnerUserID, in.ApartmentID, in.Provider, daySet, nowTime); err != nil {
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
	return tx.Commit(ctx)
}

// MarkPropertyMapError transitions an active/pending/paused property map to
// status='error' when the provider refuses credentials (HTTP 401/403).
// VerifyingPropertyMaps lists maps awaiting the ARI verification probe.
func (s *PGStore) VerifyingPropertyMaps(ctx context.Context) ([]PropertyMapRecord, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+propertyMapColumns+`
		FROM pms_property_map WHERE status = 'verifying' AND external_property_id <> ''
		ORDER BY apartment_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PropertyMapRecord
	for rows.Next() {
		rec, err := scanPropertyMap(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// MarkPropertyMapActiveGen promotes a verifying map only when the probe's
// generation is still current. A stale probe is a no-op.
func (s *PGStore) MarkPropertyMapActiveGen(ctx context.Context, ownerID, apartmentID, gen int64, at time.Time) error {
	_, err := s.Pool.Exec(ctx, `UPDATE pms_property_map
		SET status = 'active', last_error = '', updated_at = $4
		WHERE owner_user_id = $1 AND apartment_id = $2 AND status = 'verifying' AND reconnect_gen = $3`,
		ownerID, apartmentID, gen, stamp(at))
	return err
}

// MarkPropertyMapErrorGen moves a map to error only when the probe's generation
// is still current. It reports whether a row changed.
func (s *PGStore) MarkPropertyMapErrorGen(ctx context.Context, ownerID, apartmentID, gen int64, lastError string, at time.Time) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `UPDATE pms_property_map
		SET status = 'error', last_error = $4, updated_at = $5
		WHERE owner_user_id = $1 AND apartment_id = $2 AND reconnect_gen = $3
		  AND status IN ('pending', 'active', 'paused', 'verifying')`,
		ownerID, apartmentID, gen, lastError, stamp(at))
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func (s *PGStore) MarkPropertyMapError(ctx context.Context, ownerID, apartmentID int64, lastError string, at time.Time) error {
	_, err := s.Pool.Exec(ctx, `UPDATE pms_property_map
		SET status = 'error', last_error = $3, updated_at = $4
		WHERE owner_user_id = $1 AND apartment_id = $2
		  AND status IN ('pending', 'active', 'paused', 'verifying')`,
		ownerID, apartmentID, lastError, stamp(at))
	return err
}

// MarkPropertyMapErrorForOutbox moves the property map behind an outbox row to
// error only when that row's claimed_reconnect_gen still matches the map's
// current reconnect_gen. This closes the millisecond window between
// ReleaseStale and MarkPropertyMapError in the ARI push path: if a fresh
// reconnect has bumped reconnect_gen since the forbidden push was claimed, the
// demotion is a no-op. Reports whether the map was demoted.
func (s *PGStore) MarkPropertyMapErrorForOutbox(ctx context.Context, outboxID int64, lastError string, at time.Time) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `UPDATE pms_property_map pm
		SET status = 'error', last_error = $2, updated_at = $3
		FROM pms_ari_outbox o
		WHERE o.id = $1
		  AND pm.owner_user_id = o.owner_user_id
		  AND pm.apartment_id = o.apartment_id
		  AND pm.reconnect_gen = o.claimed_reconnect_gen
		  AND pm.status IN ('pending', 'active', 'paused', 'verifying')`,
		outboxID, lastError, stamp(at))
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func lockStayGuestsTx(ctx context.Context, tx pgx.Tx, reservationID int64) error {
	rows, err := tx.Query(ctx, `SELECT id FROM guest WHERE reservation_id = $1 ORDER BY id`, reservationID)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var gid int64
		if err := rows.Scan(&gid); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, gid)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, gid := range ids {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), $2)`, "guest", int32(gid)); err != nil {
			return err
		}
	}
	return nil
}

// expireOnCancelTx runs the exact claim-expiry, queued-email cancellation,
// audit, and domain_outbox stay.cancelled publication inside tx.
func expireOnCancelTx(ctx context.Context, tx pgx.Tx, ownerID, apartmentID, reservationID int64, provider, now string) error {
	if _, err := tx.Exec(ctx,
		`UPDATE reservation_claim SET token_hash = NULL, guest_access_locked_at = $1,
		   guest_access_reopened_at = NULL, updated_at = $1 WHERE reservation_id = $2`,
		now, reservationID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx,
		`UPDATE email_outbox SET state = 'failed', updated_at = $1
		  WHERE reservation_id = $2 AND state = 'queued'`,
		now, reservationID); err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]any{"apartment_id": apartmentID, "reservation_id": reservationID, "source": provider})
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO domain_outbox (owner_user_id, event_type, aggregate_kind, aggregate_id,
		   actor_type, grant_id, payload_json, state, attempts, available_at, created_at)
		 VALUES ($1, $2, 'reservation', $3, 'system', '', $4, 'pending', 0, $5, $5)`,
		ownerID, agentruntime.EventStayCancelled, reservationID, string(payload), now)
	return err
}

func parseProviderTime(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.000000",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}
