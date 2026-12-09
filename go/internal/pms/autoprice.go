package pms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	_ "time/tzdata"
)

const (
	AutopricePresetMaxOccupancy = "max_occupancy"
	AutopricePresetBalanced     = "balanced"
	AutopricePresetMaxRate      = "max_rate"

	defaultSameDayCutoffHour = 18
	autopriceDateLayout      = "2006-01-02"
)

var pragueLocation = mustLoadLocation("Europe/Prague")

func mustLoadLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(fmt.Sprintf("pms: load location %s: %v", name, err))
	}
	return loc
}

type AutopriceConfig struct {
	FloorCZK          int
	BaseCZK           int
	CeilingCZK        int
	Preset            string
	SameDayCutoffHour int
}

// DayPricingContext describes one night. FreeRunNights is the length of the run of
// free nights that contains this night (0 when the night is booked). FreeRunBounded
// is true when that run is closed by a booked night on both sides.
type DayPricingContext struct {
	StayDate       time.Time
	Today          time.Time
	FreeRunNights  int
	FreeRunBounded bool
}

type DayPriceResult struct {
	StayDate string
	PriceCZK int
	MinStay  int
	Reasons  []string
}

type AutopriceARITarget struct {
	PropertyID string
	RatePlanID string
}

// ComputeDayPrice is deterministic and performs no I/O. The floor always wins over
// the ceiling, so an inverted config (ceiling below floor) resolves to the floor.
func ComputeDayPrice(cfg AutopriceConfig, ctx DayPricingContext) DayPriceResult {
	stay := civilDate(ctx.StayDate)
	lead := int(stay.Sub(civilDate(ctx.Today)) / (24 * time.Hour))

	factor := 1.0
	var adjustments []string
	add := func(label string, pct int) {
		if pct == 0 {
			return
		}
		adjustments = append(adjustments, fmt.Sprintf("%s %+d%%", label, pct))
		factor *= float64(100+pct) / 100
	}

	add(presetAdjustment(cfg.Preset))
	if wd := stay.Weekday(); wd == time.Friday || wd == time.Saturday {
		add("Weekend", 10)
	}
	add(czechPeakOrHolidayAdjustment(stay))
	add(lastMinuteAdjustment(lead))

	minStay := 1
	if ctx.FreeRunBounded && ctx.FreeRunNights >= 1 && ctx.FreeRunNights <= 2 {
		add("Gap", -15)
		minStay = ctx.FreeRunNights
	}
	if lead <= 3 {
		minStay = 1
	}

	floor := cfg.FloorCZK
	ceiling := cfg.CeilingCZK
	if ceiling < floor {
		ceiling = floor
	}
	price := int(math.Round(float64(cfg.BaseCZK) * factor))
	var clampLine string
	switch {
	case price < floor:
		price = floor
		clampLine = "Floor " + formatCZK(floor) + " applied"
	case price > ceiling:
		price = ceiling
		clampLine = "Ceiling " + formatCZK(ceiling) + " applied"
	default:
		clampLine = "Floor OK"
	}

	adjustmentLine := "No adjustments"
	if len(adjustments) > 0 {
		adjustmentLine = strings.Join(adjustments, ", ")
	}
	return DayPriceResult{
		StayDate: stay.Format(autopriceDateLayout),
		PriceCZK: price,
		MinStay:  minStay,
		Reasons:  []string{"Base " + formatCZK(cfg.BaseCZK), adjustmentLine, clampLine},
	}
}

func presetAdjustment(preset string) (string, int) {
	switch preset {
	case AutopricePresetMaxOccupancy:
		return "Preset max_occupancy", -8
	case AutopricePresetMaxRate:
		return "Preset max_rate", 10
	}
	return "Preset balanced", 0
}

func lastMinuteAdjustment(lead int) (string, int) {
	switch {
	case lead <= 3:
		return "Last-minute <=3d", -20
	case lead <= 7:
		return "Last-minute <=7d", -10
	case lead <= 14:
		return "Last-minute <=14d", -5
	}
	return "", 0
}

func czechPeakOrHolidayAdjustment(d time.Time) (string, int) {
	if d.Month() == time.December && d.Day() >= 24 {
		return "Christmas peak Dec 24-31", 15
	}
	if name, ok := czechPublicHoliday(d); ok {
		return "Holiday " + name, 10
	}
	return "", 0
}

var czechFixedHolidays = map[int]string{
	101:  "New Year's Day",
	501:  "Labour Day",
	508:  "Liberation Day",
	705:  "Cyril and Methodius Day",
	706:  "Jan Hus Day",
	928:  "St Wenceslas Day",
	1028: "Independence Day",
	1117: "Freedom and Democracy Day",
}

func czechPublicHoliday(d time.Time) (string, bool) {
	easter := easterSunday(d.Year())
	switch civilDate(d) {
	case easter.AddDate(0, 0, -2):
		return "Good Friday", true
	case easter.AddDate(0, 0, 1):
		return "Easter Monday", true
	}
	name, ok := czechFixedHolidays[int(d.Month())*100+d.Day()]
	return name, ok
}

// easterSunday uses the anonymous Gregorian algorithm (Meeus/Jones/Butcher).
func easterSunday(year int) time.Time {
	a := year % 19
	b := year / 100
	c := year % 100
	d := b / 4
	e := b % 4
	f := (b + 8) / 25
	g := (b - f + 1) / 3
	h := (19*a + b - d - g + 15) % 30
	i := c / 4
	k := c % 4
	l := (32 + 2*e + 2*i - h - k) % 7
	m := (a + 11*h + 22*l) / 451
	month := (h + l - 7*m + 114) / 31
	day := (h+l-7*m+114)%31 + 1
	return time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
}

// ShouldCloseSameDay reports whether same-day bookings for tonight are closed at
// nowPrague. An out-of-range cutoffHour falls back to the 18:00 default.
func ShouldCloseSameDay(nowPrague time.Time, cutoffHour int) bool {
	if cutoffHour < 0 || cutoffHour > 23 {
		cutoffHour = defaultSameDayCutoffHour
	}
	return nowPrague.In(pragueLocation).Hour() >= cutoffHour
}

// ChannelAdjustedPrice returns the gross price to list on a channel so that the host
// keeps at least netCZK after the channel takes channelCommissionPct of the gross.
func ChannelAdjustedPrice(netCZK int, channelCommissionPct float64) (int, error) {
	if netCZK < 0 {
		return 0, errors.New("autoprice: net price must not be negative")
	}
	if math.IsNaN(channelCommissionPct) || channelCommissionPct < 0 || channelCommissionPct >= 100 {
		return 0, fmt.Errorf("autoprice: channel commission %v%% is outside [0, 100)", channelCommissionPct)
	}
	gross := float64(netCZK) * 100 / (100 - channelCommissionPct)
	return int(math.Ceil(gross - 1e-9)), nil
}

// EnqueueAutopriceARI writes one restrictions push into pms_ari_outbox inside tx.
// It never calls Channex; the ARI worker pushes the row after the transaction commits.
// Rates are stored in minor units (haler), so each CZK price is multiplied by 100.
func EnqueueAutopriceARI(ctx context.Context, tx pgx.Tx, tenantID, apartmentID int64, target AutopriceARITarget, days []DayPriceResult, now time.Time) error {
	payload, err := autopriceRestrictionPayload(target, days, now)
	if err != nil || payload == nil {
		return err
	}
	return enqueueARIOutboxTx(ctx, tx, tenantID, apartmentID, ariKindRestr, payload, now)
}

func autopriceRestrictionPayload(target AutopriceARITarget, days []DayPriceResult, now time.Time) ([]byte, error) {
	if len(days) == 0 {
		return nil, nil
	}
	if target.PropertyID == "" || target.RatePlanID == "" {
		return nil, errors.New("autoprice: property and rate plan are required for ARI push")
	}
	updates := make([]RestrictionUpdate, 0, len(days))
	for _, d := range days {
		rate := int64(d.PriceCZK) * 100
		minStay := d.MinStay
		updates = append(updates, RestrictionUpdate{
			PropertyID:     target.PropertyID,
			RatePlanID:     target.RatePlanID,
			DateFrom:       d.StayDate,
			DateTo:         d.StayDate,
			Rate:           &rate,
			MinStayArrival: &minStay,
		})
	}
	sort.SliceStable(updates, func(i, j int) bool { return updates[i].DateFrom < updates[j].DateFrom })
	today := now.In(pragueLocation).Format(autopriceDateLayout)
	compressed := CompressRestrictions(updates, today)
	if len(compressed) == 0 {
		return nil, nil
	}
	return json.Marshal(compressed)
}

func civilDate(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func formatCZK(n int) string {
	sign := ""
	if n < 0 {
		sign = "-"
		n = -n
	}
	s := strconv.Itoa(n)
	var b strings.Builder
	b.WriteString(sign)
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}
