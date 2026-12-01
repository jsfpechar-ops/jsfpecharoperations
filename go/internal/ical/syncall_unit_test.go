package ical

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPrepareFeedHTTPWithoutDB(t *testing.T) {
	const sampleICS = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:u-1\r\nDTSTART;VALUE=DATE:20261201\r\nDTEND;VALUE=DATE:20261203\r\nSUMMARY:Reserved\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write([]byte(sampleICS))
	}))
	defer srv.Close()

	opt := FetchOptions{AllowPrivate: true}
	prep, err := prepareFeed(context.Background(), Feed{ID: 1, URL: srv.URL + "/cal.ics"}, opt, nil)
	if err != nil {
		t.Fatalf("prepareFeed 200 failed: %v", err)
	}
	if prep.notModified || prep.unchanged || len(prep.events) != 1 || prep.events[0].UID != "u-1" {
		t.Fatalf("unexpected preparedFeed: %+v", prep)
	}

	etag := `"v1"`
	lastStatus := "ok"
	sha := prep.digest
	prep304, err := prepareFeed(context.Background(), Feed{ID: 1, URL: srv.URL + "/cal.ics", LastStatus: &lastStatus, BodySHA256: &sha, ETag: &etag}, opt, nil)
	if err != nil {
		t.Fatalf("prepareFeed 304 failed: %v", err)
	}
	if !prep304.notModified {
		t.Fatalf("expected notModified=true, got %+v", prep304)
	}
}

func TestSyncActiveFeedsSeparatesFetchAndApply(t *testing.T) {
	feeds := []Feed{{ID: 1}, {ID: 2}, {ID: 3}, {ID: 4}}
	var inFetch bool
	var events []string

	totals, err := syncActiveFeeds(
		context.Background(),
		feeds,
		func(_ context.Context, f Feed) (preparedFeed, error) {
			inFetch = true
			defer func() { inFetch = false }()
			events = append(events, "fetch")
			switch f.ID {
			case 1:
				return preparedFeed{}, nil
			case 2:
				return preparedFeed{notModified: true}, nil
			case 3:
				return preparedFeed{unchanged: true}, nil
			default:
				return preparedFeed{}, errors.New("http 503")
			}
		},
		func(_ context.Context, f Feed, prep preparedFeed) (SyncStats, error) {
			if inFetch {
				t.Fatalf("applyFn called while fetchFn still active for feed %d", f.ID)
			}
			events = append(events, "apply")
			if prep.notModified {
				return SyncStats{Outcome: "not_modified"}, nil
			}
			if prep.unchanged {
				return SyncStats{Outcome: "unchanged"}, nil
			}
			return SyncStats{Outcome: "changed", Created: 2, Updated: 1}, nil
		},
		func(_ context.Context, f Feed, _ error) error {
			if inFetch {
				t.Fatalf("failFn called while fetchFn still active for feed %d", f.ID)
			}
			events = append(events, "fail")
			return nil
		},
	)
	if err != nil {
		t.Fatalf("syncActiveFeeds error: %v", err)
	}
	if totals.Feeds != 4 || totals.Changed != 1 || totals.NotModified != 1 || totals.Unchanged != 1 || totals.Errors != 1 || totals.Created != 2 || totals.Updated != 1 {
		t.Fatalf("unexpected totals: %+v", totals)
	}
	wantSeq := []string{"fetch", "apply", "fetch", "apply", "fetch", "apply", "fetch", "fail"}
	if len(events) != len(wantSeq) {
		t.Fatalf("events = %v, want %v", events, wantSeq)
	}
	for i := range wantSeq {
		if events[i] != wantSeq[i] {
			t.Fatalf("events[%d] = %q, want %q (full=%v)", i, events[i], wantSeq[i], events)
		}
	}
}
