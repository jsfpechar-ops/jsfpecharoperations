package ai

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// guide_import_urls.json is written by App/scripts/guide_import_urls_golden.py
// from the Python normalise_url. A link Python cannot parse (ValueError) is
// refused by Go as a bad link.
func TestGuideNormaliseURLMatchesPython(t *testing.T) {
	raw, err := os.ReadFile("testdata/guide_import_urls.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Input, Source, URL, Error string
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 40 {
		t.Fatalf("only %d cases", len(cases))
	}
	for _, c := range cases {
		got, err := guideNormaliseURL(c.Input)
		want := c.Error
		if want == "ValueError" {
			want = guideLinkErr
		}
		if key := guideErrKey(err); key != want {
			t.Errorf("%q: error %q, want %q", c.Input, key, want)
			continue
		}
		if want == "" && (got.Source != c.Source || got.URL != c.URL) {
			t.Errorf("%q: %+v, want %s %s", c.Input, got, c.Source, c.URL)
		}
	}
}

func TestGuideImportRoute(t *testing.T) {
	pool := guideTestPool(t)
	owner := guideSeedUser(t, pool, "host1", "host")
	stranger := guideSeedUser(t, pool, "stranger", "host")
	apt := guideSeedApartment(t, pool, owner, "Flat")
	path := "/apartments/" + itoa64(apt) + "/guide/import"
	on := map[string]string{"UBYHOST_APIFY_TOKEN": "t", "UBYHOST_APIFY_MONTHLY_RUNS": "3"}
	mux := guideTestMux(pool, on)
	count := func() int64 {
		return guideTestCount(t, pool, `SELECT COUNT(*) FROM guide_import WHERE apartment_id = $1`, apt)
	}
	booking := "https://www.booking.com/hotel/cz/vivus-3.cs.html?x=1"
	airbnb := "https://www.airbnb.com/rooms/123"
	post := func(uid int64, form url.Values) string {
		rec := guideTestDo(t, mux, "POST", path, uid, form)
		if rec.Code != 303 && rec.Code != 404 {
			t.Fatalf("status %d", rec.Code)
		}
		return rec.Header().Get("Location")
	}

	// nothing, one bad link, two links of one source: nothing is queued
	for name, form := range map[string]url.Values{
		"empty":          {},
		"blank":          {"booking_url": {"  "}},
		"bad link":       {"booking_url": {"https://evil.example/x"}},
		"bad public url": {"public_url": {"https://h.cz:8443/x"}},
	} {
		loc := post(owner, form)
		if !strings.Contains(loc, "?err=") || count() != 0 {
			t.Errorf("%s: Location %q, %d rows", name, loc, count())
		}
	}
	// both links: two rows, back to the import section
	loc := post(owner, url.Values{"booking_url": {booking}, "airbnb_url": {airbnb}})
	if !strings.HasPrefix(loc, "/apartments/"+itoa64(apt)+"/guide?msg=") || !strings.HasSuffix(loc, "#import") {
		t.Errorf("queued Location = %q", loc)
	}
	if count() != 2 {
		t.Fatalf("%d rows queued, want 2", count())
	}
	var src, link, status, created string
	if err := pool.QueryRow(context.Background(), `SELECT source, url, status, created_at FROM guide_import WHERE source = 'booking'`).Scan(&src, &link, &status, &created); err != nil {
		t.Fatal(err)
	}
	if link != "https://www.booking.com/hotel/cz/vivus-3.cs.html" || status != "queued" || created != guideStamp(guideTestNow) {
		t.Errorf("queued row = %s %s %s %s", src, link, status, created)
	}
	// busy while queued
	if loc := post(owner, url.Values{"booking_url": {booking}}); !strings.Contains(loc, "?err=") || count() != 2 {
		t.Errorf("busy: %q %d", loc, count())
	}
	// a source already imported (not failed) is refused; a failed one may be tried again
	guideTestExec(t, pool, `UPDATE guide_import SET status = 'used'`)
	if loc := post(owner, url.Values{"airbnb_url": {airbnb}}); !strings.Contains(loc, "?err=") || count() != 2 {
		t.Errorf("limit: %q %d", loc, count())
	}
	guideTestExec(t, pool, `UPDATE guide_import SET status = 'failed' WHERE source = 'airbnb'`)
	// the monthly run budget: 3 runs, 2 counted, a third fits, a fourth would not
	guideTestExec(t, pool, `INSERT INTO lock_api_usage (month, provider, calls) VALUES ('2026-11', 'apify', 3)`)
	if loc := post(owner, url.Values{"airbnb_url": {airbnb}}); !strings.Contains(loc, "?err=") || count() != 2 {
		t.Errorf("budget: %q %d", loc, count())
	}
	guideTestExec(t, pool, `UPDATE lock_api_usage SET calls = 2`)
	if loc := post(owner, url.Values{"airbnb_url": {airbnb}, "next": {"leon"}}); !strings.HasPrefix(loc, "/apartments/"+itoa64(apt)+"/leon/setup?msg=") || count() != 3 {
		t.Errorf("leon target: %q %d", loc, count())
	}
	// access
	if rec := guideTestDo(t, mux, "POST", path, stranger, url.Values{"booking_url": {booking}}); rec.Code != 404 {
		t.Errorf("another account: %d", rec.Code)
	}
	// the switch: without an Apify token nothing is queued
	off := guideTestMux(pool, nil)
	rec := guideTestDo(t, off, "POST", path, owner, url.Values{"booking_url": {booking}})
	if !strings.Contains(rec.Header().Get("Location"), "?err=") || count() != 3 {
		t.Errorf("import off: %q %d", rec.Header().Get("Location"), count())
	}
}

func TestGuideRunsThisMonthIsUTC(t *testing.T) {
	pool := guideTestPool(t)
	s := guideTestServer(pool, nil)
	guideTestExec(t, pool, `INSERT INTO lock_api_usage (month, provider, calls) VALUES ('2026-10', 'apify', 7), ('2026-11', 'apify', 1)`)
	for at, want := range map[time.Time]int{
		time.Date(2026, 10, 31, 23, 59, 0, 0, time.UTC): 7,
		time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC):    1,
		time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC):    0,
	} {
		if got, err := s.runsThisMonth(context.Background(), at); err != nil || got != want {
			t.Errorf("runsThisMonth(%v) = %d, %v; want %d", at, got, err, want)
		}
	}
}

func TestGuideImportKickAndStatusRoute(t *testing.T) {
	pool := guideTestPool(t)
	owner := guideSeedUser(t, pool, "host1", "host")
	stranger := guideSeedUser(t, pool, "stranger", "host")
	apt := guideSeedApartment(t, pool, owner, "Flat")
	on := map[string]string{"UBYHOST_APIFY_TOKEN": "t"}
	mux := guideTestMux(pool, on)

	kicked := 0
	SetGuideImportKick(func() { kicked++ })
	t.Cleanup(func() { SetGuideImportKick(nil) })

	base := "/apartments/" + itoa64(apt) + "/guide"
	rec := guideTestDo(t, mux, "POST", base+"/import", owner, url.Values{
		"booking_url": {"https://www.booking.com/hotel/cz/vivus-3.cs.html"},
	})
	if rec.Code != 303 {
		t.Fatalf("import POST status = %d", rec.Code)
	}
	if kicked != 1 {
		t.Fatalf("kick count = %d, want 1", kicked)
	}

	// Stranger cannot read import status.
	if rec := guideTestDo(t, mux, "GET", base+"/import/status", stranger, nil); rec.Code != 404 {
		t.Fatalf("stranger status = %d, want 404", rec.Code)
	}

	// Owner sees active=true and busy=true while queued.
	rec = guideTestDo(t, mux, "GET", base+"/import/status", owner, nil)
	if rec.Code != 200 {
		t.Fatalf("owner status = %d %s", rec.Code, rec.Body.String())
	}
	var got guideImportStatusPayload
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode status json: %v", err)
	}
	if !got.Busy || !got.Active || len(got.Imports) != 1 || got.Imports[0].Status != "queued" {
		t.Fatalf("queued payload = %+v", got)
	}

	// While drafting (status=done): busy=false, active=true so polling continues.
	guideTestExec(t, pool, `UPDATE guide_import SET status = 'done' WHERE apartment_id = $1`, apt)
	rec = guideTestDo(t, mux, "GET", base+"/import/status", owner, nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode done json: %v", err)
	}
	if got.Busy || !got.Active {
		t.Fatalf("done payload = %+v, want busy=false active=true", got)
	}

	// Finished (status=used): active=false so page reloads automatically.
	guideTestExec(t, pool, `UPDATE guide_import SET status = 'used' WHERE apartment_id = $1`, apt)
	rec = guideTestDo(t, mux, "GET", base+"/import/status", owner, nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode used json: %v", err)
	}
	if got.Busy || got.Active {
		t.Fatalf("used payload = %+v, want busy=false active=false", got)
	}
}

func TestGuideAIPlanTierPolicy(t *testing.T) {
	cases := []struct {
		name        string
		billingOn   bool
		hasAccount  bool
		status      string
		plan        string
		importCount int
		wantMax     bool
		wantAllowed bool
	}{
		{"billing off allows unlimited", false, true, "active", "standard", 5, false, true},
		{"no billing_account allows unlimited", true, false, "", "", 5, false, true},
		{"trialing allows unlimited", true, true, "trialing", "standard", 3, false, true},
		{"max active allows unlimited", true, true, "active", "max", 10, true, true},
		{"standard active first starter import allowed", true, true, "active", "standard", 0, false, true},
		{"standard active second import blocked", true, true, "active", "standard", 1, false, false},
		{"standard active many imports blocked", true, true, "active", "standard", 4, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotMax, gotAllowed := evalGuideAIPlanTier(tc.billingOn, tc.hasAccount, tc.status, tc.plan, tc.importCount)
			if gotMax != tc.wantMax || gotAllowed != tc.wantAllowed {
				t.Errorf("evalGuideAIPlanTier(%v,%v,%q,%q,%d) = (%v,%v), want (%v,%v)",
					tc.billingOn, tc.hasAccount, tc.status, tc.plan, tc.importCount,
					gotMax, gotAllowed, tc.wantMax, tc.wantAllowed)
			}
		})
	}

	// Billing disabled helper call without DB succeeds and allows.
	isMax, count, allowed, err := GuideAIPlanTier(context.Background(), nil, func(string) string { return "" }, 42)
	if err != nil || isMax || count != 0 || !allowed {
		t.Fatalf("GuideAIPlanTier(billing off) = (%v,%d,%v,%v), want (false,0,true,nil)", isMax, count, allowed, err)
	}

	// Upgrade notes exist in CS, EN, VI, point to /predplatne, mention Max, and contain no em dashes.
	for _, lang := range []string{"cs", "en", "vi"} {
		note := GuideAIUpgradeNote(lang)
		if !strings.Contains(note, "/predplatne") || !strings.Contains(note, "Max") {
			t.Errorf("GuideAIUpgradeNote(%q) missing /predplatne or Max: %q", lang, note)
		}
		if strings.Contains(note, "—") {
			t.Errorf("GuideAIUpgradeNote(%q) contains forbidden em dash: %q", lang, note)
		}
	}
}

