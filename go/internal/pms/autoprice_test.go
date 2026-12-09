package pms

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func autopriceTestDate(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := time.Parse(autopriceDateLayout, s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestComputeDayPriceRules(t *testing.T) {
	base := AutopriceConfig{FloorCZK: 1500, BaseCZK: 2400, CeilingCZK: 4000, Preset: AutopricePresetBalanced, SameDayCutoffHour: 18}
	withPreset := func(p string) AutopriceConfig { c := base; c.Preset = p; return c }
	withRange := func(floor, ceiling int) AutopriceConfig {
		c := base
		c.FloorCZK = floor
		c.CeilingCZK = ceiling
		return c
	}
	withPresetRange := func(p string, floor, ceiling int) AutopriceConfig {
		c := withRange(floor, ceiling)
		c.Preset = p
		return c
	}

	cases := []struct {
		name        string
		cfg         AutopriceConfig
		today, stay string
		freeNights  int
		bounded     bool
		wantPrice   int
		wantMin     int
		wantReasons []string
	}{
		{"quiet weekday far out", base, "2026-06-01", "2026-07-01", 0, false, 2400, 1,
			[]string{"Base 2,400", "No adjustments", "Floor OK"}},
		{"preset max occupancy", withPreset(AutopricePresetMaxOccupancy), "2026-06-01", "2026-07-01", 0, false, 2208, 1,
			[]string{"Base 2,400", "Preset max_occupancy -8%", "Floor OK"}},
		{"preset max rate", withPreset(AutopricePresetMaxRate), "2026-06-01", "2026-07-01", 0, false, 2640, 1,
			[]string{"Base 2,400", "Preset max_rate +10%", "Floor OK"}},
		{"last minute within 14 days", base, "2026-06-01", "2026-06-11", 0, false, 2280, 1,
			[]string{"Base 2,400", "Last-minute <=14d -5%", "Floor OK"}},
		{"last minute within 7 days", base, "2026-06-01", "2026-06-08", 0, false, 2160, 1,
			[]string{"Base 2,400", "Last-minute <=7d -10%", "Floor OK"}},
		{"last minute within 3 days relaxes min stay", base, "2026-06-01", "2026-06-04", 0, false, 1920, 1,
			[]string{"Base 2,400", "Last-minute <=3d -20%", "Floor OK"}},
		{"orphan gap of two nights", base, "2026-06-01", "2026-07-01", 2, true, 2040, 2,
			[]string{"Base 2,400", "Gap -15%", "Floor OK"}},
		{"orphan gap of one night", base, "2026-06-01", "2026-07-01", 1, true, 2040, 1,
			[]string{"Base 2,400", "Gap -15%", "Floor OK"}},
		{"three free nights are not an orphan gap", base, "2026-06-01", "2026-07-01", 3, true, 2400, 1,
			[]string{"Base 2,400", "No adjustments", "Floor OK"}},
		{"gap open on one side is not filled", base, "2026-06-01", "2026-07-01", 2, false, 2400, 1,
			[]string{"Base 2,400", "No adjustments", "Floor OK"}},
		{"gap inside last minute window relaxes min stay", base, "2026-06-01", "2026-06-04", 2, true, 1632, 1,
			[]string{"Base 2,400", "Last-minute <=3d -20%, Gap -15%", "Floor OK"}},
		{"floor clamp wins", withRange(2000, 4000), "2026-06-01", "2026-06-04", 0, false, 2000, 1,
			[]string{"Base 2,400", "Last-minute <=3d -20%", "Floor 2,000 applied"}},
		{"ceiling clamp", withPresetRange(AutopricePresetMaxRate, 1500, 2500), "2026-06-01", "2026-07-01", 0, false, 2500, 1,
			[]string{"Base 2,400", "Preset max_rate +10%", "Ceiling 2,500 applied"}},
		{"floor wins over inverted ceiling", withRange(2000, 1500), "2026-06-01", "2026-07-01", 0, false, 2000, 1,
			[]string{"Base 2,400", "No adjustments", "Ceiling 2,000 applied"}},
		{"friday weekend lift", base, "2026-06-01", "2026-07-03", 0, false, 2640, 1,
			[]string{"Base 2,400", "Weekend +10%", "Floor OK"}},
		{"saturday weekend lift", base, "2026-06-01", "2026-07-04", 0, false, 2640, 1,
			[]string{"Base 2,400", "Weekend +10%", "Floor OK"}},
		{"cyril and methodius holiday", base, "2026-06-01", "2026-07-05", 0, false, 2640, 1,
			[]string{"Base 2,400", "Holiday Cyril and Methodius Day +10%", "Floor OK"}},
		{"easter monday holiday", base, "2026-03-01", "2026-04-06", 0, false, 2640, 1,
			[]string{"Base 2,400", "Holiday Easter Monday +10%", "Floor OK"}},
		{"good friday stacks with weekend", base, "2026-03-01", "2026-04-03", 0, false, 2904, 1,
			[]string{"Base 2,400", "Weekend +10%, Holiday Good Friday +10%", "Floor OK"}},
		{"labour day stacks with weekend", base, "2026-03-01", "2026-05-01", 0, false, 2904, 1,
			[]string{"Base 2,400", "Weekend +10%, Holiday Labour Day +10%", "Floor OK"}},
		{"christmas peak", base, "2026-10-01", "2026-12-28", 0, false, 2760, 1,
			[]string{"Base 2,400", "Christmas peak Dec 24-31 +15%", "Floor OK"}},
		{"christmas eve uses peak not holiday", base, "2026-10-01", "2026-12-24", 0, false, 2760, 1,
			[]string{"Base 2,400", "Christmas peak Dec 24-31 +15%", "Floor OK"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ComputeDayPrice(tc.cfg, DayPricingContext{
				StayDate:       autopriceTestDate(t, tc.stay),
				Today:          autopriceTestDate(t, tc.today),
				FreeRunNights:  tc.freeNights,
				FreeRunBounded: tc.bounded,
			})
			if got.StayDate != tc.stay {
				t.Errorf("StayDate = %q, want %q", got.StayDate, tc.stay)
			}
			if got.PriceCZK != tc.wantPrice {
				t.Errorf("PriceCZK = %d, want %d", got.PriceCZK, tc.wantPrice)
			}
			if got.MinStay != tc.wantMin {
				t.Errorf("MinStay = %d, want %d", got.MinStay, tc.wantMin)
			}
			if !reflect.DeepEqual(got.Reasons, tc.wantReasons) {
				t.Errorf("Reasons = %q, want %q", got.Reasons, tc.wantReasons)
			}
			if got.PriceCZK < tc.cfg.FloorCZK && tc.cfg.FloorCZK <= tc.cfg.CeilingCZK {
				t.Errorf("price %d below floor %d", got.PriceCZK, tc.cfg.FloorCZK)
			}
		})
	}
}

func TestEasterSunday(t *testing.T) {
	cases := map[int]string{2024: "2024-03-31", 2025: "2025-04-20", 2026: "2026-04-05", 2027: "2027-03-28"}
	for year, want := range cases {
		if got := easterSunday(year).Format(autopriceDateLayout); got != want {
			t.Errorf("easterSunday(%d) = %s, want %s", year, got, want)
		}
	}
}

func TestShouldCloseSameDay(t *testing.T) {
	cases := []struct {
		name   string
		now    time.Time
		cutoff int
		want   bool
	}{
		{"before cutoff in prague", time.Date(2026, 6, 1, 17, 59, 0, 0, pragueLocation), 18, false},
		{"at cutoff in prague", time.Date(2026, 6, 1, 18, 0, 0, 0, pragueLocation), 18, true},
		{"cutoff evaluated in prague zone", time.Date(2026, 6, 1, 16, 0, 0, 0, time.UTC), 18, true},
		{"just before cutoff in utc input", time.Date(2026, 6, 1, 15, 59, 0, 0, time.UTC), 18, false},
		{"invalid cutoff falls back to 18", time.Date(2026, 6, 1, 18, 0, 0, 0, pragueLocation), 25, true},
		{"invalid cutoff falls back to 18 before", time.Date(2026, 6, 1, 17, 0, 0, 0, pragueLocation), -1, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ShouldCloseSameDay(tc.now, tc.cutoff); got != tc.want {
				t.Errorf("ShouldCloseSameDay = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestChannelAdjustedPrice(t *testing.T) {
	cases := []struct {
		name    string
		net     int
		pct     float64
		want    int
		wantErr bool
	}{
		{"no commission", 1000, 0, 1000, false},
		{"fifteen percent rounds up to keep net", 1000, 15, 1177, false},
		{"exact gross needs no rounding", 1000, 20, 1250, false},
		{"twenty percent of 1250 rounds up", 1250, 20, 1563, false},
		{"commission at 100 is rejected", 1000, 100, 0, true},
		{"negative commission is rejected", 1000, -5, 0, true},
		{"negative net is rejected", -1, 10, 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ChannelAdjustedPrice(tc.net, tc.pct)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("ChannelAdjustedPrice(%d, %v) = %d, want %d", tc.net, tc.pct, got, tc.want)
			}
			if err == nil && float64(got)*(100-tc.pct)/100 < float64(tc.net)-1e-6 {
				t.Errorf("host net %v is below %d after commission", float64(got)*(100-tc.pct)/100, tc.net)
			}
		})
	}
}

func TestAutopriceRestrictionPayload(t *testing.T) {
	now := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	days := []DayPriceResult{
		{StayDate: "2026-06-12", PriceCZK: 2160, MinStay: 2},
		{StayDate: "2026-06-10", PriceCZK: 2280, MinStay: 1},
	}
	raw, err := autopriceRestrictionPayload(AutopriceARITarget{PropertyID: "P1", RatePlanID: "R1"}, days, now)
	if err != nil {
		t.Fatal(err)
	}
	var updates []RestrictionUpdate
	if err := json.Unmarshal(raw, &updates); err != nil {
		t.Fatal(err)
	}
	if len(updates) != 2 {
		t.Fatalf("updates = %d, want 2", len(updates))
	}
	if updates[0].DateFrom != "2026-06-10" || *updates[0].Rate != 228000 || *updates[0].MinStayArrival != 1 {
		t.Errorf("first update = %+v", updates[0])
	}
	if updates[1].DateFrom != "2026-06-12" || *updates[1].Rate != 216000 || *updates[1].MinStayArrival != 2 {
		t.Errorf("second update = %+v", updates[1])
	}
	if updates[0].PropertyID != "P1" || updates[0].RatePlanID != "R1" {
		t.Errorf("target not applied: %+v", updates[0])
	}
}

func TestAutopriceRestrictionPayloadRejectsBadInput(t *testing.T) {
	now := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	if raw, err := autopriceRestrictionPayload(AutopriceARITarget{PropertyID: "P1", RatePlanID: "R1"}, nil, now); raw != nil || err != nil {
		t.Errorf("empty days = (%q, %v), want (nil, nil)", raw, err)
	}
	if _, err := autopriceRestrictionPayload(AutopriceARITarget{RatePlanID: "R1"}, []DayPriceResult{{StayDate: "2026-06-10", PriceCZK: 1}}, now); err == nil {
		t.Error("missing property id accepted")
	}
}

func TestCzechPublicHolidays(t *testing.T) {
	cases := map[string]string{
		"2026-01-01": "New Year's Day",
		"2026-04-03": "Good Friday",
		"2026-04-06": "Easter Monday",
		"2026-05-01": "Labour Day",
		"2026-05-08": "Liberation Day",
		"2026-07-05": "Cyril and Methodius Day",
		"2026-07-06": "Jan Hus Day",
		"2026-09-28": "St Wenceslas Day",
		"2026-10-28": "Independence Day",
		"2026-11-17": "Freedom and Democracy Day",
	}
	for day, want := range cases {
		got, ok := czechPublicHoliday(autopriceTestDate(t, day))
		if !ok || got != want {
			t.Errorf("czechPublicHoliday(%s) = (%q, %v), want (%q, true)", day, got, ok, want)
		}
	}
	if _, ok := czechPublicHoliday(autopriceTestDate(t, "2026-06-02")); ok {
		t.Error("ordinary day reported as holiday")
	}
}

func TestFormatCZK(t *testing.T) {
	cases := map[int]string{0: "0", 999: "999", 1000: "1,000", 2400: "2,400", 1234567: "1,234,567", -1500: "-1,500"}
	for n, want := range cases {
		if got := formatCZK(n); got != want {
			t.Errorf("formatCZK(%d) = %q, want %q", n, got, want)
		}
	}
}
