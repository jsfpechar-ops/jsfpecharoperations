package statements

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
)

func mkUser(t *testing.T, pool *pgxpool.Pool, name string) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ($1, 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`, name,
	).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func mkApt(t *testing.T, pool *pgxpool.Pool, owner int64, name string, rate int) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin,
		 uby_idub, uby_ws_user, uby_ws_password_enc, stay_fee_rate_czk, stay_fee_collect, lock_provider, lock_id, created_at)
		 VALUES ($1, $2, 1, $3, '111111', 'IDUB-' || $3, 'u', 'p', $4, 0, 'ttlock', 'lock-' || $3, '2026-01-01T00:00:00Z')
		 RETURNING id`, owner, name, fmt.Sprintf("stmt-%s-%d", name, owner), rate,
	).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func mkRes(t *testing.T, pool *pgxpool.Pool, apt int64, source, uid, from, to, status string) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, status, created_at, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $6, '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z') RETURNING id`,
		apt, source, uid, from, to, status,
	).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func mkGuest(t *testing.T, pool *pgxpool.Pool, res int64, submit string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO guest (reservation_id, is_lead, entered_by, submit_state, submit_attempts, created_at, updated_at)
		 VALUES ($1, 1, 'guest', $2, 0, '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z')`, res, submit,
	); err != nil {
		t.Fatal(err)
	}
}

// seedDecember builds two owned apartments and one foreign one. Expected totals are in the test below.
func seedDecember(t *testing.T, pool *pgxpool.Pool) (owner, aptA, aptB int64) {
	t.Helper()
	ctx := context.Background()
	owner = mkUser(t, pool, "owner-stmt@example.com")
	foreign := mkUser(t, pool, "foreign-stmt@example.com")
	aptA = mkApt(t, pool, owner, "A", 50)
	aptB = mkApt(t, pool, owner, "B", 40)
	aptC := mkApt(t, pool, foreign, "C", 999)

	r1 := mkRes(t, pool, aptA, "channex", "a-1", "2026-12-09", "2026-12-12", "active")
	r2 := mkRes(t, pool, aptA, "ical", "a-2", "2026-11-28", "2026-12-03", "active")
	r3 := mkRes(t, pool, aptA, "channex", "a-3", "2026-12-30", "2027-01-05", "active")
	mkRes(t, pool, aptA, "channex", "a-cancel", "2026-12-20", "2026-12-22", "cancelled")
	r4 := mkRes(t, pool, aptB, "direct", "b-1", "2026-12-01", "2026-12-04", "active")
	mkRes(t, pool, aptC, "channex", "c-1", "2026-12-09", "2026-12-19", "active")

	mkGuest(t, pool, r1, "sent")
	mkGuest(t, pool, r1, "pending")
	mkGuest(t, pool, r2, "sent")
	mkGuest(t, pool, r3, "pending")
	mkGuest(t, pool, r4, "sent")

	if _, err := pool.Exec(ctx, `INSERT INTO stay_fee_filing (apartment_id, period_key, cadence, rate_czk, liable_days, exempt_days,
		total_due_czk, total_collected_czk, created_at)
		VALUES ($1, '2026-12', 'monthly', 50, 7, 0, 1000, 600, '2026-12-31T00:00:00Z')`, aptA); err != nil {
		t.Fatal(err)
	}
	return owner, aptA, aptB
}

func TestGenerateMonthlyStatementPG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	owner, aptA, _ := seedDecember(t, pool)

	st, err := GenerateMonthlyStatement(ctx, pool, owner, "2026-12", nil)
	if err != nil {
		t.Fatal(err)
	}
	if st.Apartments != 2 || st.DaysInMonth != 31 || st.AvailableNights != 62 {
		t.Fatalf("capacity: %+v", st)
	}
	// A: 3 (Dec 9-11) + 2 (Dec 1-2) + 2 (Dec 30-31); B: 3 (Dec 1-3). Cancelled and foreign stays excluded.
	if st.BookedNights != 10 {
		t.Fatalf("booked nights clamped wrong: %d", st.BookedNights)
	}
	if st.OccupancyPercent != 16.1 {
		t.Fatalf("occupancy %v", st.OccupancyPercent)
	}
	if len(st.Channels) != 3 || st.Channels[0].Channel != "channex" || st.Channels[0].Nights != 5 || st.Channels[0].Stays != 2 || st.Channels[0].SharePercent != 50 {
		t.Fatalf("channel mix: %+v", st.Channels)
	}
	if st.Channels[1].Channel != "direct" || st.Channels[1].Nights != 3 || st.Channels[2].Channel != "ical" || st.Channels[2].Nights != 2 {
		t.Fatalf("channel order: %+v", st.Channels)
	}
	// A has a sealed filing (1000 due, 600 collected). B has no filing: estimate 3 nights x 40 CZK.
	if st.StayFeeDueCZK != 1120 || st.StayFeeCollectedCZK != 600 || st.StayFeeFilings != 1 || st.StayFeeEstimatedApartments != 1 {
		t.Fatalf("stay fee: %+v", st)
	}
	// Guests on counted stays only: 5 guests, 3 sent. The cancelled stay's guest is excluded.
	if st.UbyPortReportable != 5 || st.UbyPortReported != 3 || st.UbyPortCompliancePercent != 60 {
		t.Fatalf("ubyport: %+v", st)
	}

	one, err := GenerateMonthlyStatement(ctx, pool, owner, "2026-12", &aptA)
	if err != nil {
		t.Fatal(err)
	}
	if one.Apartments != 1 || one.AvailableNights != 31 || one.BookedNights != 7 || one.OccupancyPercent != 22.6 || one.ApartmentID == nil {
		t.Fatalf("single apartment: %+v", one)
	}
	if one.StayFeeDueCZK != 1000 || one.StayFeeEstimatedApartments != 0 {
		t.Fatalf("single apartment fee: %+v", one)
	}
}

func TestStatementTenantIsolationAndScope(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	owner, _, _ := seedDecember(t, pool)

	var foreign, foreignApt int64
	if err := pool.QueryRow(ctx, `SELECT id, owner_user_id FROM apartment WHERE internal_name = 'C'`).Scan(&foreignApt, &foreign); err != nil {
		t.Fatal(err)
	}
	other, err := GenerateMonthlyStatement(ctx, pool, foreign, "2026-12", nil)
	if err != nil {
		t.Fatal(err)
	}
	if other.Apartments != 1 || other.BookedNights != 10 {
		t.Fatalf("foreign owner sees only own C apartment (Dec 9-19 = 10 nights): %+v", other)
	}

	leak, err := GenerateMonthlyStatement(ctx, pool, owner, "2026-12", &foreignApt)
	if err != nil {
		t.Fatal(err)
	}
	if leak.Apartments != 0 || leak.BookedNights != 0 || leak.UbyPortReportable != 0 {
		t.Fatalf("cross-tenant apartment id leaked: %+v", leak)
	}

	none, err := GenerateMonthlyStatementForApartments(ctx, pool, owner, "2026-12", []int64{})
	if err != nil {
		t.Fatal(err)
	}
	if none.Apartments != 0 || none.BookedNights != 0 {
		t.Fatalf("empty scope must mean no properties: %+v", none)
	}
}

func TestStatementLeapFebruaryAndInvalidMonth(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	owner := mkUser(t, pool, "leap-owner@example.com")
	mkApt(t, pool, owner, "L", 0)

	st, err := GenerateMonthlyStatement(ctx, pool, owner, "2028-02", nil)
	if err != nil {
		t.Fatal(err)
	}
	if st.DaysInMonth != 29 || st.AvailableNights != 29 || st.OccupancyPercent != 0 {
		t.Fatalf("leap february: %+v", st)
	}
	for _, bad := range []string{"2026-13", "2026-00", "2026-2", "26-12", "2026-12-01", ""} {
		if _, err := GenerateMonthlyStatement(ctx, pool, owner, bad, nil); !errors.Is(err, ErrInvalidYearMonth) {
			t.Fatalf("%q accepted: %v", bad, err)
		}
	}
}

func TestFormatCSVRFC4180AndFormulaSafety(t *testing.T) {
	st := MonthlyStatement{
		YearMonth:  "2026-12",
		Apartments: 1, DaysInMonth: 31, AvailableNights: 31, BookedNights: 3, OccupancyPercent: 9.7,
		Channels: []ChannelBreakdown{
			{Channel: "=HYPERLINK(\"http://evil\")", Stays: 1, Nights: 3, SharePercent: 100},
			{Channel: "+1 555, \"quoted\"", Stays: 0, Nights: 0, SharePercent: 0},
			{Channel: "-2+3", Stays: 0, Nights: 0, SharePercent: 0},
			{Channel: "@sum", Stays: 0, Nights: 0, SharePercent: 0},
		},
	}
	raw, err := FormatCSV(st)
	if err != nil {
		t.Fatal(err)
	}
	records, err := csv.NewReader(bytes.NewReader(raw)).ReadAll()
	if err != nil {
		t.Fatalf("output is not valid CSV: %v", err)
	}
	if len(records) < 2 || records[0][0] != "section" {
		t.Fatalf("missing header: %v", records)
	}
	last := records[len(records)-4:]
	wantPrefix := []string{"'=HYPERLINK", "'+1 555, \"quoted\"", "'-2+3", "'@sum"}
	for i, rec := range last {
		if rec[0] != "channel" || !strings.HasPrefix(rec[1], wantPrefix[i]) {
			t.Fatalf("row %d not neutralized: %q", i, rec)
		}
	}
	if strings.Contains(string(raw), "\n") && !strings.Contains(string(raw), "\r\n") {
		t.Fatal("RFC 4180 requires CRLF line endings")
	}
}

// TestStatementPerGuestStayFeeExemptionAndRateChangePG covers Finding #9:
// unsealed period statements use the canonical per-guest stayfee calculator
// honoring guest count, minor/host exemptions, and dated stay_fee_rate changes.
func TestStatementPerGuestStayFeeExemptionAndRateChangePG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	owner := mkUser(t, pool, "stayfee-calc@example.com")
	apt := mkApt(t, pool, owner, "RateChange Flat", 30)

	// Schedule: 30 CZK from 2026-01-01, rising to 50 CZK on 2026-12-15.
	if _, err := pool.Exec(ctx, `INSERT INTO stay_fee_rate (apartment_id, effective_from, rate_czk, created_at)
		VALUES ($1, '2026-01-01', 30, '2026-01-01T00:00:00Z'),
		       ($1, '2026-12-15', 50, '2026-12-01T00:00:00Z')`, apt); err != nil {
		t.Fatal(err)
	}

	// Stay Dec 13 -> Dec 17 (4 counted nights: Dec 14 @30, Dec 15 @50, Dec 16 @50, Dec 17 @50 = 180 CZK per liable adult).
	res := mkRes(t, pool, apt, "channex", "rc-1", "2026-12-13", "2026-12-17", "active")
	// 3 guests: 2 liable adults (180 CZK each = 360 CZK) + 1 exempt minor (0 CZK).
	if _, err := pool.Exec(ctx, `INSERT INTO guest (reservation_id, is_lead, birth_date, nationality, entered_by, submit_state, submit_attempts, created_at, updated_at)
		VALUES ($1, 1, '01.05.1990', 'DEU', 'guest', 'sent', 1, '2026-12-10T00:00:00Z', '2026-12-10T00:00:00Z'),
		       ($1, 0, '01.07.1992', 'DEU', 'guest', 'sent', 1, '2026-12-10T00:00:00Z', '2026-12-10T00:00:00Z'),
		       ($1, 0, '01.03.2015', 'DEU', 'guest', 'sent', 1, '2026-12-10T00:00:00Z', '2026-12-10T00:00:00Z')`, res); err != nil {
		t.Fatal(err)
	}

	st, err := GenerateMonthlyStatement(ctx, pool, owner, "2026-12", &apt)
	if err != nil {
		t.Fatal(err)
	}
	if st.StayFeeDueCZK != 360 || st.StayFeeEstimatedApartments != 1 {
		t.Fatalf("per-guest stay fee due = %d (est apts=%d), want 360 (est apts=1)", st.StayFeeDueCZK, st.StayFeeEstimatedApartments)
	}
}
