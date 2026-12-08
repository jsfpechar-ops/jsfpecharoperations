package reviews

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/exceptions"
)

var testNow = time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)

func TestIsLowReviewThresholds(t *testing.T) {
	cases := []struct {
		score, scale float64
		low          bool
	}{{3.5, 5, true}, {4.5, 5, false}, {7.5, 10, true}, {9.0, 10, false}}
	for _, c := range cases {
		if got := IsLowReview(c.score, c.scale); got != c.low {
			t.Fatalf("IsLowReview(%v, %v) = %v, want %v", c.score, c.scale, got, c.low)
		}
	}
}

func TestUpsertLowRatingRaisesIdempotently(t *testing.T) {
	fx := newRvFixture("ultra")
	svc := Service{Store: fx.store, Raise: fx.raise.raise}
	in := ReviewInput{OwnerUserID: 7, Provider: "channex", ExternalID: "rv-1", OTAName: "ABB", OverallScore: 3.5, ScoreScale: 5}
	for i := 0; i < 2; i++ {
		if _, err := svc.UpsertReview(context.Background(), in, testNow); err != nil {
			t.Fatal(err)
		}
	}
	if len(fx.store.rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(fx.store.rows))
	}
	if len(fx.raise.inputs) != 2 {
		t.Fatalf("raise calls = %d, want 2", len(fx.raise.inputs))
	}
	for _, got := range fx.raise.inputs {
		if got.Code != exceptions.CodePMSLowReview || got.Severity != exceptions.SeverityWarning {
			t.Fatalf("exception = %s/%s, want pms_low_review/warning", got.Code, got.Severity)
		}
		if got.DedupeKey != fx.raise.inputs[0].DedupeKey {
			t.Fatalf("dedupe key changed: %q vs %q", got.DedupeKey, fx.raise.inputs[0].DedupeKey)
		}
	}
}

func TestUpsertHighRatingDoesNotRaise(t *testing.T) {
	fx := newRvFixture("ultra")
	svc := Service{Store: fx.store, Raise: fx.raise.raise}
	for i, in := range []ReviewInput{
		{OwnerUserID: 7, Provider: "channex", ExternalID: "a", OverallScore: 4.5, ScoreScale: 5},
		{OwnerUserID: 7, Provider: "channex", ExternalID: "b", OverallScore: 9.0, ScoreScale: 10},
	} {
		if _, err := svc.UpsertReview(context.Background(), in, testNow); err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
	}
	if len(fx.raise.inputs) != 0 {
		t.Fatalf("high ratings raised %d exceptions", len(fx.raise.inputs))
	}
}

func (s *fakeStore) addTenant(owner int64) int64 {
	return s.add(Review{OwnerUserID: owner, Provider: "channex", ExternalID: "rv-9", OverallScore: 3, ScoreScale: 5})
}

func TestReviewsCrossTenantIs404(t *testing.T) {
	fx := newRvFixture("ultra")
	id := strconv.FormatInt(fx.store.addTenant(8), 10)
	if rec := rvDo(DraftHandler(fx.deps), http.MethodPost, "/reviews/x/draft", id, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("draft cross-tenant: got %d, want 404", rec.Code)
	}
	if rec := rvDo(ReplyHandler(fx.deps), http.MethodPost, "/reviews/x/reply", id, url.Values{"reply": {"Děkujeme"}}); rec.Code != http.StatusNotFound {
		t.Fatalf("reply cross-tenant: got %d, want 404", rec.Code)
	}
	if len(fx.prov.replies) != 0 || len(fx.store.events) != 0 {
		t.Fatalf("cross-tenant reply reached provider or store: %v", fx.store.events)
	}
}

func TestReviewsNonUltraIs404(t *testing.T) {
	for _, plan := range []string{"standard", "max"} {
		fx := newRvFixture(plan)
		fx.store.addTenant(7)
		if rec := rvDo(PageHandler(fx.deps), http.MethodGet, "/reviews", "", nil); rec.Code != http.StatusNotFound {
			t.Fatalf("plan %s page: got %d, want 404", plan, rec.Code)
		}
		if rec := rvDo(ReplyHandler(fx.deps), http.MethodPost, "/reviews/1/reply", "1", url.Values{"reply": {"x"}}); rec.Code != http.StatusNotFound {
			t.Fatalf("plan %s reply: got %d, want 404", plan, rec.Code)
		}
		if len(fx.prov.replies) != 0 {
			t.Fatalf("plan %s reached provider", plan)
		}
	}
}

func TestReviewsCSRFRejected(t *testing.T) {
	fx := newRvFixture("ultra")
	id := strconv.FormatInt(fx.store.addTenant(7), 10)
	fx.csrfOK = false
	if rec := rvDo(ReplyHandler(fx.deps), http.MethodPost, "/reviews/x/reply", id, url.Values{"reply": {"x"}}); rec.Code != http.StatusForbidden {
		t.Fatalf("reply without CSRF: got %d, want 403", rec.Code)
	}
	if rec := rvDo(DraftHandler(fx.deps), http.MethodPost, "/reviews/x/draft", id, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("draft without CSRF: got %d, want 403", rec.Code)
	}
	if len(fx.prov.replies) != 0 || fx.store.rows[1].IsReplied {
		t.Fatalf("CSRF-rejected request ran")
	}
}

func TestReplyCallsProviderBeforeMarkingReplied(t *testing.T) {
	fx := newRvFixture("ultra")
	id := fx.store.addTenant(7)
	rec := rvDo(ReplyHandler(fx.deps), http.MethodPost, "/reviews/x/reply", strconv.FormatInt(id, 10), url.Values{"reply": {"Díky moc"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/reviews?tab=published&notice=posted" {
		t.Fatalf("reply: got %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if len(fx.prov.replies) != 1 || fx.prov.replies[0] != "rv-9|Díky moc" {
		t.Fatalf("provider replies = %v", fx.prov.replies)
	}
	if strings.Join(fx.store.events, ",") != "reply,mark" {
		t.Fatalf("event order = %v, want reply before mark", fx.store.events)
	}
	if !fx.store.rows[id].IsReplied {
		t.Fatal("row not marked replied")
	}
}

func TestDraftSavesOrRedirectsWhenUnavailable(t *testing.T) {
	fx := newRvFixture("ultra")
	id := fx.store.addTenant(7)
	idStr := strconv.FormatInt(id, 10)
	rec := rvDo(DraftHandler(fx.deps), http.MethodPost, "/reviews/x/draft", idStr, nil)
	if !strings.Contains(rec.Header().Get("Location"), "notice=draft_saved") || fx.store.rows[id].DraftReply == "" {
		t.Fatalf("draft not saved: %q", rec.Header().Get("Location"))
	}
	fx.drafter.err = ErrDraftUnavailable
	rec = rvDo(DraftHandler(fx.deps), http.MethodPost, "/reviews/x/draft", idStr, nil)
	if !strings.Contains(rec.Header().Get("Location"), "notice=draft_unavailable") {
		t.Fatalf("unavailable draft: got %q", rec.Header().Get("Location"))
	}
}

func TestPageFiltersByTab(t *testing.T) {
	fx := newRvFixture("ultra")
	fx.store.addTenant(7)
	done := fx.store.addTenant(7)
	fx.store.rows[done] = Review{ID: done, OwnerUserID: 7, IsReplied: true}
	if rec := rvDo(PageHandler(fx.deps), http.MethodGet, "/reviews", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("page: got %d", rec.Code)
	}
	if got := fx.renders[len(fx.renders)-1]; got.Tab != "needs_reply" || len(got.Items) != 1 {
		t.Fatalf("needs_reply tab = %+v", got)
	}
	rvDo(PageHandler(fx.deps), http.MethodGet, "/reviews?tab=published", "", nil)
	if got := fx.renders[len(fx.renders)-1]; got.Tab != "published" || len(got.Items) != 1 {
		t.Fatalf("published tab = %+v", got)
	}
}
