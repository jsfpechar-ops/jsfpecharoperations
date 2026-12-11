package pmscal

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

func TestCalendarGetRendersWindowForOwnedApartment(t *testing.T) {
	deps, spy := newTestDeps("ultra", connectedStore(), true)
	rec := getCalendar(deps, "apartment_id=1&month=2026-12")
	if rec.Code != http.StatusOK || spy.status != http.StatusOK {
		t.Fatalf("status = %d / %d, want 200", rec.Code, spy.status)
	}
	if len(spy.data.Days) != 35 || spy.data.Days[0].Date != "2026-11-30" {
		t.Fatalf("days = %d starting %q, want the 35-day Mon-Sun grid from 2026-11-30", len(spy.data.Days), spy.data.Days[0].Date)
	}
	if spy.data.Days[0].PriceMajor != 2400 {
		t.Fatalf("price major = %d, want 2400", spy.data.Days[0].PriceMajor)
	}
}

func TestCalendarCrossTenantAndNonUltraAre404(t *testing.T) {
	deps, _ := newTestDeps("ultra", connectedStore(), true)
	if rec := getCalendar(deps, "apartment_id=99"); rec.Code != http.StatusNotFound {
		t.Fatalf("GET cross-tenant = %d, want 404", rec.Code)
	}
	st := connectedStore()
	if rec := postARI(mustDeps(t, st, "ultra"), "99", validForm("2026-12-10", "2026-12-10")); rec.Code != http.StatusNotFound || len(st.saved) != 0 {
		t.Fatalf("POST cross-tenant = %d saved=%d, want 404 and no write", rec.Code, len(st.saved))
	}
	for _, plan := range []string{"standard", "max"} {
		deps, _ := newTestDeps(plan, connectedStore(), true)
		if rec := getCalendar(deps, ""); rec.Code != http.StatusNotFound {
			t.Fatalf("GET plan %s = %d, want 404", plan, rec.Code)
		}
		if rec := postARI(deps, "1", validForm("2026-12-10", "2026-12-10")); rec.Code != http.StatusNotFound {
			t.Fatalf("POST plan %s = %d, want 404", plan, rec.Code)
		}
	}
}

func mustDeps(t *testing.T, st *fakeStore, plan string) CalendarDeps {
	t.Helper()
	deps, _ := newTestDeps(plan, st, true)
	return deps
}

func TestARISaveRejectsMissingCSRF(t *testing.T) {
	st := connectedStore()
	deps, _ := newTestDeps("ultra", st, false)
	if rec := postARI(deps, "1", validForm("2026-12-10", "2026-12-10")); rec.Code != http.StatusForbidden || len(st.saved) != 0 {
		t.Fatalf("CSRF = %d saved=%d, want 403 and no write", rec.Code, len(st.saved))
	}
}

func TestARIValidationRejectsBadRanges(t *testing.T) {
	cases := map[string]struct{ from, to, key string }{
		"past date":      {"2026-12-01", "2026-12-05", "pmscal.error.past"},
		"reversed range": {"2026-12-12", "2026-12-10", "pmscal.error.order"},
		"over 365 days":  {"2026-12-08", "2027-12-09", "pmscal.error.range"},
		"bad date":       {"2026-13-40", "2026-12-10", "pmscal.error.date"},
	}
	for name, c := range cases {
		st := connectedStore()
		deps, spy := newTestDeps("ultra", st, true)
		rec := postARI(deps, "1", validForm(c.from, c.to))
		if rec.Code != http.StatusBadRequest || spy.data.ErrorKey != c.key || len(st.saved) != 0 {
			t.Fatalf("%s: code=%d key=%q saved=%d", name, rec.Code, spy.data.ErrorKey, len(st.saved))
		}
	}
}

func TestARIAccepts365DayRange(t *testing.T) {
	st := connectedStore()
	deps, _ := newTestDeps("ultra", st, true)
	rec := postARI(deps, "1", validForm("2026-12-08", "2027-12-08"))
	if rec.Code != http.StatusSeeOther || len(st.saved) != 1 {
		t.Fatalf("365-day range: code=%d saved=%d, want 303 and one write", rec.Code, len(st.saved))
	}
}

func TestARIUnconnectedApartmentIs409(t *testing.T) {
	st := connectedStore()
	st.winErr = pms.ErrNotFound
	deps, spy := newTestDeps("ultra", st, true)
	rec := postARI(deps, "1", validForm("2026-12-10", "2026-12-10"))
	if rec.Code != http.StatusConflict || spy.data.ErrorKey != "pmscal.error.not_connected" || len(st.saved) != 0 {
		t.Fatalf("unconnected: code=%d key=%q saved=%d", rec.Code, spy.data.ErrorKey, len(st.saved))
	}
}

func decodeRestrictions(t *testing.T, payload string) pms.RestrictionUpdate {
	t.Helper()
	var upd []pms.RestrictionUpdate
	if err := json.Unmarshal([]byte(payload), &upd); err != nil || len(upd) != 1 {
		t.Fatalf("restriction payload %q: %v", payload, err)
	}
	return upd[0]
}

func TestPriceOnlyEditEnqueuesPartialRestrictionsOnly(t *testing.T) {
	st := connectedStore()
	st.win.Defaults.PriceMinor = 200000
	deps, _ := newTestDeps("ultra", st, true)
	rec := postARI(deps, "1", validForm("2026-12-10", "2026-12-12"))
	if rec.Code != http.StatusSeeOther || len(st.saved) != 1 {
		t.Fatalf("code=%d saved=%d", rec.Code, len(st.saved))
	}
	rows := st.saved[0].Outbox
	if len(rows) != 1 || rows[0].Kind != ariKindRestr {
		t.Fatalf("outbox = %+v, want one restrictions row and no availability row", rows)
	}
	upd := decodeRestrictions(t, rows[0].Payload)
	if upd.Rate == nil || *upd.Rate != 240000 {
		t.Fatalf("rate = %v, want 240000 minor units", upd.Rate)
	}
	if upd.MinStayArrival != nil || upd.MinStayThrough != nil || upd.MaxStay != nil ||
		upd.ClosedToArrival != nil || upd.ClosedToDeparture != nil || upd.StopSell != nil {
		t.Fatalf("untouched restriction fields must stay nil: %+v", upd)
	}
	if upd.DateFrom != "2026-12-10" || upd.DateTo != "2026-12-12" || upd.RatePlanID != "rp-1" {
		t.Fatalf("range or rate plan wrong: %+v", upd)
	}
}

func TestBlockDatesEnqueuesAvailabilityOnly(t *testing.T) {
	st := connectedStore()
	st.win.Defaults.PriceMinor = 240000
	deps, _ := newTestDeps("ultra", st, true)
	form := validForm("2026-12-10", "2026-12-11")
	form.Set("availability_mode", "blocked")
	if rec := postARI(deps, "1", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("code=%d", rec.Code)
	}
	rows := st.saved[0].Outbox
	if len(rows) != 1 || rows[0].Kind != ariKindAvail {
		t.Fatalf("outbox = %+v, want one availability row and no restrictions row", rows)
	}
	var upd []pms.AvailabilityUpdate
	if err := json.Unmarshal([]byte(rows[0].Payload), &upd); err != nil || len(upd) != 1 || upd[0].Availability != 0 {
		t.Fatalf("availability payload %q: %v", rows[0].Payload, err)
	}
	if upd[0].PropertyID != "prop-1" || upd[0].RoomTypeID != "rt-1" || upd[0].DateFrom != "2026-12-10" {
		t.Fatalf("availability ids wrong: %+v", upd[0])
	}
	if st.saved[0].Day.PriceMinor != 240000 {
		t.Fatalf("day price = %d, want unchanged 240000", st.saved[0].Day.PriceMinor)
	}
}

func TestNoChangeWritesCalendarWithoutOutbox(t *testing.T) {
	st := connectedStore()
	deps, _ := newTestDeps("ultra", st, true)
	form := validForm("2026-12-10", "2026-12-10")
	form.Set("price_major", "2400")
	if rec := postARI(deps, "1", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("code=%d", rec.Code)
	}
	if n := len(st.saved[0].Outbox); n != 0 {
		t.Fatalf("outbox rows = %d, want 0 for an unchanged save", n)
	}
}

func TestCalendarI18nParityCopyAndTemplate(t *testing.T) {
	var cat map[string]map[string]string
	if err := json.Unmarshal(calendarI18nJSON, &cat); err != nil {
		t.Fatal(err)
	}
	cs, en := cat["cs"], cat["en"]
	if len(cs) == 0 || len(cs) != len(en) {
		t.Fatalf("catalog sizes cs=%d en=%d", len(cs), len(en))
	}
	for k, v := range cs {
		if _, ok := en[k]; !ok {
			t.Fatalf("key %q missing in en", k)
		}
		if strings.ContainsAny(v+en[k], "\u2014\u2013") {
			t.Fatalf("key %q contains an em or en dash", k)
		}
	}
	for _, key := range []string{"pmscal.error.past", "pmscal.error.order", "pmscal.error.range", "pmscal.error.date", "pmscal.error.price", "pmscal.error.min_stay", "pmscal.error.mode", "pmscal.error.not_connected", "pmscal.notice.saved"} {
		if _, ok := en[key]; !ok {
			t.Fatalf("handler key %q missing", key)
		}
	}
	checkNoRawStyling(t, "templates/calendar.tmpl")
	checkNoRawStyling(t, "../../../../static/pms-calendar.css")
	for _, m := range regexp.MustCompile(`\{\{t "([^"]+)"`).FindAllStringSubmatch(readFile(t, "templates/calendar.tmpl"), -1) {
		if _, ok := cs[m[1]]; !ok {
			t.Fatalf("template key %q missing in cs", m[1])
		}
	}
}

func TestCalendarDesignSystemInvariants(t *testing.T) {
	src := readFile(t, "templates/calendar.tmpl")
	if !strings.Contains(src, `{{define "calendar.head"}}<link rel="stylesheet" href="/static/dashboard-calendar.css`) || !strings.Contains(src, `<link rel="stylesheet" href="/static/pms-calendar.css`) {
		t.Error("calendar.head must load the production dashboard-calendar.css and pms-calendar.css")
	}
	if strings.Contains(src, "pmscal-pill") || strings.Contains(src, "pmscal-mstay") || strings.Contains(src, "pmscal-mcell-num") {
		t.Error("calendar still renders the retired Ultra pill and stay markup")
	}
	if n := strings.Count(src, "ui-btn-primary"); n > 1 {
		t.Errorf("calendar has %d ui-btn-primary, want at most 1", n)
	}
	files, err := filepath.Glob("../../../../static/pms-*.css")
	if err != nil || len(files) == 0 {
		t.Fatalf("no static/pms-*.css found: %v", err)
	}
	for _, f := range files {
		checkNoRawStyling(t, f)
	}
}

func checkNoRawStyling(t *testing.T, path string) {
	t.Helper()
	s := readFile(t, path)
	for _, bad := range []string{"<style", "style=", "\u2014", "\u2013", "var(--acc)"} {
		if strings.Contains(s, bad) {
			t.Fatalf("%s contains %q", path, bad)
		}
	}
	if hex := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`).FindString(s); hex != "" {
		t.Fatalf("%s contains raw hex colour %q", path, hex)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
