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
