package ai

import (
	"context"
	"net/http"
	"net/url"
	"testing"
)

func TestGuideGuestVisibleNeedsPublishAndDone(t *testing.T) {
	rows := []guideItem{{Kind: "wifi", State: "done"}}
	if GuideGuestVisible(false, rows) || !GuideGuestVisible(true, rows) {
		t.Fatal("guest visible only when published and a done card exists")
	}
	if GuideGuestVisible(true, []guideItem{{Kind: "wifi", State: "missing"}}) {
		t.Fatal("missing card must not make guide live")
	}
}

func TestGuidePublishPost(t *testing.T) {
	w := newGuideCardWorld(t)
	ctx := context.Background()
	path := w.path("/publish")
	rec := guideTestDo(t, w.mux, "POST", path, w.host, url.Values{"action": {"on"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("publish on status = %d", rec.Code)
	}
	var pub bool
	if err := w.pool.QueryRow(ctx, `SELECT guide_published FROM apartment WHERE id = $1`, w.apt).Scan(&pub); err != nil || !pub {
		t.Fatalf("guide_published = %v err=%v", pub, err)
	}
	rec = guideTestDo(t, w.mux, "POST", path, w.host, url.Values{"action": {"off"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("publish off status = %d", rec.Code)
	}
	if err := w.pool.QueryRow(ctx, `SELECT guide_published FROM apartment WHERE id = $1`, w.apt).Scan(&pub); err != nil || pub {
		t.Fatalf("after off guide_published = %v", pub)
	}
}
