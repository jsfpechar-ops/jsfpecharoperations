package pmscal

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

func TestCalendarDefaultsToMonthView(t *testing.T) {
	deps, spy := newTestDeps("ultra", connectedStore(), true)
	if rec := getCalendar(deps, "apartment_id=1&month=2026-12"); rec.Code != http.StatusOK {
		t.Fatalf("code=%d", rec.Code)
	}
	if spy.data.View != viewMonth {
		t.Fatalf("view = %q, want month", spy.data.View)
	}
	if len(spy.data.MonthCells) != 35 || spy.data.MonthCells[0].Date != "2026-11-30" || spy.data.MonthCells[34].Date != "2027-01-03" {
		t.Fatalf("month grid = %d cells from %q", len(spy.data.MonthCells), spy.data.MonthCells[0].Date)
	}
	if spy.data.MonthTitleKey != "pmscal.month.name.12" || spy.data.MonthPrev != "2026-11" || spy.data.MonthNext != "2027-01" {
		t.Fatalf("month nav wrong: key=%q prev=%q next=%q", spy.data.MonthTitleKey, spy.data.MonthPrev, spy.data.MonthNext)
	}
	if spy.data.Form.From != "2026-12-08" || spy.data.Form.To != "2026-12-08" {
		t.Fatalf("drawer default = %q..%q, want today 2026-12-08", spy.data.Form.From, spy.data.Form.To)
	}
}

func TestCalendarGanttViewParamAndWindow(t *testing.T) {
	deps, spy := newTestDeps("ultra", connectedStore(), true)
	if rec := getCalendar(deps, "apartment_id=1&view=gantt&start=2026-12-10"); rec.Code != http.StatusOK {
		t.Fatalf("code=%d", rec.Code)
	}
	if spy.data.View != viewGantt || spy.data.GanttDays != ganttWindowShort || len(spy.data.TimelineDays) != 14 {
		t.Fatalf("gantt default: view=%q days=%d timeline=%d", spy.data.View, spy.data.GanttDays, len(spy.data.TimelineDays))
	}
	if len(spy.data.MonthCells) != 0 {
		t.Fatalf("gantt must not render the month grid")
	}
	if rec := getCalendar(deps, "apartment_id=1&view=gantt&days=30&start=2026-12-10"); rec.Code != http.StatusOK {
		t.Fatalf("code=%d", rec.Code)
	}
	if spy.data.GanttDays != ganttWindowLong || len(spy.data.TimelineDays) != 30 || spy.data.PrevStart != "2026-11-10" || spy.data.NextStart != "2027-01-09" {
		t.Fatalf("30 day window: days=%d timeline=%d prev=%q next=%q", spy.data.GanttDays, len(spy.data.TimelineDays), spy.data.PrevStart, spy.data.NextStart)
	}
}

func TestCalendarViewPreferenceCookies(t *testing.T) {
	deps, spy := newTestDeps("ultra", connectedStore(), true)
	rec := getCalendar(deps, "apartment_id=1&view=gantt")
	if !strings.Contains(strings.Join(rec.Header().Values("Set-Cookie"), ";"), calViewCookie+"=gantt") {
		t.Fatalf("view=gantt must set the %s preference cookie", calViewCookie)
	}
	req := httptest.NewRequest(http.MethodGet, "/calendar", nil)
	req.AddCookie(&http.Cookie{Name: calViewCookie, Value: viewGantt})
	req.AddCookie(&http.Cookie{Name: calAptCookie, Value: "1"})
	CalendarPageHandler(deps).ServeHTTP(httptest.NewRecorder(), req)
	if spy.data.View != viewGantt || spy.data.ApartmentID != 1 {
		t.Fatalf("remembered prefs: view=%q apt=%d, want gantt and 1", spy.data.View, spy.data.ApartmentID)
	}
	req = httptest.NewRequest(http.MethodGet, "/calendar?view=month", nil)
	req.AddCookie(&http.Cookie{Name: calViewCookie, Value: viewGantt})
	CalendarPageHandler(deps).ServeHTTP(httptest.NewRecorder(), req)
	if spy.data.View != viewMonth {
		t.Fatalf("explicit view=month must beat the saved gantt preference, got %q", spy.data.View)
	}
}

func TestMonthBoundsCoversWholeWeeks(t *testing.T) {
	first := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	start, end := monthBounds(first)
	if start.Format(time.DateOnly) != "2026-11-30" || end.Format(time.DateOnly) != "2027-01-03" {
		t.Fatalf("bounds = %s..%s", start.Format(time.DateOnly), end.Format(time.DateOnly))
	}
	feb := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	start, end = monthBounds(feb)
	if start.Weekday() != time.Monday || end.Weekday() != time.Sunday || int(end.Sub(start).Hours()/24)+1 != 35 {
		t.Fatalf("Feb 2026 bounds = %s..%s", start.Format(time.DateOnly), end.Format(time.DateOnly))
	}
}

func planTestWindow() Window {
	return Window{
		RatePlanID: 5,
		Defaults:   DayState{Availability: 1, PriceMinor: 240000, MinStay: 2},
		Days:       map[string]DayState{},
		Map:        Mapping{PropertyID: "prop-1", RoomTypeID: "rt-1", RatePlanID: "rp-1"},
	}
}

func priceEdit(from, to string, days *[7]bool) ARIEdit {
	price := int64(2000)
	return ARIEdit{ApartmentID: 1, From: from, To: to, PriceMajor: &price, Weekdays: days}
}

func decodeRestrictionUpdates(t *testing.T, payload string) []pms.RestrictionUpdate {
	t.Helper()
	var upd []pms.RestrictionUpdate
	if err := json.Unmarshal([]byte(payload), &upd); err != nil {
		t.Fatalf("restriction payload %q: %v", payload, err)
	}
	return upd
}

func TestPlanARIWeekdayFilterWritesOnlySelectedNights(t *testing.T) {
	days, key := parseWeekdays("weekdays")
	if key != "" {
		t.Fatalf("weekdays preset rejected: %q", key)
	}
	write, err := planARI(planTestWindow(), priceEdit("2026-12-07", "2026-12-13", days), "2026-12-08T12:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"2026-12-07", "2026-12-08", "2026-12-09", "2026-12-10"}
	if strings.Join(write.Dates, ",") != strings.Join(want, ",") || len(write.Rows) != 4 {
		t.Fatalf("Mon-Thu dates = %v, want %v", write.Dates, want)
	}
	if len(write.Outbox) != 1 {
		t.Fatalf("outbox rows = %d, want 1", len(write.Outbox))
	}
	upd := decodeRestrictionUpdates(t, write.Outbox[0].Payload)
	if len(upd) != 1 || upd[0].DateFrom != "2026-12-07" || upd[0].DateTo != "2026-12-10" {
		t.Fatalf("Mon-Thu outbox = %+v, want one run 2026-12-07..2026-12-10", upd)
	}
}

func TestPlanARIWeekendFilterSplitsOutboxRuns(t *testing.T) {
	days, _ := parseWeekdays("weekend")
	write, err := planARI(planTestWindow(), priceEdit("2026-12-07", "2026-12-20", days), "2026-12-08T12:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(write.Dates) != 6 || write.Dates[0] != "2026-12-11" || write.Dates[5] != "2026-12-20" {
		t.Fatalf("Fri-Sun dates = %v", write.Dates)
	}
	upd := decodeRestrictionUpdates(t, write.Outbox[0].Payload)
	if len(upd) != 2 {
		t.Fatalf("outbox runs = %+v, want two runs (one per weekend)", upd)
	}
	if upd[0].DateFrom != "2026-12-11" || upd[0].DateTo != "2026-12-13" || upd[1].DateFrom != "2026-12-18" || upd[1].DateTo != "2026-12-20" {
		t.Fatalf("weekend runs = %+v", upd)
	}
}

func TestPlanARIWeekdayFilterAllDaysKeepsSingleRun(t *testing.T) {
	write, err := planARI(planTestWindow(), priceEdit("2026-12-07", "2026-12-13", nil), "2026-12-08T12:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(write.Dates) != 7 {
		t.Fatalf("dates = %d, want 7", len(write.Dates))
	}
	upd := decodeRestrictionUpdates(t, write.Outbox[0].Payload)
	if len(upd) != 1 || upd[0].DateFrom != "2026-12-07" || upd[0].DateTo != "2026-12-13" {
		t.Fatalf("all-days outbox = %+v", upd)
	}
}

func TestPlanARI30PlusDayRangeIsOneOutboxRun(t *testing.T) {
	write, err := planARI(planTestWindow(), priceEdit("2026-12-01", "2027-02-28", nil), "2026-12-08T12:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(write.Rows) != 90 || len(write.Dates) != 90 {
		t.Fatalf("rows = %d dates = %d, want 90 nights", len(write.Rows), len(write.Dates))
	}
	upd := decodeRestrictionUpdates(t, write.Outbox[0].Payload)
	if len(upd) != 1 || upd[0].DateFrom != "2026-12-01" || upd[0].DateTo != "2027-02-28" || upd[0].Rate == nil || *upd[0].Rate != 200000 {
		t.Fatalf("90-night outbox = %+v", upd)
	}
}

func TestPlanARIWeekendAcross30DaysSplitsPerWeekend(t *testing.T) {
	days, _ := parseWeekdays("weekend")
	write, err := planARI(planTestWindow(), priceEdit("2026-12-01", "2026-12-31", days), "2026-12-08T12:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(write.Rows) != 12 {
		t.Fatalf("weekend nights in December 2026 = %d, want 12", len(write.Rows))
	}
	if n := len(decodeRestrictionUpdates(t, write.Outbox[0].Payload)); n != 4 {
		t.Fatalf("runs = %d, want 4 weekend runs", n)
	}
}

func TestARIWeekdayFilterValidation(t *testing.T) {
	st := connectedStore()
	deps, spy := newTestDeps("ultra", st, true)
	form := validForm("2026-12-14", "2026-12-14")
	form.Set("days", "weekend")
	if rec := postARI(deps, "1", form); rec.Code != http.StatusBadRequest || spy.data.ErrorKey != "pmscal.error.no_days" || len(st.saved) != 0 {
		t.Fatalf("Monday-only weekend edit: code=%d key=%q saved=%d", rec.Code, spy.data.ErrorKey, len(st.saved))
	}
	form = validForm("2026-12-14", "2026-12-14")
	form.Set("days", "fridays-only")
	if rec := postARI(deps, "1", form); rec.Code != http.StatusBadRequest || spy.data.ErrorKey != "pmscal.error.days" || len(st.saved) != 0 {
		t.Fatalf("unknown day filter: code=%d key=%q saved=%d", rec.Code, spy.data.ErrorKey, len(st.saved))
	}
}

func TestARIAccepts30DayWeekendRange(t *testing.T) {
	st := connectedStore()
	deps, _ := newTestDeps("ultra", st, true)
	form := validForm("2026-12-08", "2027-01-07")
	form.Set("days", "weekend")
	rec := postARI(deps, "1", form)
	if rec.Code != http.StatusSeeOther || len(st.saved) != 1 {
		t.Fatalf("30-day weekend range: code=%d saved=%d, want 303 and one write", rec.Code, len(st.saved))
	}
	if len(st.saved[0].Dates) != 12 {
		t.Fatalf("weekend nights written = %d, want 12 for 2026-12-08..2027-01-07", len(st.saved[0].Dates))
	}
}

func TestGanttDaysClamp_1_to_365(t *testing.T) {
	cases := map[string]int{
		"":     ganttWindowShort,
		"abc":  ganttWindowShort,
		"0":    1,
		"1":    1,
		"30":   30,
		"90":   90,
		"365":  365,
		"9999": 365,
		"-4":   1,
	}
	for raw, want := range cases {
		if got := ganttDays(raw); got != want {
			t.Errorf("ganttDays(%q) = %d, want %d", raw, got, want)
		}
	}
}

func TestCalendarGantt365WindowHasOneColumnPerDay(t *testing.T) {
	deps, spy := newTestDeps("ultra", connectedStore(), true)
	if rec := getCalendar(deps, "apartment_id=1&view=gantt&days=365&start=2026-01-01"); rec.Code != http.StatusOK {
		t.Fatalf("code=%d", rec.Code)
	}
	if spy.data.GanttDays != 365 || len(spy.data.TimelineDays) != 365 {
		t.Fatalf("365 window: days=%d timeline=%d", spy.data.GanttDays, len(spy.data.TimelineDays))
	}
}

func TestCalendarWeekViewRendersOneMondayFirstRow(t *testing.T) {
	deps, spy := newTestDeps("ultra", connectedStore(), true)
	if rec := getCalendar(deps, "apartment_id=1&view=week&start=2026-12-10"); rec.Code != http.StatusOK {
		t.Fatalf("code=%d", rec.Code)
	}
	if spy.data.View != viewWeek {
		t.Fatalf("view = %q, want week", spy.data.View)
	}
	if len(spy.data.CalWeeks) != 1 || len(spy.data.CalWeeks[0]) != 7 {
		t.Fatalf("week rows = %d, want one row of seven days", len(spy.data.CalWeeks))
	}
	if first := spy.data.CalWeeks[0][0]; first.Date != "2026-12-07" || first.IsOther {
		t.Fatalf("week starts %q (other=%v), want Monday 2026-12-07 in the week", first.Date, first.IsOther)
	}
	if spy.data.WeekPrev != "2026-11-30" || spy.data.WeekNext != "2026-12-14" {
		t.Fatalf("week nav prev=%q next=%q, want 2026-11-30 and 2026-12-14", spy.data.WeekPrev, spy.data.WeekNext)
	}
}

func TestCalendarYearViewRendersTwelveMiniMonths(t *testing.T) {
	deps, spy := newTestDeps("ultra", connectedStore(), true)
	if rec := getCalendar(deps, "apartment_id=1&view=year&year=2026"); rec.Code != http.StatusOK {
		t.Fatalf("code=%d", rec.Code)
	}
	if spy.data.View != viewYear || spy.data.Year != 2026 || spy.data.YearPrev != 2025 || spy.data.YearNext != 2027 {
		t.Fatalf("year nav: view=%q year=%d prev=%d next=%d", spy.data.View, spy.data.Year, spy.data.YearPrev, spy.data.YearNext)
	}
	if len(spy.data.YearMonths) != 12 {
		t.Fatalf("mini months = %d, want 12", len(spy.data.YearMonths))
	}
	jan := spy.data.YearMonths[0]
	if jan.TitleKey != "pmscal.month.name.1" || jan.Month != "2026-01" {
		t.Fatalf("january = %q / %q", jan.TitleKey, jan.Month)
	}
	if first := jan.Weeks[0][0]; first.Date != "2025-12-29" || !first.IsOther {
		t.Fatalf("january grid starts %q (other=%v), want Monday 2025-12-29 shaded", first.Date, first.IsOther)
	}
	for _, m := range spy.data.YearMonths {
		for _, w := range m.Weeks {
			if len(w) != 7 {
				t.Fatalf("%s has a week of %d days", m.Month, len(w))
			}
		}
	}
}
