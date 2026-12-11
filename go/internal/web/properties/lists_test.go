package properties

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

// listCase is a pageCase of lists_cases.json; Go 501 marks a branch this
// package does not serve yet (Python's page is still in the golden).
type listCase struct {
	pageCase
	Go int `json:"go"`
}

// seedExtra adds the tables seedWorld does not know: settings and alert.
func seedExtra(t *testing.T, pool *pgxpool.Pool, seed map[string][]map[string]any) {
	t.Helper()
	for _, table := range []string{"settings", "alert"} {
		for _, row := range seed[table] {
			var cols, marks []string
			var args []any
			for col, v := range row {
				cols = append(cols, col)
				args = append(args, sqlValue(v))
				marks = append(marks, fmt.Sprintf("$%d", len(args)))
			}
			q := "INSERT INTO " + table + " (" + strings.Join(cols, ", ") + ") VALUES (" + strings.Join(marks, ", ") + ")"
			if _, err := pool.Exec(context.Background(), q, args...); err != nil {
				t.Fatalf("seed %s: %v", table, err)
			}
		}
	}
}

func TestListsMatchPython(t *testing.T) {
	pool := testPool(t)
	var c casesFile
	readJSON(t, "lists_cases.json", &c)
	var raw struct {
		Cases []listCase `json:"cases"`
	}
	readJSON(t, "lists_cases.json", &raw)
	var golden []pageGolden
	readJSON(t, "lists_golden.json", &golden)
	if len(golden) != len(raw.Cases) || len(golden) < 15 {
		t.Fatalf("golden has %d cases, cases file %d", len(golden), len(raw.Cases))
	}
	seedWorld(t, pool, &c)
	seedExtra(t, pool, c.Seed)
	listEnv := func(k string) string {
		if k == "UBYHOST_PUBLIC_BASE_URL" {
			return "http://127.0.0.1:8080" // Python golden default (config.py)
		}
		return testEnv(k)
	}
	mux := http.NewServeMux()
	RegisterLists(mux, func(_ string, h http.HandlerFunc) http.Handler { return h }, pool, listEnv, testClock)
	notPortedSeen := 0
	for i, tc := range raw.Cases {
		req := httptest.NewRequest(http.MethodGet, tc.Path, nil)
		req.AddCookie(&http.Cookie{Name: "ubyhost_lang", Value: tc.Lang})
		if tc.User != 0 {
			payload := map[string]any{"uid": tc.User, "sv": int64(1), "iat": testNow.Unix()}
			if tc.As != 0 {
				payload["as"] = tc.As
				payload["ast"] = testNow.Unix()
			}
			req.AddCookie(&http.Cookie{Name: session.CookieName, Value: session.Sign(testSecret, payload, testNow)})
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		want := golden[i]
		if tc.Go != 0 {
			notPortedSeen++
			if rec.Code != tc.Go || want.Status != http.StatusOK || want.Name != tc.Name || rec.Header().Get("X-Ubyhost-Not-Ported") != "1" {
				t.Errorf("case %s: Go code %d (want %d), Python status %d", tc.Name, rec.Code, tc.Go, want.Status)
			}
			continue
		}
		body := ""
		if rec.Code == http.StatusOK {
			body = rec.Body.String()
		}
		got := pageGolden{Name: tc.Name, Status: rec.Code, Location: rec.Header().Get("Location"), Items: extractItems(body)}
		if m := titleRE.FindStringSubmatch(body); m != nil {
			got.Title = squash(m[1])
		}
		if want.Items == nil {
			want.Items = []string{}
		}
		if tc.Name == "entities_alert_list" {
			// Go-first Tier-1 banner revamp intentionally excludes Tier-2
			// guest_question alerts from the global top banner on /entities.
			if strings.Contains(body, "data-host-alerts") {
				t.Errorf("case %s: Go must not render global top banner for Tier-2 guest_question alert", tc.Name)
			}
			want.Items = stripHostAlertsItems(want.Items)
		}
		if got.Name != want.Name || got.Status != want.Status || got.Location != want.Location || got.Title != want.Title {
			g, _ := json.Marshal(pageGolden{got.Name, got.Status, got.Location, got.Title, nil})
			w, _ := json.Marshal(pageGolden{want.Name, want.Status, want.Location, want.Title, nil})
			t.Errorf("case %d differs\n got: %s\nwant: %s", i, g, w)
			continue
		}
		gotItems, gotSeats := stripSeatBlock(got.Items)
		wantItems, wantSeats := stripSeatBlock(want.Items)
		if gotSeats != wantSeats {
			t.Errorf("case %s: registered-seat blocks go %d, py %d", tc.Name, gotSeats, wantSeats)
			continue
		}
		got.Items, want.Items = gotItems, wantItems
		if !reflect.DeepEqual(got.Items, want.Items) {
			n := 0
			for n < len(got.Items) && n < len(want.Items) && got.Items[n] == want.Items[n] {
				n++
			}
			lo := max(0, n-3)
			t.Errorf("case %s: items differ at %d (go %d, py %d)\n go: %q\n py: %q", tc.Name, n, len(got.Items), len(want.Items),
				got.Items[lo:min(len(got.Items), n+4)], want.Items[lo:min(len(want.Items), n+4)])
		}
	}
	if notPortedSeen != 0 {
		t.Errorf("%d not-ported cases, want 0", notPortedSeen)
	}
}

func TestListsRegisterDoesNotTouchThePool(t *testing.T) {
	mux := http.NewServeMux()
	RegisterLists(mux, func(_ string, h http.HandlerFunc) http.Handler { return h }, nil, testEnv, testClock)
	for _, path := range []string{"/entities", "/apartments"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("POST %s: code %d, want 405", path, rec.Code)
		}
	}
}

// stripHostAlertsItems removes the <aside ... data-host-alerts>...</aside>
// block from extracted HTML items so Go-first Tier-2 alert suppression can be
// verified against legacy Python goldens without mutating Python fixtures.
func stripHostAlertsItems(items []string) []string {
	out := make([]string, 0, len(items))
	skipping := false
	for _, it := range items {
		if !skipping && strings.HasPrefix(it, "<aside ") && strings.Contains(it, "data-host-alerts") {
			skipping = true
			continue
		}
		if skipping {
			if it == "</aside>" {
				skipping = false
			}
			continue
		}
		out = append(out, it)
	}
	return out
}

// stripSeatBlock removes the registered-seat block from one rendering: from its
// title (Python's section title, or Go's collapsible details) up to the grid
// that follows it. The block is found through its seat input, so no other
// section is touched. It returns the items left and how many blocks it removed.
// Go's block is collapsible on purpose (Ultra UX); TestEntitySeatDetailsStates
// pins its markup and open state, and the golden pins the rest of the page.
func stripSeatBlock(items []string) ([]string, int) {
	isTitle := func(it string) bool {
		return strings.HasPrefix(it, "<p class=property-section-title>") || strings.HasPrefix(it, "<details class=ui-details-box entity-seat-details")
	}
	seats := 0
	for {
		i := -1
		for k, it := range items {
			if strings.HasPrefix(it, "<input ") && strings.Contains(it, " name=seat ") {
				i = k
				break
			}
		}
		if i < 0 {
			return items, seats
		}
		seats++
		start := i
		for start > 0 && !isTitle(items[start]) {
			start--
		}
		end := i
		for end < len(items) && items[end] != "<div class=grid>" {
			end++
		}
		if !isTitle(items[start]) || end == len(items) {
			return items, seats
		}
		next := make([]string, 0, len(items)-(end-start))
		next = append(next, items[:start]...)
		items = append(next, items[end:]...)
	}
}

func TestListHelpers(t *testing.T) {
	for v, want := range map[string]bool{"": false, "12": true, "abc": false, "1a": false, "١": true, "²": true} {
		if editAsked(v) != want {
			t.Errorf("editAsked(%q) = %v", v, !want)
		}
	}
	for v, want := range map[string]string{"2026-03-05T10:00:00+00:00": "05.03.2026", "2026-03-05": "05.03.2026", "soon": "soon", "": ""} {
		if got := dateCZ(v); got != want {
			t.Errorf("dateCZ(%q) = %q", v, got)
		}
	}
	for _, tc := range []struct {
		house, zip, obec string
		want             bool
	}{{"5", "110 00", "Praha", true}, {"5", "1100", "Praha", false}, {" ", "11000", "Praha", false}, {"5", "11000", "", false}} {
		if got := addressComplete(tc.house, tc.zip, tc.obec); got != tc.want {
			t.Errorf("addressComplete(%q, %q, %q) = %v", tc.house, tc.zip, tc.obec, got)
		}
	}
	if strings.Contains(entityColumns, " OR ") || !strings.Contains(entityColumns, "UNION") {
		t.Errorf("entityColumns must use UNION instead of OR: %s", entityColumns)
	}
}
