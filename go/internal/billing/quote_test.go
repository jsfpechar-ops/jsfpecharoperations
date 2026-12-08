package billing

import (
	"encoding/json"
	"os"
	"testing"
)

type fixtureQuote struct {
	Apartments      int    `json:"apartments"`
	Plan            string `json:"plan"`
	Interval        string `json:"interval"`
	TTLock          bool   `json:"ttlock"`
	Whitelabel      bool   `json:"whitelabel"`
	DiscountPercent int    `json:"discount_percent"`
	Expected        Price  `json:"expected"`
}

type fixtureMonthly struct {
	Total    int    `json:"total"`
	Interval string `json:"interval"`
	Expected int    `json:"expected"`
}

type fixtureFile struct {
	Quote   []fixtureQuote   `json:"quote"`
	Monthly []fixtureMonthly `json:"monthly"`
}

func loadFixtures(t *testing.T) fixtureFile {
	t.Helper()
	raw, err := os.ReadFile("testdata/quote_fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var f fixtureFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestQuoteMatchesPythonFixtures(t *testing.T) {
	f := loadFixtures(t)
	if len(f.Quote) != 560 {
		t.Fatalf("expected 560 quote cases, got %d", len(f.Quote))
	}
	for _, c := range f.Quote {
		got, err := Quote(c.Apartments, c.Plan, c.Interval, c.TTLock, c.Whitelabel, c.DiscountPercent)
		if err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
		if got != c.Expected {
			t.Errorf("%+v: got %+v want %+v", c, got, c.Expected)
		}
	}
}

func TestMonthlyMatchesPythonFixtures(t *testing.T) {
	for _, c := range loadFixtures(t).Monthly {
		if got := Monthly(c.Total, c.Interval); got != c.Expected {
			t.Errorf("%+v: got %d", c, got)
		}
	}
}

func TestQuoteRejectsBadInput(t *testing.T) {
	if _, err := Quote(1, "pro", "month", false, false, 0); err == nil {
		t.Error("unknown plan accepted")
	}
	if _, err := Quote(1, "max", "week", false, false, 0); err == nil {
		t.Error("unknown interval accepted")
	}
	if _, err := Quote(1, "max", "month", false, false, 101); err == nil {
		t.Error("discount above 100 accepted")
	}
}

func TestQuoteOptionAMaxRates(t *testing.T) {
	// 1 apt Max: 149+80 = 229/mo, 1190+718 = 1908/yr (159/mo equiv).
	q1m, err := Quote(1, "max", "month", false, false, 0)
	if err != nil || q1m.Total != 229 || q1m.Max != 80 {
		t.Fatalf("1 apt max month: %+v %v", q1m, err)
	}
	q1y, err := Quote(1, "max", "year", false, false, 0)
	if err != nil || q1y.Total != 1908 || q1y.Max != 718 || Monthly(q1y.Total, "year") != 159 {
		t.Fatalf("1 apt max year: %+v %v", q1y, err)
	}
	// Marginal Band 2 (5th apt): 119+59 = 178/mo, 950+570 = 1520/yr.
	q4m, _ := Quote(4, "max", "month", false, false, 0)
	q5m, _ := Quote(5, "max", "month", false, false, 0)
	if q5m.Total-q4m.Total != 178 {
		t.Errorf("band 2 max month marginal = %d, want 178", q5m.Total-q4m.Total)
	}
	q4y, _ := Quote(4, "max", "year", false, false, 0)
	q5y, _ := Quote(5, "max", "year", false, false, 0)
	if q5y.Total-q4y.Total != 1520 {
		t.Errorf("band 2 max year marginal = %d, want 1520", q5y.Total-q4y.Total)
	}
	// Marginal Band 3 (10th apt): 99+39 = 138/mo, 790+370 = 1160/yr.
	q9m, _ := Quote(9, "max", "month", false, false, 0)
	q10m, _ := Quote(10, "max", "month", false, false, 0)
	if q10m.Total-q9m.Total != 138 {
		t.Errorf("band 3 max month marginal = %d, want 138", q10m.Total-q9m.Total)
	}
	q9y, _ := Quote(9, "max", "year", false, false, 0)
	q10y, _ := Quote(10, "max", "year", false, false, 0)
	if q10y.Total-q9y.Total != 1160 {
		t.Errorf("band 3 max year marginal = %d, want 1160", q10y.Total-q9y.Total)
	}
}

// Ultra per unit: base + ultraExtra = 300/260/230 Kc/mo, 2880/2500/2200 Kc/yr.
func TestQuoteUltra(t *testing.T) {
	cases := []struct {
		apts     int
		interval string
		total    int
		ultra    int
	}{
		{0, "month", 0, 0},
		{1, "month", 300, 151},
		{4, "month", 1200, 604},
		{5, "month", 1460, 745},
		{9, "month", 2500, 1309},
		{10, "month", 2730, 1440},
		{25, "month", 6180, 3405},
		{0, "year", 0, 0},
		{1, "year", 2880, 1690},
		{4, "year", 11520, 6760},
		{5, "year", 14020, 8310},
		{9, "year", 24020, 14510},
		{10, "year", 26220, 15920},
		{25, "year", 59220, 37070},
	}
	for _, c := range cases {
		got, err := Quote(c.apts, "ultra", c.interval, true, false, 0)
		if err != nil {
			t.Fatalf("%d %s: %v", c.apts, c.interval, err)
		}
		if got.Total != c.total || got.Ultra != c.ultra || got.TTLock != 0 || got.Max != 0 || got.Discount != 0 {
			t.Errorf("%d %s: got %+v want total %d ultra %d", c.apts, c.interval, got, c.total, c.ultra)
		}
	}
}

func TestQuoteUltraBandMarginals(t *testing.T) {
	for _, interval := range []string{"month", "year"} {
		for _, pair := range [][2]int{{4, 5}, {9, 10}} {
			lo, _ := Quote(pair[0], "ultra", interval, false, false, 0)
			hi, _ := Quote(pair[1], "ultra", interval, false, false, 0)
			want := map[string][2]int{"month": {260, 230}, "year": {2500, 2200}}[interval]
			marginal := hi.Total - lo.Total
			if (pair[0] == 4 && marginal != want[0]) || (pair[0] == 9 && marginal != want[1]) {
				t.Errorf("%s marginal at %d: got %d", interval, pair[1], marginal)
			}
		}
	}
	q1y, _ := Quote(1, "ultra", "year", false, false, 0)
	if Monthly(q1y.Total, "year") != 240 {
		t.Errorf("ultra year per month = %d, want 240", Monthly(q1y.Total, "year"))
	}
}

func TestQuoteUltraWhitelabelAndDiscount(t *testing.T) {
	wl, _ := Quote(1, "ultra", "month", false, true, 0)
	if wl.Total != 890 || wl.Whitelabel != 590 {
		t.Errorf("ultra month whitelabel: %+v", wl)
	}
	wly, _ := Quote(1, "ultra", "year", false, true, 0)
	if wly.Total != 8540 {
		t.Errorf("ultra year whitelabel total = %d, want 8540", wly.Total)
	}
	d, _ := Quote(25, "ultra", "month", false, false, 10)
	if d.List != 6180 || d.Discount != 618 || d.Total != 5562 {
		t.Errorf("ultra 25 month 10%%: %+v", d)
	}
	d1, _ := Quote(1, "ultra", "month", false, false, 15)
	if d1.Discount != 45 || d1.Total != 255 {
		t.Errorf("ultra 1 month 15%%: %+v", d1)
	}
	if _, err := Quote(1, "ultra", "week", false, false, 0); err == nil {
		t.Error("ultra with unknown interval accepted")
	}
}

func TestQuoteUltraIncludesTTLockForFree(t *testing.T) {
	with, _ := Quote(7, "ultra", "year", true, false, 0)
	without, _ := Quote(7, "ultra", "year", false, false, 0)
	if with != without {
		t.Errorf("ttlock changed ultra quote: %+v vs %+v", with, without)
	}
	std, _ := Quote(1, "standard", "month", true, false, 0)
	if std.TTLock != 49 || std.Total != 198 {
		t.Errorf("standard ttlock still priced separately: %+v", std)
	}
}
