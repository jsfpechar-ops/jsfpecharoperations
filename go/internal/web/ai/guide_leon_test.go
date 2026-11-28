package ai

import (
	"context"
	"net/url"
	"strings"
	"testing"
)

func TestGuideLeonRoutes(t *testing.T) {
	pool := guideTestPool(t)
	owner := guideSeedUser(t, pool, "host1", "host")
	stranger := guideSeedUser(t, pool, "stranger", "host")
	apt := guideSeedApartment(t, pool, owner, "Flat")
	id := itoa64(apt)
	page := "/apartments/" + id + "/leon"
	setup := page + "/setup"
	on := map[string]string{"UBYHOST_AI_FEATURES": "leon", "UBYHOST_ANTHROPIC_API_KEY": "k"}
	mux := guideTestMux(pool, on)
	ctx := context.Background()
	state := func() (bool, string, string) {
		var enabled bool
		var version, by string
		if err := pool.QueryRow(ctx, `SELECT leon_enabled <> 0, COALESCE(leon_terms_version, ''), COALESCE(leon_terms_accepted_by::text, '') FROM apartment WHERE id = $1`, apt).Scan(&enabled, &version, &by); err != nil {
			t.Fatal(err)
		}
		return enabled, version, by
	}

	if rec := guideTestDo(t, mux, "GET", page, owner, nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), "leon-status-card") {
		t.Errorf("off: %d lacks status card", rec.Code)
	}
	offMux := guideTestMux(pool, nil)
	if rec := guideTestDo(t, offMux, "GET", page, owner, nil); rec.Code != 404 {
		t.Errorf("not offered: %d", rec.Code)
	}
	if rec := guideTestDo(t, offMux, "POST", page, owner, url.Values{"action": {"on"}, "terms": {"1"}}); rec.Code != 404 {
		t.Errorf("on while not offered: %d", rec.Code)
	}
	rec := guideTestDo(t, mux, "POST", page, owner, url.Values{"action": {"accept"}})
	if !strings.HasPrefix(location(rec), setup+"/terms?err=") {
		t.Errorf("accept without tick: %q", location(rec))
	}
	rec = guideTestDo(t, mux, "POST", page, owner, url.Values{"action": {"accept"}, "terms": {"1"}})
	if location(rec) != setup+"/switch_on" {
		t.Errorf("accept: %q", location(rec))
	}
	if _, version, _ := state(); version != guideLeonTermsVersion {
		t.Fatalf("terms version %q", version)
	}
	if enabled, _, _ := state(); enabled {
		t.Fatal("accept must not enable Leon")
	}
	rec = guideTestDo(t, mux, "POST", page, owner, url.Values{"action": {"on"}})
	if rec.Code != 303 || !strings.HasPrefix(location(rec), page+"?msg=") {
		t.Errorf("on: %d %q", rec.Code, location(rec))
	}
	if enabled, version, by := state(); !enabled || version != guideLeonTermsVersion || by != itoa64(owner) {
		t.Errorf("state after on = %v %q %q", enabled, version, by)
	}
	body := guideTestDo(t, mux, "GET", page, owner, nil)
	if body.Code != 200 || !strings.Contains(body.Body.String(), `name="action" value="off"`) {
		t.Fatalf("on page: %d", body.Code)
	}
	guideTestExec(t, pool, `UPDATE apartment SET leon_terms_version = '2020-01-01' WHERE id = $1`, apt)
	if body := guideTestDo(t, mux, "GET", page, owner, nil); !strings.Contains(body.Body.String(), "leon-prereq") && !strings.Contains(body.Body.String(), "leon-checklist") {
		t.Error("stale terms: checklist")
	}
	if rec := guideTestDo(t, mux, "GET", page, stranger, nil); rec.Code != 404 {
		t.Errorf("stranger page: %d", rec.Code)
	}
	rec = guideTestDo(t, mux, "POST", page, owner, url.Values{"action": {"off"}})
	if !strings.HasPrefix(location(rec), page+"?msg=") {
		t.Errorf("off: %q", location(rec))
	}
	guideTestExec(t, pool, `UPDATE apartment SET guide_published = TRUE, leon_terms_version = $2 WHERE id = $1`, apt, guideLeonTermsVersion)
	guideTestExec(t, pool, `INSERT INTO guide_item (apartment_id, topic, kind, state, created_at, updated_at) VALUES ($1, 'arrival', 'wifi', 'done', 'x', 'x')`, apt)
	body = guideTestDo(t, mux, "GET", page, owner, nil)
	html := body.Body.String()
	if !strings.Contains(html, `name="action" value="on"`) || !strings.Contains(html, `type="submit"`) || strings.Contains(html, `href="`+setup+`"`) {
		t.Error("one-click turn on form when guide live and terms accepted")
	}
}
func TestGuideLeonOffWhenNotOffered(t *testing.T) {
	pool := guideTestPool(t)
	owner := guideSeedUser(t, pool, "host2", "host")
	apt := guideSeedApartment(t, pool, owner, "Flat2")
	id := itoa64(apt)
	page := "/apartments/" + id + "/leon"
	on := map[string]string{"UBYHOST_AI_FEATURES": "leon", "UBYHOST_ANTHROPIC_API_KEY": "k"}
	mux := guideTestMux(pool, on)
	guideTestExec(t, pool, `UPDATE apartment SET leon_enabled = 1, leon_terms_version = $2 WHERE id = $1`, apt, guideLeonTermsVersion)
	offMux := guideTestMux(pool, nil)
	rec := guideTestDo(t, offMux, "POST", page, owner, url.Values{"action": {"off"}})
	if rec.Code != 303 {
		t.Fatalf("off while not offered: %d", rec.Code)
	}
	var enabled bool
	if err := pool.QueryRow(context.Background(), `SELECT leon_enabled <> 0 FROM apartment WHERE id = $1`, apt).Scan(&enabled); err != nil || enabled {
		t.Fatalf("leon_enabled = %v err=%v", enabled, err)
	}
	// restore for other tests in package if shared DB - each test has own DB from guideTestPool
	_ = mux
}

func TestGuideLeonReenablePreservesTermsAcceptance(t *testing.T) {
	pool := guideTestPool(t)
	owner := guideSeedUser(t, pool, "host3", "host")
	apt := guideSeedApartment(t, pool, owner, "Flat3")
	id := itoa64(apt)
	page := "/apartments/" + id + "/leon"
	on := map[string]string{"UBYHOST_AI_FEATURES": "leon", "UBYHOST_ANTHROPIC_API_KEY": "k"}
	mux := guideTestMux(pool, on)
	ctx := context.Background()
	at := "2026-01-15T10:00:00+00:00"
	guideTestExec(t, pool, `UPDATE apartment SET leon_enabled = 1, leon_terms_version = $2, leon_terms_accepted_at = $3, leon_terms_accepted_by = $4 WHERE id = $1`,
		apt, guideLeonTermsVersion, at, owner)
	before := guideTestCount(t, pool, `SELECT COUNT(*) FROM audit WHERE action = 'leon_terms_accepted' AND detail LIKE $1`, "%apartment="+id+"%")
	rec := guideTestDo(t, mux, "POST", page, owner, url.Values{"action": {"off"}})
	if rec.Code != 303 {
		t.Fatalf("off: %d", rec.Code)
	}
	rec = guideTestDo(t, mux, "POST", page, owner, url.Values{"action": {"on"}})
	if rec.Code != 303 {
		t.Fatalf("on: %d", rec.Code)
	}
	var acceptedAt string
	var acceptedBy int64
	if err := pool.QueryRow(ctx, `SELECT COALESCE(leon_terms_accepted_at, ''), leon_terms_accepted_by FROM apartment WHERE id = $1`, apt).Scan(&acceptedAt, &acceptedBy); err != nil {
		t.Fatal(err)
	}
	if acceptedAt != at || acceptedBy != owner {
		t.Errorf("acceptance = %q %d; want %q %d", acceptedAt, acceptedBy, at, owner)
	}
	after := guideTestCount(t, pool, `SELECT COUNT(*) FROM audit WHERE action = 'leon_terms_accepted' AND detail LIKE $1`, "%apartment="+id+"%")
	if after != before {
		t.Errorf("leon_terms_accepted audit %d -> %d", before, after)
	}
}
