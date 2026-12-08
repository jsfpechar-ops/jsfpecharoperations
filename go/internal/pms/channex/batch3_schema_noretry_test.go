package channex

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestParseWebhookEventHandlesARIArrayPayload(t *testing.T) {
	body := []byte(`{"event":"ari","property_id":"prop-9","user_id":"u-own","payload":[{"availability":1,"date":"2026-12-10","room_type_id":"rt-1"}]}`)
	ev, err := ParseWebhookEvent(body)
	if err != nil {
		t.Fatalf("ARI array payload failed to parse: %v", err)
	}
	if ev.Event != "ari" || ev.PropertyID != "prop-9" || ev.UserID != "u-own" {
		t.Fatalf("got %+v", ev)
	}
}

func TestDecodeRealChannexThreadRelationshipsAndFractionalReviews(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/message_threads" {
			_, _ = w.Write([]byte(`{"data":[{"id":"thr-1","type":"message_thread","attributes":{"title":"Anna K.","provider":"BookingCom","is_closed":false,"last_message_received_at":"2026-12-08T10:00:00Z"},"relationships":{"property":{"data":{"id":"prop-1","type":"property"}},"booking":{"data":{"id":"bk-77","type":"booking"}}}}],"meta":{"total":1,"limit":100,"page":1}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"rev-9","type":"review","attributes":{"ota":"BookingCom","overall_score":9.2,"content":"Great flat","reviewer_name":"Anna K.","is_replied":false,"received_at":"2026-12-07T08:00:00Z"},"relationships":{"property":{"data":{"id":"prop-1","type":"property"}},"booking":{"data":{"id":"bk-77","type":"booking"}}}}],"meta":{"total":1,"limit":100,"page":1}}`))
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, APIKey: "k", MaxRetries: -1}
	threads, err := c.ListMessageThreads(context.Background(), "prop-1")
	if err != nil || len(threads) != 1 {
		t.Fatalf("threads=%+v err=%v", threads, err)
	}
	if threads[0].BookingID != "bk-77" || threads[0].PropertyID != "prop-1" || threads[0].OTAName != "BookingCom" || threads[0].Title != "Anna K." {
		t.Fatalf("thread relationships/provider not decoded: %+v", threads[0])
	}

	revs, err := c.ListReviews(context.Background(), "prop-1")
	if err != nil || len(revs) != 1 {
		t.Fatalf("reviews=%+v err=%v", revs, err)
	}
	if revs[0].OTAName != "BookingCom" || revs[0].OverallScore != 9.2 || revs[0].Comment != "Great flat" || revs[0].BookingID != "bk-77" || revs[0].ReviewerName != "Anna K." {
		t.Fatalf("review real schema not decoded: %+v", revs[0])
	}
}

func TestOutboundMessageAndReviewReplyNeverRetryOn5xx(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, APIKey: "k", MaxRetries: 3}
	if err := c.SendThreadMessage(context.Background(), "thr-1", "Hello"); err == nil {
		t.Fatal("expected error on 502")
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("SendThreadMessage retried: got %d HTTP calls, want exactly 1", got)
	}
	hits.Store(0)
	if err := c.ReplyReview(context.Background(), "rev-1", "Thanks!"); err == nil {
		t.Fatal("expected error on 502")
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("ReplyReview retried: got %d HTTP calls, want exactly 1", got)
	}
}
