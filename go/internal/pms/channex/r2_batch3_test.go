package channex

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestListThreadMessagesPaginatesBeyondTenAndSendReturnsID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			_, _ = w.Write([]byte(`{"data":{"id":"msg-ext-55","type":"message","attributes":{"message":"Hi","sender":"property"}}}`))
			return
		}
		page := r.URL.Query().Get("pagination[page]")
		if page == "1" {
			_, _ = w.Write([]byte(`{"data":[{"id":"m1","type":"message","attributes":{"message":"one","sender":"guest","inserted_at":"2026-12-08T10:00:00Z"}},{"id":"m2","type":"message","attributes":{"message":"two","sender":"property","inserted_at":"2026-12-08T10:01:00Z"}}],"meta":{"total":3,"limit":2,"page":1}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"m3","type":"message","attributes":{"message":"three","sender":"guest","inserted_at":"2026-12-08T10:02:00Z"}}],"meta":{"total":3,"limit":2,"page":2}}`))
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, APIKey: "k", MaxRetries: -1}
	msgs, err := c.ListThreadMessages(context.Background(), "thr-1")
	if err != nil || len(msgs) != 3 || msgs[2].ID != "m3" {
		t.Fatalf("paginated ListThreadMessages = %+v, err=%v; want 3 messages across 2 pages", msgs, err)
	}
	id, err := c.SendThreadMessageWithID(context.Background(), "thr-1", "Hi")
	if err != nil || id != "msg-ext-55" {
		t.Fatalf("SendThreadMessageWithID = %q, err=%v; want msg-ext-55", id, err)
	}
}
