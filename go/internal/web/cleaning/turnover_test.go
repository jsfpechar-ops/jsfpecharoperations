package cleaning

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestTurnoverNext(t *testing.T) {
	cases := []struct{ state, action, want string }{
		{TurnoverScheduled, "start", TurnoverInProgress},
		{TurnoverInProgress, "start", TurnoverInProgress},
		{TurnoverReady, "start", TurnoverReady},
		{TurnoverScheduled, "ready", TurnoverReady},
		{TurnoverInProgress, "ready", TurnoverReady},
		{TurnoverIssue, "ready", TurnoverReady},
		{TurnoverReady, "ready", TurnoverReady},
		{TurnoverScheduled, "issue", TurnoverIssue},
		{TurnoverReady, "issue", TurnoverIssue},
		{TurnoverIssue, "issue", TurnoverIssue},
	}
	for _, c := range cases {
		if got := turnoverNext(c.state, c.action); got != c.want {
			t.Errorf("turnoverNext(%s, %s) = %s, want %s", c.state, c.action, got, c.want)
		}
	}
}

func TestTurnoverCopyCoversCzechAndEnglish(t *testing.T) {
	for key := range turnoverCopy["en"] {
		if _, ok := turnoverCopy["cs"][key]; !ok {
			t.Errorf("cs copy missing key %q", key)
		}
	}
	if got := turnoverText("vi", "ready"); got != turnoverCopy["en"]["ready"] {
		t.Errorf("vi fallback = %q, want English", got)
	}
	if got := turnoverText("cs", "start"); got != "Začínám úklid" {
		t.Errorf("cs start = %q", got)
	}
}

func goldenShareToken(t *testing.T, g goldenFile) string {
	t.Helper()
	for _, c := range g.Cases {
		if c.Status == http.StatusOK && strings.HasPrefix(c.Path, "/cleaning/shared/") && !strings.HasSuffix(c.Path, "/schedule") {
			return strings.TrimPrefix(c.Path, "/cleaning/shared/")
		}
	}
	t.Fatal("golden fixture has no shared cleaner page")
	return ""
}

// turnoverFixture returns a scheduled cleaning on the golden share's properties.
func turnoverFixture(t *testing.T) (pool *pgxpool.Pool, getenv func(string) string, ids []int64, eventID int64) {
	t.Helper()
	g := loadGolden(t)
	pool = testPool(t)
	goldenSeed(t, pool, g)
	getenv = goldenEnv(g)
	_, ids, ok, err := sharedLink(context.Background(), pool, goldenShareToken(t, g), goldenNow)
	if err != nil || !ok || len(ids) == 0 {
		t.Fatalf("sharedLink ok=%v ids=%v err=%v", ok, ids, err)
	}
	if err := pool.QueryRow(context.Background(),
		`SELECT id FROM cleaning_event WHERE apartment_id = ANY($1) AND state = 'scheduled' ORDER BY id LIMIT 1`,
		ids).Scan(&eventID); err != nil {
		t.Fatalf("no scheduled cleaning for share: %v", err)
	}
	return pool, getenv, ids, eventID
}

func TestSetTurnoverRejectsEventOutsideEditWindow(t *testing.T) {
	pool, getenv, ids, eventID := turnoverFixture(t)
	ctx := context.Background()
	if _, found, err := SetTurnover(ctx, pool, getenv, ids, eventID, "start", "", goldenNow.AddDate(0, 0, 30)); err != nil || found {
		t.Fatalf("tap 30 days out: found=%v err=%v, want not found", found, err)
	}
	var rows int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM cleaner_turnover_state WHERE cleaning_event_id = $1`, eventID).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Fatalf("out-of-window tap wrote %d turnover rows, want 0", rows)
	}
}

func TestSetTurnoverConcurrentFirstTapsWriteOnce(t *testing.T) {
	pool, getenv, ids, eventID := turnoverFixture(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `DELETE FROM cleaner_turnover_state WHERE cleaning_event_id = $1`, eventID); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, found, err := SetTurnover(ctx, pool, getenv, ids, eventID, "start", "", goldenNow)
			if err == nil && !found {
				err = errors.New("first tap not found")
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var state string
	var revision int64
	if err := pool.QueryRow(ctx, `SELECT state, revision FROM cleaner_turnover_state WHERE cleaning_event_id = $1`, eventID).Scan(&state, &revision); err != nil {
		t.Fatal(err)
	}
	if state != TurnoverInProgress || revision != 1 {
		t.Fatalf("state=%s revision=%d, want in_progress at revision 1 (one transition)", state, revision)
	}
}

func TestCleanerCardAndTurnoverFlow(t *testing.T) {
	g := loadGolden(t)
	pool := testPool(t)
	goldenSeed(t, pool, g)
	getenv := goldenEnv(g)
	token := goldenShareToken(t, g)
	ctx := context.Background()
	now := func() time.Time { return goldenNow }

	_, ids, ok, err := sharedLink(ctx, pool, token, goldenNow)
	if err != nil || !ok || len(ids) == 0 {
		t.Fatalf("sharedLink ok=%v ids=%v err=%v", ok, ids, err)
	}
	var eventID, eventRev int64
	if err := pool.QueryRow(ctx, `SELECT id, revision FROM cleaning_event WHERE apartment_id = ANY($1) AND state = 'scheduled' ORDER BY id LIMIT 1`, ids).Scan(&eventID, &eventRev); err != nil {
		t.Fatalf("no scheduled cleaning for share: %v", err)
	}

	page := httptest.NewRequest(http.MethodGet, "/cleaning/shared/"+token+"?lang=cs", nil)
	page.SetPathValue("token", token)
	rec := httptest.NewRecorder()
	SharedPageHandler(pool, getenv, now)(rec, page)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Začínám úklid") {
		t.Fatalf("card page status %d, body lacks start button", rec.Code)
	}

	post := func(action, note string) *httptest.ResponseRecorder {
		form := url.Values{"action": {action}, "note": {note}, "revision": {strconv.FormatInt(eventRev, 10)}}
		req := httptest.NewRequest(http.MethodPost, "/cleaning/shared/"+token+"/events/x/turnover?lang=cs",
			strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.SetPathValue("token", token)
		req.SetPathValue("id", strconv.FormatInt(eventID, 10))
		out := httptest.NewRecorder()
		SharedTurnoverHandler(pool, getenv, now)(out, req)
		return out
	}

	if rec := post("start", ""); rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "notice=saved") {
		t.Fatalf("start: status %d location %q", rec.Code, rec.Header().Get("Location"))
	}
	if state, _ := TurnoverStates(ctx, pool, []int64{eventID}); state[eventID] != TurnoverInProgress {
		t.Fatalf("after start state = %q", state[eventID])
	}
	if rec := post("issue", "   "); !strings.Contains(rec.Header().Get("Location"), "notice=note") {
		t.Fatalf("empty issue note should redirect with notice=note, got %q", rec.Header().Get("Location"))
	}
	if rec := post("issue", "Lock sticks at the balcony door"); rec.Code != http.StatusSeeOther {
		t.Fatalf("issue: status %d", rec.Code)
	}
	var apartmentID int64
	var day string
	if err := pool.QueryRow(ctx, `SELECT apartment_id, scheduled_date FROM cleaning_event WHERE id = $1`, eventID).Scan(&apartmentID, &day); err != nil {
		t.Fatal(err)
	}
	if state, found, err := TurnoverOnDate(ctx, pool, apartmentID, day); err != nil || !found || state != TurnoverIssue {
		t.Fatalf("TurnoverOnDate = %q found=%v err=%v, want issue_reported", state, found, err)
	}
	var note *string
	if err := pool.QueryRow(ctx, `SELECT issue_note_enc FROM cleaner_turnover_state WHERE cleaning_event_id = $1`, eventID).Scan(&note); err != nil {
		t.Fatal(err)
	}
	if note == nil || strings.Contains(*note, "balcony") {
		t.Fatal("issue note must be stored encrypted")
	}
	if rec := post("ready", ""); rec.Code != http.StatusSeeOther {
		t.Fatalf("ready: status %d", rec.Code)
	}
	if state, _ := TurnoverStates(ctx, pool, []int64{eventID}); state[eventID] != TurnoverReady {
		t.Fatalf("after ready state = %q", state[eventID])
	}
	if rec := post("bogus", ""); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown action status %d", rec.Code)
	}
	foreign := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader("action=ready&revision=1"))
	foreign.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	foreign.SetPathValue("token", token)
	foreign.SetPathValue("id", "999999999")
	out := httptest.NewRecorder()
	SharedTurnoverHandler(pool, getenv, now)(out, foreign)
	if out.Code != http.StatusNotFound {
		t.Fatalf("event outside the share: status %d, want 404", out.Code)
	}
}
