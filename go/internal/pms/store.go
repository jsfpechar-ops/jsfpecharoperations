package pms

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PGStore persists PMS state. Every owner-facing query filters on
// owner_user_id, so one owner cannot read or change another owner's rows.
// GetPropertyMapByExternal is the only exception: webhooks identify a property
// by its provider ID alone, and the caller checks OwnerUserID on the result.
type PGStore struct {
	Pool       *pgxpool.Pool
	ClaimToken string

	claimOnce sync.Once
	autoClaim string

	// beforeRecalcApartment is an unexported test hook invoked inside a pricing
	// recalculation transaction right before recalculating one apartment.
	beforeRecalcApartment func(ctx context.Context, apartmentID int64) error
}

func (s *PGStore) claimID() string {
	if s.ClaimToken != "" {
		return s.ClaimToken
	}
	s.claimOnce.Do(func() {
		var buf [8]byte
		_, _ = rand.Read(buf[:])
		s.autoClaim = "w-" + hex.EncodeToString(buf[:])
	})
	return s.autoClaim
}

var _ ProvisionStore = (*PGStore)(nil)

type WorkspaceRecord struct {
	OwnerUserID     int64
	Provider        string
	ExternalGroupID string
	CreatedAt       string
	UpdatedAt       string
}

type PropertyMapRecord struct {
	ApartmentID        int64
	OwnerUserID        int64
	Provider           string
	ExternalPropertyID string
	ExternalRoomTypeID string
	ExternalRatePlanID string
	ChatEnabled        bool
	Status             string
	LastSyncAt         *string
	LastError          string
	CreatedAt          string
	UpdatedAt          string
	ReconnectGen       int64
}

type RatePlanRecord struct {
	ID                 int64
	OwnerUserID        int64
	ApartmentID        int64
	Title              string
	Currency           string
	ExternalRatePlanID string
	BasePriceMinor     int64
	DefaultMinStay     int
	IsDefault          bool
	CreatedAt          string
	UpdatedAt          string
}

type CalendarDayRecord struct {
	ApartmentID  int64
	RatePlanID   int64
	Day          string
	Availability int
	PriceMinor   int64
	MinStay      int
	MaxStay      int
	CTA          bool
	CTD          bool
	StopSell     bool
	UpdatedAt    string
}

type RevisionLogRecord struct {
	RevisionID        string
	OwnerUserID       int64
	Provider          string
	ExternalBookingID string
	Status            string
	ReceivedAt        string
	AckedAt           *string
}

type ExternalSourceRecord struct {
	ReservationID      int64
	OwnerUserID        int64
	Provider           string
	ExternalBookingID  string
	OTAName            string
	OTAReservationCode string
	GuestCountryISO    string
	MessageThreadID    string
	CreatedAt          string
	UpdatedAt          string
}

type ARIOutboxItem struct {
	ID          int64
	OwnerUserID int64
	ApartmentID int64
	Kind        string
	PayloadJSON string
	State       string
	Attempts    int
	AvailableAt string
	ProcessedAt *string
	LastError   string
	CreatedAt   string
}

const propertyMapColumns = `apartment_id, owner_user_id, provider, external_property_id,
	external_room_type_id, external_rate_plan_id, chat_enabled, status, last_sync_at,
	last_error, created_at, updated_at, reconnect_gen`

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func scanPropertyMap(row pgx.Row) (PropertyMapRecord, error) {
	var r PropertyMapRecord
	err := row.Scan(&r.ApartmentID, &r.OwnerUserID, &r.Provider, &r.ExternalPropertyID,
		&r.ExternalRoomTypeID, &r.ExternalRatePlanID, &r.ChatEnabled, &r.Status,
		&r.LastSyncAt, &r.LastError, &r.CreatedAt, &r.UpdatedAt, &r.ReconnectGen)
	return r, notFound(err)
}

func (s *PGStore) GetWorkspace(ctx context.Context, ownerID int64, provider string) (WorkspaceRecord, error) {
	var r WorkspaceRecord
	err := s.Pool.QueryRow(ctx, `SELECT owner_user_id, provider, external_group_id, created_at, updated_at
		FROM pms_workspace WHERE owner_user_id = $1 AND provider = $2`, ownerID, provider).
		Scan(&r.OwnerUserID, &r.Provider, &r.ExternalGroupID, &r.CreatedAt, &r.UpdatedAt)
	return r, notFound(err)
}

func (s *PGStore) UpsertWorkspace(ctx context.Context, rec WorkspaceRecord) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO pms_workspace (owner_user_id, provider, external_group_id, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (owner_user_id) DO UPDATE SET provider = EXCLUDED.provider,
			external_group_id = EXCLUDED.external_group_id, updated_at = EXCLUDED.updated_at`,
		rec.OwnerUserID, rec.Provider, rec.ExternalGroupID, rec.CreatedAt, rec.UpdatedAt)
	return err
}

func (s *PGStore) GetPropertyMap(ctx context.Context, ownerID, apartmentID int64, provider string) (PropertyMapRecord, error) {
	return scanPropertyMap(s.Pool.QueryRow(ctx, `SELECT `+propertyMapColumns+`
		FROM pms_property_map WHERE owner_user_id = $1 AND apartment_id = $2 AND provider = $3`,
		ownerID, apartmentID, provider))
}

// GetPropertyMapByExternal is a webhook routing lookup with no owner in scope.
func (s *PGStore) GetPropertyMapByExternal(ctx context.Context, provider, externalPropertyID string) (PropertyMapRecord, error) {
	return scanPropertyMap(s.Pool.QueryRow(ctx, `SELECT `+propertyMapColumns+`
		FROM pms_property_map WHERE provider = $1 AND external_property_id = $2`,
		provider, externalPropertyID))
}

func (s *PGStore) UpsertPropertyMap(ctx context.Context, rec PropertyMapRecord) error {
	tag, err := s.Pool.Exec(ctx, `INSERT INTO pms_property_map (`+propertyMapColumns+`)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		ON CONFLICT (apartment_id) DO UPDATE SET provider = EXCLUDED.provider,
			external_property_id = EXCLUDED.external_property_id,
			external_room_type_id = EXCLUDED.external_room_type_id,
			external_rate_plan_id = EXCLUDED.external_rate_plan_id,
			chat_enabled = EXCLUDED.chat_enabled, status = EXCLUDED.status,
			last_sync_at = EXCLUDED.last_sync_at, last_error = EXCLUDED.last_error,
			updated_at = EXCLUDED.updated_at,
			reconnect_gen = GREATEST(pms_property_map.reconnect_gen, EXCLUDED.reconnect_gen)
		WHERE pms_property_map.owner_user_id = EXCLUDED.owner_user_id`,
		rec.ApartmentID, rec.OwnerUserID, rec.Provider, rec.ExternalPropertyID,
		rec.ExternalRoomTypeID, rec.ExternalRatePlanID, rec.ChatEnabled, rec.Status,
		rec.LastSyncAt, rec.LastError, rec.CreatedAt, rec.UpdatedAt, rec.ReconnectGen)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrForbidden
	}
	return nil
}

// UpsertDefaultRatePlan updates the apartment's default rate plan, or inserts it.
func (s *PGStore) UpsertDefaultRatePlan(ctx context.Context, rec RatePlanRecord) (int64, error) {
	args := []any{rec.OwnerUserID, rec.ApartmentID, rec.Title, rec.Currency,
		rec.ExternalRatePlanID, rec.BasePriceMinor, rec.DefaultMinStay, rec.UpdatedAt}
	var id int64
	err := s.Pool.QueryRow(ctx, `UPDATE property_rate_plan SET title = $3, currency = $4,
		external_rate_plan_id = $5, base_price_minor = $6, default_min_stay = $7, updated_at = $8
		WHERE owner_user_id = $1 AND apartment_id = $2 AND is_default RETURNING id`, args...).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = s.Pool.QueryRow(ctx, `INSERT INTO property_rate_plan (owner_user_id, apartment_id, title,
			currency, external_rate_plan_id, base_price_minor, default_min_stay, is_default, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, true, $8, $8) RETURNING id`, args...).Scan(&id)
	}
	return id, err
}

// UpsertCalendarDays writes days in one transaction. A day is skipped, and the
// call returns ErrForbidden, unless the apartment and rate plan belong to ownerID.
func (s *PGStore) UpsertCalendarDays(ctx context.Context, ownerID int64, days []CalendarDayRecord) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, d := range days {
		tag, err := tx.Exec(ctx, `INSERT INTO property_calendar_day (apartment_id, rate_plan_id, owner_user_id,
			day, availability, price_minor, min_stay, max_stay, cta, ctd, stop_sell, updated_at)
			SELECT $1::bigint, $2::bigint, $3::bigint, $4::text, $5::integer, $6::bigint, $7::integer,
				$8::integer, $9::boolean, $10::boolean, $11::boolean, $12::text
			WHERE EXISTS (SELECT 1 FROM pms_property_map WHERE apartment_id = $1::bigint AND owner_user_id = $3::bigint)
				AND EXISTS (SELECT 1 FROM property_rate_plan WHERE id = $2::bigint AND owner_user_id = $3::bigint)
			ON CONFLICT (apartment_id, rate_plan_id, day) DO UPDATE SET availability = EXCLUDED.availability,
				price_minor = EXCLUDED.price_minor, min_stay = EXCLUDED.min_stay, max_stay = EXCLUDED.max_stay,
				cta = EXCLUDED.cta, ctd = EXCLUDED.ctd, stop_sell = EXCLUDED.stop_sell,
				updated_at = EXCLUDED.updated_at
			WHERE property_calendar_day.owner_user_id = EXCLUDED.owner_user_id`,
			d.ApartmentID, d.RatePlanID, ownerID, d.Day, d.Availability, d.PriceMinor, d.MinStay,
			d.MaxStay, d.CTA, d.CTD, d.StopSell, d.UpdatedAt)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrForbidden
		}
	}
	return tx.Commit(ctx)
}

func (s *PGStore) IsRevisionAcked(ctx context.Context, ownerID int64, revisionID string) (bool, error) {
	var acked bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pms_revision_log
		WHERE owner_user_id = $1 AND revision_id = $2 AND acked_at IS NOT NULL)`, ownerID, revisionID).Scan(&acked)
	return acked, err
}

func (s *PGStore) RecordRevision(ctx context.Context, rec RevisionLogRecord) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO pms_revision_log (revision_id, owner_user_id, provider,
		external_booking_id, status, received_at, acked_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT (revision_id) DO NOTHING`,
		rec.RevisionID, rec.OwnerUserID, rec.Provider, rec.ExternalBookingID, rec.Status, rec.ReceivedAt, rec.AckedAt)
	return err
}

func (s *PGStore) MarkRevisionAcked(ctx context.Context, ownerID int64, revisionID, ackedAt string) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE pms_revision_log SET acked_at = $3
		WHERE owner_user_id = $1 AND revision_id = $2`, ownerID, revisionID, ackedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PGStore) GetExternalSourceByBooking(ctx context.Context, ownerID int64, provider, externalBookingID string) (ExternalSourceRecord, error) {
	var r ExternalSourceRecord
	err := s.Pool.QueryRow(ctx, `SELECT reservation_id, owner_user_id, provider, external_booking_id,
		ota_name, ota_reservation_code, guest_country_iso, message_thread_id, created_at, updated_at
		FROM reservation_external_source WHERE owner_user_id = $1 AND provider = $2 AND external_booking_id = $3`,
		ownerID, provider, externalBookingID).Scan(&r.ReservationID, &r.OwnerUserID, &r.Provider,
		&r.ExternalBookingID, &r.OTAName, &r.OTAReservationCode, &r.GuestCountryISO,
		&r.MessageThreadID, &r.CreatedAt, &r.UpdatedAt)
	return r, notFound(err)
}

func (s *PGStore) UpsertExternalSource(ctx context.Context, rec ExternalSourceRecord) error {
	tag, err := s.Pool.Exec(ctx, `INSERT INTO reservation_external_source (reservation_id, owner_user_id, provider,
		external_booking_id, ota_name, ota_reservation_code, guest_country_iso, message_thread_id, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (reservation_id) DO UPDATE SET provider = EXCLUDED.provider,
			external_booking_id = EXCLUDED.external_booking_id, ota_name = EXCLUDED.ota_name,
			ota_reservation_code = EXCLUDED.ota_reservation_code, guest_country_iso = EXCLUDED.guest_country_iso,
			message_thread_id = EXCLUDED.message_thread_id, updated_at = EXCLUDED.updated_at
		WHERE reservation_external_source.owner_user_id = EXCLUDED.owner_user_id`,
		rec.ReservationID, rec.OwnerUserID, rec.Provider, rec.ExternalBookingID, rec.OTAName,
		rec.OTAReservationCode, rec.GuestCountryISO, rec.MessageThreadID, rec.CreatedAt, rec.UpdatedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrForbidden
	}
	return nil
}

// EnqueueARIOutbox queues a push in state pending. It returns ErrNotFound when
// the apartment has no property map for ownerID.
func (s *PGStore) EnqueueARIOutbox(ctx context.Context, item ARIOutboxItem) (int64, error) {
	var id int64
	err := s.Pool.QueryRow(ctx, `INSERT INTO pms_ari_outbox (owner_user_id, apartment_id, kind,
		payload_json, available_at, created_at)
		SELECT $1::bigint, $2::bigint, $3::text, $4::text, $5::text, $5::text
		WHERE EXISTS (SELECT 1 FROM pms_property_map WHERE apartment_id = $2::bigint AND owner_user_id = $1::bigint)
		RETURNING id`, item.OwnerUserID, item.ApartmentID, item.Kind, item.PayloadJSON, item.AvailableAt).Scan(&id)
	return id, notFound(err)
}
