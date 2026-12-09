package pms

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

var driftNow = time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)

type driftFakeProv struct {
	avail []AvailabilityUpdate
	err   error
}

func (p *driftFakeProv) ListBookingRevisionsFeed(context.Context, string) ([]BookingRevision, error) {
	return nil, nil
}

func (p *driftFakeProv) GetRestrictions(context.Context, string, string, string, []string) ([]RestrictionUpdate, error) {
	return nil, nil
}

func (p *driftFakeProv) GetAvailability(context.Context, string, string, string) ([]AvailabilityUpdate, error) {
	return p.avail, p.err
}

func driftRange(prop, rt, from, to string, avail int) AvailabilityUpdate {
	return AvailabilityUpdate{PropertyID: prop, RoomTypeID: rt, DateFrom: from, DateTo: to, Availability: avail}
}

func driftActiveMap(t *testing.T, pool *pgxpool.Pool, owner, apt int64, extProp, extRoomType string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `INSERT INTO pms_property_map (apartment_id, owner_user_id, provider,
		external_property_id, external_room_type_id, external_rate_plan_id, status, created_at, updated_at)
		VALUES ($1, $2, 'channex', $3, $4, 'rp-drift', 'active', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
		apt, owner, extProp, extRoomType); err != nil {
		t.Fatal(err)
	}
}

func driftOutboxPayloads(t *testing.T, pool *pgxpool.Pool, owner int64) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(),
		`SELECT payload_json FROM pms_ari_outbox WHERE owner_user_id = $1 ORDER BY id`, owner)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestReconcileARIDriftAlignedEnqueuesNothingPG(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	owner := m2Owner(t, pool, "drift-aligned-host")
	apt := m2Apartment(t, pool, owner, "drift-aligned-apt", nil)
	driftActiveMap(t, pool, owner, apt, "prop-aligned", "rt-aligned")
	prov := &driftFakeProv{avail: []AvailabilityUpdate{
		driftRange("prop-aligned", "rt-aligned", "2026-12-09", "2027-01-07", 1),
	}}

	rep, err := ReconcileARIDrift(ctx, pool, prov, "channex", driftNow, 0)
	if err != nil {
		t.Fatal(err)
	}
	if rep != (DriftReport{CheckedProperties: 1}) {
		t.Fatalf("report %+v, want only one checked property", rep)
	}
	if n := len(driftOutboxPayloads(t, pool, owner)); n != 0 {
		t.Fatalf("aligned apartment enqueued %d outbox rows, want 0", n)
	}
}

func TestReconcileARIDriftEnqueuesCorrectiveDayPG(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	owner := m2Owner(t, pool, "drift-day-host")
	apt := m2Apartment(t, pool, owner, "drift-day-apt", nil)
	driftActiveMap(t, pool, owner, apt, "prop-drift", "rt-drift")
	prov := &driftFakeProv{avail: []AvailabilityUpdate{
		driftRange("prop-drift", "rt-drift", "2026-12-09", "2027-01-07", 1),
		driftRange("prop-drift", "rt-drift", "2026-12-15", "2026-12-15", 0),
	}}

	rep, err := ReconcileARIDrift(ctx, pool, prov, "channex", driftNow, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := DriftReport{CheckedProperties: 1, DriftedDays: 1, EnqueuedPushes: 1}
	if rep != want {
		t.Fatalf("report %+v, want %+v", rep, want)
	}
	payloads := driftOutboxPayloads(t, pool, owner)
	if len(payloads) != 1 {
		t.Fatalf("enqueued %d outbox rows, want exactly 1", len(payloads))
	}
	var updates []AvailabilityUpdate
	if err := json.Unmarshal([]byte(payloads[0]), &updates); err != nil {
		t.Fatal(err)
	}
	if len(updates) != 1 {
		t.Fatalf("corrective payload has %d updates, want 1: %+v", len(updates), updates)
	}
	got := updates[0]
	if got.DateFrom != "2026-12-15" || got.Availability != 1 || got.RoomTypeID != "rt-drift" || got.PropertyID != "prop-drift" {
		t.Fatalf("corrective update %+v, want canonical availability 1 on 2026-12-15", got)
	}
}

func TestReconcileARIDriftCountsReadbackErrorsPG(t *testing.T) {
	pool := pmsTestPool(t)
	owner := m2Owner(t, pool, "drift-error-host")
	apt := m2Apartment(t, pool, owner, "drift-error-apt", nil)
	driftActiveMap(t, pool, owner, apt, "prop-error", "rt-error")
	prov := &driftFakeProv{err: context.DeadlineExceeded}

	rep, err := ReconcileARIDrift(context.Background(), pool, prov, "channex", driftNow, 7)
	if err != nil {
		t.Fatal(err)
	}
	if rep != (DriftReport{CheckedProperties: 1, Errors: 1}) {
		t.Fatalf("report %+v, want one checked property with one error", rep)
	}
	if n := len(driftOutboxPayloads(t, pool, owner)); n != 0 {
		t.Fatalf("unreachable readback enqueued %d outbox rows, want 0", n)
	}
}
