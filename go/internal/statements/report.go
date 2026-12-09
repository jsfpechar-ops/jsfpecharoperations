// Package statements builds the owner's monthly performance statement from
// owned, live reservations.
package statements

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/stayfee"
)

var ErrInvalidYearMonth = errors.New("statements: year_month must be YYYY-MM")

var monthRe = regexp.MustCompile(`^(\d{4})-(0[1-9]|1[0-2])$`)

// ChannelBreakdown is one booking source's share of booked nights in the month.
type ChannelBreakdown struct {
	Channel      string
	Stays        int
	Nights       int
	SharePercent float64
}

// MonthlyStatement is the owner's month. ApartmentID is nil when every owned apartment is included.
type MonthlyStatement struct {
	YearMonth                  string
	ApartmentID                *int64
	Apartments                 int
	DaysInMonth                int
	AvailableNights            int
	BookedNights               int
	OccupancyPercent           float64
	Channels                   []ChannelBreakdown
	StayFeeDueCZK              int64
	StayFeeCollectedCZK        int64
	StayFeeFilings             int
	StayFeeEstimatedApartments int
	UbyPortReportable          int
	UbyPortReported            int
	UbyPortCompliancePercent   float64
}

// GenerateMonthlyStatement reports one owner's month, optionally for one apartment.
func GenerateMonthlyStatement(ctx context.Context, pool *pgxpool.Pool, ownerID int64, yearMonth string, apartmentID *int64) (MonthlyStatement, error) {
	var ids []int64
	if apartmentID != nil {
		ids = []int64{*apartmentID}
	}
	st, err := GenerateMonthlyStatementForApartments(ctx, pool, ownerID, yearMonth, ids)
	if err != nil {
		return MonthlyStatement{}, err
	}
	st.ApartmentID = apartmentID
	return st, nil
}

// GenerateMonthlyStatementForApartments reports the month for the listed apartments.
// A nil list means every active apartment the owner has. A non-nil empty list means none.
func GenerateMonthlyStatementForApartments(ctx context.Context, pool *pgxpool.Pool, ownerID int64, yearMonth string, apartmentIDs []int64) (MonthlyStatement, error) {
	start, next, days, err := monthBounds(yearMonth)
	if err != nil {
		return MonthlyStatement{}, err
	}
	st := MonthlyStatement{YearMonth: yearMonth, DaysInMonth: days, Channels: []ChannelBreakdown{}}

	aptOrder := []int64{}
	rows, err := pool.Query(ctx, `SELECT id FROM apartment
		WHERE owner_user_id = $1 AND active = 1 AND archived_at IS NULL AND ($2::bigint[] IS NULL OR id = ANY($2::bigint[]))
		ORDER BY id`, ownerID, apartmentIDs)
	if err != nil {
		return MonthlyStatement{}, err
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return MonthlyStatement{}, err
		}
		aptOrder = append(aptOrder, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return MonthlyStatement{}, err
	}
	st.Apartments = len(aptOrder)
	st.AvailableNights = st.Apartments * days

	channels := map[string]*ChannelBreakdown{}
	rows, err = pool.Query(ctx, `SELECT x.channel, COUNT(*), SUM(x.n)
		FROM (
			SELECT COALESCE(NULLIF(TRIM(src.ota_name), ''), r.source) AS channel,
			       GREATEST(0, LEAST(r.date_to::date, $3::date) - GREATEST(r.date_from::date, $2::date)) AS n
			FROM reservation r
			JOIN apartment a ON a.id = r.apartment_id
			LEFT JOIN reservation_external_source src ON src.reservation_id = r.id
			WHERE a.owner_user_id = $1 AND a.active = 1 AND a.archived_at IS NULL
			  AND r.status = 'active' AND r.archived_at IS NULL AND r.source <> 'demo'
			  AND r.date_from::date < $3::date AND r.date_to::date > $2::date
			  AND ($4::bigint[] IS NULL OR a.id = ANY($4::bigint[]))
		) x
		WHERE x.n > 0
		GROUP BY x.channel`, ownerID, start, next, apartmentIDs)
	if err != nil {
		return MonthlyStatement{}, err
	}
	for rows.Next() {
		var nights, stays int64
		var source string
		if err := rows.Scan(&source, &stays, &nights); err != nil {
			rows.Close()
			return MonthlyStatement{}, err
		}
		cb := channels[source]
		if cb == nil {
			cb = &ChannelBreakdown{Channel: source}
			channels[source] = cb
		}
		cb.Stays += int(stays)
		cb.Nights += int(nights)
		st.BookedNights += int(nights)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return MonthlyStatement{}, err
	}
	st.OccupancyPercent = percent(int64(st.BookedNights), int64(st.AvailableNights))
	for _, cb := range channels {
		cb.SharePercent = percent(int64(cb.Nights), int64(st.BookedNights))
		st.Channels = append(st.Channels, *cb)
	}
	sort.Slice(st.Channels, func(i, j int) bool {
		if st.Channels[i].Nights != st.Channels[j].Nights {
			return st.Channels[i].Nights > st.Channels[j].Nights
		}
		return st.Channels[i].Channel < st.Channels[j].Channel
	})

	if err := loadStayFees(ctx, pool, yearMonth, start, days, aptOrder, &st); err != nil {
		return MonthlyStatement{}, err
	}
	if err := loadUbyPort(ctx, pool, ownerID, start, next, apartmentIDs, &st); err != nil {
		return MonthlyStatement{}, err
	}
	return st, nil
}

func statementDecrypter() stayfee.Decrypter {
	if keys, err := secure.LoadDataKeys(os.Getenv); err == nil && keys != nil {
		return stayfee.FernetDecrypter(keys)
	}
	return func(token string) (string, error) { return token, nil }
}

func loadStayFees(ctx context.Context, pool *pgxpool.Pool, yearMonth, startStr string, daysInMonth int, aptOrder []int64, st *MonthlyStatement) error {
	if len(aptOrder) == 0 {
		return nil
	}
	sealed := map[int64]bool{}
	rows, err := pool.Query(ctx, `SELECT apartment_id, total_due_czk, total_collected_czk FROM stay_fee_filing
		WHERE apartment_id = ANY($1::bigint[]) AND period_key = $2 AND superseded_at IS NULL`, aptOrder, yearMonth)
	if err != nil {
		return err
	}
	for rows.Next() {
		var aptID, due, collected int64
		if err := rows.Scan(&aptID, &due, &collected); err != nil {
			rows.Close()
			return err
		}
		sealed[aptID] = true
		st.StayFeeDueCZK += due
		st.StayFeeCollectedCZK += collected
		st.StayFeeFilings++
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	monthStart, _ := time.Parse(time.DateOnly, startStr)
	monthEnd := monthStart.AddDate(0, 0, daysInMonth-1)
	dec := statementDecrypter()
	for _, aptID := range aptOrder {
		if sealed[aptID] {
			continue
		}
		ap, err := stayfee.LoadApartment(ctx, pool, aptID)
		if err != nil {
			return err
		}
		if !stayfee.IsActive(ap) {
			continue
		}
		period, err := stayfee.PropertyPeriod(ctx, pool, dec, ap, monthStart, stayfee.Opts{
			LiveOnly:      true,
			Cadence:       "monthly",
			ScheduleToday: monthEnd,
		})
		if err != nil {
			return err
		}
		if period != nil && (period.TotalCZK > 0 || period.LiableNights > 0 || period.ExemptNights > 0) {
			st.StayFeeDueCZK += int64(period.TotalCZK)
			st.StayFeeEstimatedApartments++
		}
	}
	return nil
}

func loadUbyPort(ctx context.Context, pool *pgxpool.Pool, ownerID int64, start, next string, apartmentIDs []int64, st *MonthlyStatement) error {
	// Align with ubyport/sweep.go canonical reportability: exclude demo stays,
	// explicit not_required rows, and non-reportable Czech citizens (CZ/CZE)
	// unless already filed.
	var reportable, reported int64
	err := pool.QueryRow(ctx, `SELECT
		COUNT(g.id) FILTER (WHERE g.submit_state <> 'not_required'
			AND (g.submit_state IN ('sent', 'accepted') OR UPPER(COALESCE(g.nationality, '')) NOT IN ('CZ', 'CZE'))),
		COUNT(g.id) FILTER (WHERE g.submit_state IN ('sent', 'accepted'))
		FROM guest g
		JOIN reservation r ON r.id = g.reservation_id
		JOIN apartment a ON a.id = r.apartment_id
		WHERE a.owner_user_id = $1 AND a.active = 1 AND r.status = 'active' AND r.archived_at IS NULL
		  AND COALESCE(r.source, '') <> 'demo'
		  AND g.archived_at IS NULL
		  AND r.date_from::date < $3::date AND r.date_to::date > $2::date
		  AND ($4::bigint[] IS NULL OR a.id = ANY($4::bigint[]))`,
		ownerID, start, next, apartmentIDs).Scan(&reportable, &reported)
	if err != nil {
		return err
	}
	st.UbyPortReportable = int(reportable)
	st.UbyPortReported = int(reported)
	st.UbyPortCompliancePercent = percent(reported, reportable)
	return nil
}

func monthBounds(yearMonth string) (string, string, int, error) {
	m := monthRe.FindStringSubmatch(yearMonth)
	if m == nil {
		return "", "", 0, ErrInvalidYearMonth
	}
	y, _ := strconv.Atoi(m[1])
	mo, _ := strconv.Atoi(m[2])
	start := time.Date(y, time.Month(mo), 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 1, 0)
	days := int(end.Sub(start).Hours() / 24)
	return start.Format(time.DateOnly), end.Format(time.DateOnly), days, nil
}

func percent(part, whole int64) float64 {
	if whole <= 0 {
		return 0
	}
	return math.Round(float64(part)*1000/float64(whole)) / 10
}

func f1(v float64) string {
	return strconv.FormatFloat(v, 'f', 1, 64)
}

func neutralize(cell string) string {
	if cell == "" {
		return cell
	}
	switch cell[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + cell
	}
	return cell
}

// FormatCSV writes the statement as RFC 4180 CSV. Cells that a spreadsheet could read as a formula are prefixed with an apostrophe.
func FormatCSV(st MonthlyStatement) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	w.UseCRLF = true
	apt := "all"
	if st.ApartmentID != nil {
		apt = strconv.FormatInt(*st.ApartmentID, 10)
	}
	summary := func(key, value string) []string { return []string{"summary", key, value, "", ""} }
	rows := [][]string{
		{"section", "key", "value", "nights", "share_percent"},
		summary("year_month", st.YearMonth),
		summary("apartment_id", apt),
		summary("apartments", strconv.Itoa(st.Apartments)),
		summary("days_in_month", strconv.Itoa(st.DaysInMonth)),
		summary("available_nights", strconv.Itoa(st.AvailableNights)),
		summary("booked_nights", strconv.Itoa(st.BookedNights)),
		summary("occupancy_percent", f1(st.OccupancyPercent)),
		summary("stay_fee_due_czk", strconv.FormatInt(st.StayFeeDueCZK, 10)),
		summary("stay_fee_collected_czk", strconv.FormatInt(st.StayFeeCollectedCZK, 10)),
		summary("stay_fee_filings", strconv.Itoa(st.StayFeeFilings)),
		summary("stay_fee_estimated_apartments", strconv.Itoa(st.StayFeeEstimatedApartments)),
		summary("ubyport_reportable", strconv.Itoa(st.UbyPortReportable)),
		summary("ubyport_reported", strconv.Itoa(st.UbyPortReported)),
		summary("ubyport_compliance_percent", f1(st.UbyPortCompliancePercent)),
	}
	for _, c := range st.Channels {
		rows = append(rows, []string{"channel", c.Channel, strconv.Itoa(c.Stays), strconv.Itoa(c.Nights), f1(c.SharePercent)})
	}
	for _, row := range rows {
		clean := make([]string, len(row))
		for i, cell := range row {
			clean[i] = neutralize(cell)
		}
		if err := w.Write(clean); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
