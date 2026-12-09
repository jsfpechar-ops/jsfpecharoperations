package pmscal

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

const providerChannex = "channex"

// Apartment is one property the signed-in workspace owns.
type Apartment struct {
	ID            int64
	Name          string
	CategoryID    int64
	CategoryTitle string
}

// DayState is the stored or submitted state of one night on the default rate plan.
type DayState struct {
	Availability int
	PriceMinor   int64
	MinStay      int
	CTA          bool
	CTD          bool
	StopSell     bool
}

// Mapping holds the provider IDs an outbox payload must carry.
type Mapping struct {
	PropertyID string
	RoomTypeID string
	RatePlanID string
}

// Window is the calendar state for one apartment over a date range.
type Window struct {
	RatePlanID int64
	Defaults   DayState
	Days       map[string]DayState
	Map        Mapping
	Pending    int
}

// OutboxRow is one pms_ari_outbox insert. Payload is a JSON array of provider updates.
type OutboxRow struct {
	Kind    string
	Payload string
}

// DayRow pairs one date with its merged DayState.
type DayRow struct {
	Date  string
	State DayState
}

// ARIWrite is one atomic save: per-date merged states, plus its outbox rows.
type ARIWrite struct {
	ApartmentID int64
	RatePlanID  int64
	Dates       []string
	Rows        []DayRow
	Day         DayState
	UpdatedAt   string
	Outbox      []OutboxRow
}

// TransactionalARIStore is optionally implemented by PGStore to lock existing
// calendar days FOR UPDATE and recompute the diff inside one transaction.
type TransactionalARIStore interface {
	ApplyARIEdit(ctx context.Context, ownerID int64, edit ARIEdit, stamp string) error
}

// CalendarStore is the persistence the calendar needs. Every method is scoped to one owner.
type CalendarStore interface {
	Apartments(ctx context.Context, ownerID int64) ([]Apartment, error)
	LoadWindow(ctx context.Context, ownerID, apartmentID int64, from, to string) (Window, error)
	SaveARIRange(ctx context.Context, ownerID int64, w ARIWrite) error
}

// PGStore implements CalendarStore on Postgres.
type PGStore struct {
	Pool *pgxpool.Pool
}

var _ CalendarStore = (*PGStore)(nil)

func (s *PGStore) Apartments(ctx context.Context, ownerID int64) ([]Apartment, error) {
	rows, err := s.Pool.Query(ctx, `SELECT a.id, a.internal_name, COALESCE(a.space_category_id, 0), COALESCE(c.title, '')
		FROM apartment a
		LEFT JOIN pms_space_category c ON c.id = a.space_category_id AND c.owner_user_id = a.owner_user_id
		WHERE a.owner_user_id = $1 AND a.archived_at IS NULL ORDER BY a.id`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Apartment
	for rows.Next() {
		var a Apartment
		if err := rows.Scan(&a.ID, &a.Name, &a.CategoryID, &a.CategoryTitle); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// LoadWindow returns pms.ErrNotFound when the apartment has no provider mapping or rate plan.
func (s *PGStore) LoadWindow(ctx context.Context, ownerID, apartmentID int64, from, to string) (Window, error) {
	win := Window{Days: map[string]DayState{}}
	err := s.Pool.QueryRow(ctx, `SELECT external_property_id, external_room_type_id, external_rate_plan_id
		FROM pms_property_map WHERE apartment_id = $1 AND owner_user_id = $2 AND provider = $3`,
		apartmentID, ownerID, providerChannex).Scan(&win.Map.PropertyID, &win.Map.RoomTypeID, &win.Map.RatePlanID)
	if errors.Is(err, pgx.ErrNoRows) {
		return win, pms.ErrNotFound
	}
	if err != nil {
		return win, err
	}
	err = s.Pool.QueryRow(ctx, `SELECT id, base_price_minor, default_min_stay FROM property_rate_plan
		WHERE apartment_id = $1 AND owner_user_id = $2 AND is_default ORDER BY id LIMIT 1`,
		apartmentID, ownerID).Scan(&win.RatePlanID, &win.Defaults.PriceMinor, &win.Defaults.MinStay)
	if errors.Is(err, pgx.ErrNoRows) {
		return win, pms.ErrNotFound
	}
	if err != nil {
		return win, err
	}
	win.Defaults.Availability = 1
	rows, err := s.Pool.Query(ctx, `SELECT day, availability, price_minor, min_stay, cta, ctd, stop_sell
		FROM property_calendar_day WHERE apartment_id = $1 AND owner_user_id = $2 AND rate_plan_id = $3
		AND day >= $4 AND day <= $5`, apartmentID, ownerID, win.RatePlanID, from, to)
	if err != nil {
		return win, err
	}
	defer rows.Close()
	for rows.Next() {
		var day string
		var d DayState
		if err := rows.Scan(&day, &d.Availability, &d.PriceMinor, &d.MinStay, &d.CTA, &d.CTD, &d.StopSell); err != nil {
			return win, err
		}
		win.Days[day] = d
	}
	if err := rows.Err(); err != nil {
		return win, err
	}
	err = s.Pool.QueryRow(ctx, `SELECT count(*) FROM pms_ari_outbox
		WHERE apartment_id = $1 AND owner_user_id = $2 AND state IN ('pending','pushing','failed')`,
		apartmentID, ownerID).Scan(&win.Pending)
	return win, err
}

// SaveARIRange upserts every date and inserts the outbox rows in one transaction.
// Nothing is written unless the apartment, rate plan and property map all belong to ownerID.
func (s *PGStore) SaveARIRange(ctx context.Context, ownerID int64, w ARIWrite) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rowsToWrite := w.Rows
	if len(rowsToWrite) == 0 {
		for _, d := range w.Dates {
			rowsToWrite = append(rowsToWrite, DayRow{Date: d, State: w.Day})
		}
	}
	for _, r := range rowsToWrite {
		tag, err := tx.Exec(ctx, `INSERT INTO property_calendar_day (apartment_id, rate_plan_id, owner_user_id,
			day, availability, price_minor, min_stay, cta, ctd, stop_sell, updated_at)
			SELECT $1::bigint, $2::bigint, $3::bigint, $4::text, $5::integer, $6::bigint, $7::integer,
				$8::boolean, $9::boolean, $10::boolean, $11::text
			WHERE EXISTS (SELECT 1 FROM apartment WHERE id = $1::bigint AND owner_user_id = $3::bigint)
				AND EXISTS (SELECT 1 FROM property_rate_plan WHERE id = $2::bigint AND owner_user_id = $3::bigint)
			ON CONFLICT (apartment_id, rate_plan_id, day) DO UPDATE SET availability = EXCLUDED.availability,
				price_minor = EXCLUDED.price_minor, min_stay = EXCLUDED.min_stay, cta = EXCLUDED.cta,
				ctd = EXCLUDED.ctd, stop_sell = EXCLUDED.stop_sell, updated_at = EXCLUDED.updated_at
			WHERE property_calendar_day.owner_user_id = EXCLUDED.owner_user_id`,
			w.ApartmentID, w.RatePlanID, ownerID, r.Date, r.State.Availability, r.State.PriceMinor, r.State.MinStay,
			r.State.CTA, r.State.CTD, r.State.StopSell, w.UpdatedAt)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return pms.ErrForbidden
		}
	}
	for _, row := range w.Outbox {
		tag, err := tx.Exec(ctx, `INSERT INTO pms_ari_outbox (owner_user_id, apartment_id, kind, payload_json,
			state, attempts, available_at, created_at)
			SELECT $1::bigint, $2::bigint, $3::text, $4::text, 'pending', 0, $5::text, $5::text
			WHERE EXISTS (SELECT 1 FROM pms_property_map WHERE apartment_id = $2::bigint AND owner_user_id = $1::bigint)`,
			ownerID, w.ApartmentID, row.Kind, row.Payload, w.UpdatedAt)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return pms.ErrNotFound
		}
	}
	return tx.Commit(ctx)
}

// ApplyARIEdit acquires the shared per-apartment inventory lock, loads current
// day rows FOR UPDATE, upserts merged manual-block/restriction states, and
// enqueues effective availability (accounting for active reservations!) plus
// partial restrictions inside ONE transaction.
func (s *PGStore) ApplyARIEdit(ctx context.Context, ownerID int64, edit ARIEdit, stamp string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := pms.LockApartmentInventoryTx(ctx, tx, edit.ApartmentID); err != nil {
		return err
	}

	win := Window{Days: map[string]DayState{}}
	err = tx.QueryRow(ctx, `SELECT external_property_id, external_room_type_id, external_rate_plan_id
		FROM pms_property_map WHERE apartment_id = $1 AND owner_user_id = $2 AND provider = $3 FOR UPDATE`,
		edit.ApartmentID, ownerID, providerChannex).Scan(&win.Map.PropertyID, &win.Map.RoomTypeID, &win.Map.RatePlanID)
	if errors.Is(err, pgx.ErrNoRows) {
		return pms.ErrNotFound
	}
	if err != nil {
		return err
	}
	err = tx.QueryRow(ctx, `SELECT id, base_price_minor, default_min_stay FROM property_rate_plan
		WHERE apartment_id = $1 AND owner_user_id = $2 AND is_default ORDER BY id LIMIT 1`,
		edit.ApartmentID, ownerID).Scan(&win.RatePlanID, &win.Defaults.PriceMinor, &win.Defaults.MinStay)
	if errors.Is(err, pgx.ErrNoRows) {
		return pms.ErrNotFound
	}
	if err != nil {
		return err
	}
	win.Defaults.Availability = 1
	rows, err := tx.Query(ctx, `SELECT day, availability, price_minor, min_stay, cta, ctd, stop_sell
		FROM property_calendar_day WHERE apartment_id = $1 AND owner_user_id = $2 AND rate_plan_id = $3
		AND day >= $4 AND day <= $5 FOR UPDATE`, edit.ApartmentID, ownerID, win.RatePlanID, edit.From, edit.To)
	if err != nil {
		return err
	}
	for rows.Next() {
		var day string
		var d DayState
		if err := rows.Scan(&day, &d.Availability, &d.PriceMinor, &d.MinStay, &d.CTA, &d.CTD, &d.StopSell); err != nil {
			rows.Close()
			return err
		}
		win.Days[day] = d
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	w, err := planARI(win, edit, stamp)
	if err != nil {
		return err
	}
	for _, r := range w.Rows {
		tag, err := tx.Exec(ctx, `INSERT INTO property_calendar_day (apartment_id, rate_plan_id, owner_user_id,
			day, availability, price_minor, min_stay, cta, ctd, stop_sell, updated_at)
			SELECT $1::bigint, $2::bigint, $3::bigint, $4::text, $5::integer, $6::bigint, $7::integer,
				$8::boolean, $9::boolean, $10::boolean, $11::text
			WHERE EXISTS (SELECT 1 FROM apartment WHERE id = $1::bigint AND owner_user_id = $3::bigint)
			ON CONFLICT (apartment_id, rate_plan_id, day) DO UPDATE SET availability = EXCLUDED.availability,
				price_minor = EXCLUDED.price_minor, min_stay = EXCLUDED.min_stay, cta = EXCLUDED.cta,
				ctd = EXCLUDED.ctd, stop_sell = EXCLUDED.stop_sell, updated_at = EXCLUDED.updated_at
			WHERE property_calendar_day.owner_user_id = EXCLUDED.owner_user_id`,
			w.ApartmentID, w.RatePlanID, ownerID, r.Date, r.State.Availability, r.State.PriceMinor, r.State.MinStay,
			r.State.CTA, r.State.CTD, r.State.StopSell, w.UpdatedAt)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return pms.ErrForbidden
		}
	}
	availChanged := false
	for _, row := range w.Outbox {
		if row.Kind == ariKindAvail {
			availChanged = true
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO pms_ari_outbox (owner_user_id, apartment_id, kind, payload_json,
			state, attempts, available_at, created_at)
			VALUES ($1, $2, $3, $4, 'pending', 0, $5, $5)`,
			ownerID, w.ApartmentID, row.Kind, row.Payload, w.UpdatedAt); err != nil {
			return err
		}
	}
	if availChanged {
		nowTime, err := time.Parse(time.RFC3339, stamp)
		if err != nil {
			nowTime = time.Now().UTC()
		}
		daySet := map[string]struct{}{}
		pms.CollectInclusiveRange(daySet, edit.From, edit.To, nowTime.UTC().Format(time.DateOnly))
		if err := pms.EnqueueEffectiveAvailabilityTx(ctx, tx, ownerID, edit.ApartmentID, providerChannex, daySet, nowTime); err != nil {
			return err
		}
	}
	if edit.PriceMajor != nil {
		nowTime, err := time.Parse(time.RFC3339, stamp)
		if err != nil {
			nowTime = time.Now().UTC()
		}
		dates := make([]string, 0, len(w.Rows))
		basePrices := make(map[string]int64, len(w.Rows))
		for _, r := range w.Rows {
			dates = append(dates, r.Date)
			basePrices[r.Date] = r.State.PriceMinor
		}
		if err := pms.PropagateDerivedRatePlansTx(ctx, tx, ownerID, edit.ApartmentID, win.RatePlanID, dates, basePrices, providerChannex, nowTime); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
