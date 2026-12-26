package ical

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ubyport"
)

func icsDoc(events ...string) string {
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//test//EN\r\n" + strings.Join(events, "") + "END:VCALENDAR\r\n"
}

func icsEvent(uid, from, to, summary string, extra ...string) string {
	s := "BEGIN:VEVENT\r\nUID:" + uid + "\r\nDTSTART;VALUE=DATE:" + from +
		"\r\nDTEND;VALUE=DATE:" + to + "\r\nSUMMARY:" + summary + "\r\n"
	for _, e := range extra {
		s += e + "\r\n"
	}
	return s + "END:VEVENT\r\n"
}

func newIcalFeed(t *testing.T, pool *pgxpool.Pool, apartmentID int64, url string) Feed {
	t.Helper()
	var id int64
	must(t, pool.QueryRow(context.Background(),
		`INSERT INTO ical_feed (apartment_id, url, created_at) VALUES ($1, $2, $3) RETURNING id`,
		apartmentID, url, ubyport.UTCNow()).Scan(&id))
	return reloadFeed(t, pool, id)
}

func reloadFeed(t *testing.T, pool *pgxpool.Pool, id int64) Feed {
	t.Helper()
	var f Feed
	must(t, pool.QueryRow(context.Background(),
		`SELECT id, apartment_id, url, own_name, label, last_status, body_sha256, etag, last_modified
		   FROM ical_feed WHERE id = $1`, id).Scan(&f.ID, &f.ApartmentID, &f.URL, &f.OwnName,
		&f.Label, &f.LastStatus, &f.BodySHA256, &f.ETag, &f.LastModified))
	return f
}

// seedStay inserts an active stay that came from the feed.
func seedStay(t *testing.T, pool *pgxpool.Pool, apartmentID, feedID int64, uid, from, to string) int64 {
	t.Helper()
	var id int64
	must(t, pool.QueryRow(context.Background(),
		`INSERT INTO reservation (apartment_id, ical_feed_id, source, uid, date_from, date_to,
		   status, created_at, updated_at)
		 VALUES ($1, $2, 'ical', $3, $4, $5, 'active', $6, $6) RETURNING id`,
		apartmentID, feedID, uid, from, to, ubyport.UTCNow()).Scan(&id))
	return id
}

// runSync reconciles calendar text supplied directly, so no network is used.
func runSync(t *testing.T, pool *pgxpool.Pool, feed Feed, text string) SyncStats {
	t.Helper()
	stats, err := SyncFeed(context.Background(), pool, noEnv, feed, FetchOptions{}, &text)
	must(t, err)
	return stats
}

func TestBodyDigest(t *testing.T) {
	const want = "b4391efc6d114e800bf5a7eea843edbfdaa2ccfcb99d597a50dc2b0e42443c18" // Python body_digest
	if got := BodyDigest("BEGIN:VCALENDAR\r\nDTSTAMP:20260101T000000Z\r\nUID:a\r\nEND:VCALENDAR\r\n"); got != want {
		t.Errorf("digest = %s, want %s", got, want)
	}
	if got := BodyDigest("BEGIN:VCALENDAR\r\ndtstamp;TZID=UTC:20990101T000000Z\r\nUID:a\r\nEND:VCALENDAR\r\n"); got != want {
		t.Errorf("DTSTAMP must not change the digest: %s", got)
	}
	if got := BodyDigest("BEGIN:VCALENDAR\nUID:a\nEND:VCALENDAR\n"); got != want {
		t.Errorf("CRLF must normalise to LF: %s", got)
	}
}

func TestSyncFeedCreatesAndUpdates(t *testing.T) {
	pool := testPool(t)
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/cal.ics")

	st := runSync(t, pool, feed, icsDoc(icsEvent("u1", "20270301", "20270305", "Guest A")))
	if st.Created != 1 || st.Outcome != "changed" || st.Error != "" {
		t.Fatalf("first sync: %+v", st)
	}
	if got := scalarText(t, pool, `SELECT date_from FROM reservation WHERE uid = 'u1'`); got != "2027-03-01" {
		t.Errorf("date_from = %q", got)
	}
	if got := scalarText(t, pool, `SELECT last_status FROM ical_feed WHERE id = $1`, feed.ID); got != "ok" {
		t.Errorf("last_status = %q", got)
	}

	feed = reloadFeed(t, pool, feed.ID)
	st = runSync(t, pool, feed, icsDoc(icsEvent("u1", "20270302", "20270306", "Guest A")))
	if st.Updated != 1 || st.Created != 0 {
		t.Fatalf("date move: %+v", st)
	}
	if got := scalarText(t, pool, `SELECT date_from FROM reservation WHERE uid = 'u1'`); got != "2027-03-02" {
		t.Errorf("moved date_from = %q", got)
	}
}

func TestSyncFeedUnchangedAndRevive(t *testing.T) {
	pool := testPool(t)
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/cal.ics")
	text := icsDoc(icsEvent("u1", "20270301", "20270305", "Guest A"))
	runSync(t, pool, feed, text)

	feed = reloadFeed(t, pool, feed.ID)
	if st := runSync(t, pool, feed, text); st.Outcome != "unchanged" {
		t.Fatalf("second identical run: %+v", st)
	}

	// The stay was cancelled, then the calendar lists it again with new wording.
	_, err := pool.Exec(context.Background(), `UPDATE reservation SET status = 'cancelled' WHERE uid = 'u1'`)
	must(t, err)
	st := runSync(t, pool, feed, icsDoc(icsEvent("u1", "20270301", "20270305", "Guest A renamed")))
	if st.Updated != 1 {
		t.Fatalf("revive: %+v", st)
	}
	if got := scalarText(t, pool, `SELECT status FROM reservation WHERE uid = 'u1'`); got != "active" {
		t.Errorf("revived status = %q", got)
	}
}

func TestSyncFeedBlockKeepsStay(t *testing.T) {
	pool := testPool(t)
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/cal.ics")
	stay := seedStay(t, pool, aid, feed.ID, "u1", "2027-03-01", "2027-03-05")

	st := runSync(t, pool, feed, icsDoc(icsEvent("u1", "20270301", "20270305", "Not available")))
	if st.BlocksSkipped != 1 || st.Created != 0 {
		t.Fatalf("block: %+v", st)
	}
	if got := scalarText(t, pool, `SELECT status FROM reservation WHERE id = $1`, stay); got != "active" {
		t.Errorf("stay status after block = %q", got)
	}
}

func TestSyncFeedCancelEvent(t *testing.T) {
	pool := testPool(t)
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/cal.ics")
	stay := seedStay(t, pool, aid, feed.ID, "u1", "2027-03-01", "2027-03-05")

	st := runSync(t, pool, feed, icsDoc(icsEvent("u1", "20270301", "20270305", "Guest A", "STATUS:CANCELLED")))
	if st.Cancelled != 1 {
		t.Fatalf("cancel event: %+v", st)
	}
	if got := scalarText(t, pool, `SELECT status FROM reservation WHERE id = $1`, stay); got != "cancelled" {
		t.Errorf("status = %q", got)
	}
}

func TestSyncFeedDuplicateUIDAlert(t *testing.T) {
	pool := testPool(t)
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/cal.ics")

	st := runSync(t, pool, feed, icsDoc(
		icsEvent("d1", "20270301", "20270305", "Guest A"),
		icsEvent("d1", "20270310", "20270312", "Guest B")))
	if st.Created != 1 {
		t.Fatalf("duplicate uid: %+v", st)
	}
	if n := openAlerts(t, pool, fmt.Sprintf("feed_duplicate_uid:%d", feed.ID)); n != 1 {
		t.Errorf("duplicate alert open = %d, want 1", n)
	}
}

func TestSyncFeedMovedAfterReport(t *testing.T) {
	pool := testPool(t)
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/cal.ics")
	stay := seedStay(t, pool, aid, feed.ID, "u1", "2027-03-01", "2027-03-05")
	seedGuest(t, pool, stay, "sent", "2027-03-01", "2027-03-05")

	st := runSync(t, pool, feed, icsDoc(icsEvent("u1", "20270302", "20270306", "Guest A")))
	if st.Updated != 1 {
		t.Fatalf("move: %+v", st)
	}
	if n := openAlerts(t, pool, fmt.Sprintf("moved_after_report:%d", stay)); n != 1 {
		t.Errorf("moved_after_report open = %d, want 1", n)
	}
}

func TestSyncFeedDatesInFlightKeepsDigest(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/cal.ics")
	stay := seedStay(t, pool, aid, feed.ID, "u1", "2027-03-01", "2027-03-05")
	g := seedGuest(t, pool, stay, "pending", "2027-03-01", "2027-03-05")
	var sub int64
	must(t, pool.QueryRow(ctx,
		`INSERT INTO submission (apartment_id, created_at, state) VALUES ($1, $2, 'running') RETURNING id`,
		aid, ubyport.UTCNow()).Scan(&sub))
	_, err := pool.Exec(ctx, `UPDATE guest SET submission_id = $1 WHERE id = $2`, sub, g)
	must(t, err)

	runSync(t, pool, feed, icsDoc(icsEvent("u1", "20270302", "20270306", "Guest A")))
	if got := scalarText(t, pool, `SELECT date_from FROM reservation WHERE id = $1`, stay); got != "2027-03-01" {
		t.Errorf("in-flight stay moved to %q", got)
	}
	if got := scalarText(t, pool, `SELECT COALESCE(body_sha256, '') FROM ical_feed WHERE id = $1`, feed.ID); got != "" {
		t.Errorf("digest stored while in flight: %q", got)
	}
}

func TestSyncFeedIncompleteKeepsStays(t *testing.T) {
	pool := testPool(t)
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/cal.ics")
	for _, uid := range []string{"u1", "u2", "u3", "u4"} {
		seedStay(t, pool, aid, feed.ID, uid, "2027-03-01", "2027-03-05")
	}

	st := runSync(t, pool, feed, icsDoc(icsEvent("u1", "20270301", "20270305", "Guest A")))
	if st.Cancelled != 0 {
		t.Fatalf("incomplete feed cancelled %d stays", st.Cancelled)
	}
	if n := scalarInt(t, pool, `SELECT COUNT(*) FROM reservation WHERE ical_feed_id = $1 AND status = 'active'`, feed.ID); n != 4 {
		t.Errorf("active stays = %d, want 4", n)
	}
	if got := scalarText(t, pool, `SELECT last_status FROM ical_feed WHERE id = $1`, feed.ID); got != "suspect" {
		t.Errorf("last_status = %q, want suspect", got)
	}
	if n := openAlerts(t, pool, fmt.Sprintf("feed_incomplete:%d", feed.ID)); n != 1 {
		t.Errorf("feed_incomplete open = %d, want 1", n)
	}
}

func TestSyncFeedVanishedStayCancelled(t *testing.T) {
	pool := testPool(t)
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/cal.ics")
	seedStay(t, pool, aid, feed.ID, "u1", "2027-03-01", "2027-03-05")
	seedStay(t, pool, aid, feed.ID, "u2", "2027-04-01", "2027-04-05")

	st := runSync(t, pool, feed, icsDoc(
		icsEvent("u1", "20270301", "20270305", "Guest A"),
		icsEvent("u3", "20270501", "20270505", "Guest C")))
	if st.Created != 1 || st.Cancelled != 1 {
		t.Fatalf("vanished: %+v", st)
	}
	if got := scalarText(t, pool, `SELECT status FROM reservation WHERE uid = 'u2'`); got != "cancelled" {
		t.Errorf("u2 status = %q", got)
	}
	if got := scalarText(t, pool, `SELECT status FROM reservation WHERE uid = 'u1'`); got != "active" {
		t.Errorf("u1 status = %q", got)
	}
}

func TestSyncFeedNotModified(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	aid := seedApartment(t, pool)
	body := icsDoc(icsEvent("u1", "20270301", "20270305", "Guest A"))
	base, opt, _ := newFeed(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		fmt.Fprint(w, body)
	})
	feed := newIcalFeed(t, pool, aid, base+"/cal.ics")

	st, err := SyncFeed(ctx, pool, noEnv, feed, opt, nil)
	must(t, err)
	if st.Outcome != "changed" || st.Created != 1 {
		t.Fatalf("first fetch: %+v", st)
	}
	feed = reloadFeed(t, pool, feed.ID)
	st, err = SyncFeed(ctx, pool, noEnv, feed, opt, nil)
	must(t, err)
	if st.Outcome != "not_modified" || st.Error != "" {
		t.Fatalf("conditional fetch: %+v", st)
	}
	if n := scalarInt(t, pool, `SELECT COUNT(*) FROM reservation WHERE ical_feed_id = $1`, feed.ID); n != 1 {
		t.Errorf("reservations = %d, want 1", n)
	}
}

func TestUpdateReservationUnlessClaimed(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/race.ics")
	stay := seedStay(t, pool, aid, feed.ID, "u-race", "2027-04-01", "2027-04-05")
	g := seedGuest(t, pool, stay, "pending", "2027-04-01", "2027-04-05")
	_, err := pool.Exec(ctx, `INSERT INTO submission_claim (guest_id, claim_token, claimed_at) VALUES ($1, 'race', $2)`,
		g, epochSeconds())
	must(t, err)
	cols := map[string]any{"date_from": "2027-04-02", "date_to": "2027-04-06", "updated_at": ubyport.UTCNow()}
	ok, err := updateReservationUnlessClaimed(ctx, pool, stay, "2027-04-01", "2027-04-05", cols, nil)
	must(t, err)
	if ok {
		t.Fatal("date move applied while a live claim was held")
	}
	if got := scalarText(t, pool, `SELECT date_from FROM reservation WHERE id = $1`, stay); got != "2027-04-01" {
		t.Fatalf("date_from = %q, want unchanged", got)
	}
	_, err = pool.Exec(ctx, `DELETE FROM submission_claim WHERE guest_id = $1`, g)
	must(t, err)
	ok, err = updateReservationUnlessClaimed(ctx, pool, stay, "2027-04-01", "2027-04-05", cols, nil)
	must(t, err)
	if !ok {
		t.Fatal("date move skipped after the claim was released")
	}
	if got := scalarText(t, pool, `SELECT date_from FROM reservation WHERE id = $1`, stay); got != "2027-04-02" {
		t.Fatalf("date_from = %q, want 2027-04-02", got)
	}
}

func TestSyncFeedDefersDateMoveWhenClaimLandsAfterPrecheck(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/late-claim.ics")
	stay := seedStay(t, pool, aid, feed.ID, "u-late", "2027-05-01", "2027-05-05")
	g := seedGuest(t, pool, stay, "pending", "2027-05-01", "2027-05-05")
	_, err := pool.Exec(ctx, `UPDATE reservation SET summary = 'Old' WHERE id = $1`, stay)
	must(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO submission_claim (guest_id, claim_token, claimed_at) VALUES ($1, 'race', $2)`,
		g, epochSeconds())
	must(t, err)
	orig := sendInFlightFn
	sendInFlightFn = func(context.Context, *pgxpool.Pool, int64) (bool, error) { return false, nil }
	t.Cleanup(func() { sendInFlightFn = orig })

	st := runSync(t, pool, feed, icsDoc(icsEvent("u-late", "20270502", "20270506", "Guest B")))

	if got := scalarText(t, pool, `SELECT date_from FROM reservation WHERE id = $1`, stay); got != "2027-05-01" {
		t.Errorf("date_from = %q, want unchanged", got)
	}
	if got := scalarText(t, pool, `SELECT summary FROM reservation WHERE id = $1`, stay); got != "Guest B" {
		t.Errorf("summary = %q, want the non-date change written", got)
	}
	if st.Updated != 1 {
		t.Errorf("Updated = %d, want 1", st.Updated)
	}
	if got := scalarText(t, pool, `SELECT COALESCE(body_sha256, '') FROM ical_feed WHERE id = $1`, feed.ID); got != "" {
		t.Errorf("digest stored after a deferred move: %q", got)
	}
	if got := scalarText(t, pool, `SELECT stay_from FROM guest WHERE id = $1`, g); got != "2027-05-01" {
		t.Errorf("guest stay_from = %q, want not refitted", got)
	}
}

func TestUpdateReservationUnlessClaimedWaitsForClaimLock(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/lock.ics")
	stay := seedStay(t, pool, aid, feed.ID, "u-lock", "2027-06-01", "2027-06-05")
	g := seedGuest(t, pool, stay, "pending", "2027-06-01", "2027-06-05")
	tx, err := pool.Begin(ctx)
	must(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), $2)`, "guest", int32(g))
	must(t, err)
	_, err = tx.Exec(ctx, `INSERT INTO submission_claim (guest_id, claim_token, claimed_at) VALUES ($1, 'late', $2)`,
		g, epochSeconds())
	must(t, err)
	type result struct {
		ok  bool
		err error
	}
	done := make(chan result, 1)
	go func() {
		cols := map[string]any{"date_from": "2027-06-02", "date_to": "2027-06-06", "updated_at": ubyport.UTCNow()}
		ok, err := updateReservationUnlessClaimed(ctx, pool, stay, "2027-06-01", "2027-06-05", cols, nil)
		done <- result{ok, err}
	}()
	select {
	case r := <-done:
		t.Fatalf("returned before the claim committed: %+v", r)
	case <-time.After(300 * time.Millisecond):
	}
	must(t, tx.Commit(ctx))
	select {
	case r := <-done:
		must(t, r.err)
		if r.ok {
			t.Fatal("date move applied although a claim committed first")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("helper still blocked after the claim committed")
	}
	if got := scalarText(t, pool, `SELECT date_from FROM reservation WHERE id = $1`, stay); got != "2027-06-01" {
		t.Fatalf("date_from = %q, want unchanged", got)
	}
}

func TestSyncFeedCancelEventDeferredWhileClaimLive(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/cancel-claim.ics")
	stay := seedStay(t, pool, aid, feed.ID, "u-cc", "2999-03-01", "2999-03-05")
	g := seedGuest(t, pool, stay, "pending", "2999-03-01", "2999-03-05")
	_, err := pool.Exec(ctx, `INSERT INTO submission_claim (guest_id, claim_token, claimed_at) VALUES ($1, 'race', $2)`,
		g, epochSeconds())
	must(t, err)
	doc := icsDoc(icsEvent("u-cc", "29990301", "29990305", "Guest A", "STATUS:CANCELLED"))

	st := runSync(t, pool, feed, doc)

	if got := scalarText(t, pool, `SELECT status FROM reservation WHERE id = $1`, stay); got != "active" {
		t.Errorf("status = %q, want active while a claim is live", got)
	}
	if st.Cancelled != 0 {
		t.Errorf("Cancelled = %d, want 0", st.Cancelled)
	}
	if got := scalarText(t, pool, `SELECT COALESCE(body_sha256, '') FROM ical_feed WHERE id = $1`, feed.ID); got != "" {
		t.Errorf("digest stored after a deferred cancel: %q", got)
	}

	_, err = pool.Exec(ctx, `DELETE FROM submission_claim WHERE guest_id = $1`, g)
	must(t, err)

	st = runSync(t, pool, feed, doc)

	if got := scalarText(t, pool, `SELECT status FROM reservation WHERE id = $1`, stay); got != "cancelled" || st.Cancelled != 1 {
		t.Errorf("after the claim ended: status = %q, Cancelled = %d, want cancelled and 1", got, st.Cancelled)
	}
}

func TestSyncFeedVanishedStayDeferredWhileClaimLive(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/vanish-claim.ics")
	seedStay(t, pool, aid, feed.ID, "u1", "2999-03-01", "2999-03-05")
	gone := seedStay(t, pool, aid, feed.ID, "u2", "2999-04-01", "2999-04-05")
	g := seedGuest(t, pool, gone, "pending", "2999-04-01", "2999-04-05")
	_, err := pool.Exec(ctx, `INSERT INTO submission_claim (guest_id, claim_token, claimed_at) VALUES ($1, 'race', $2)`,
		g, epochSeconds())
	must(t, err)
	doc := icsDoc(icsEvent("u1", "29990301", "29990305", "Guest A"))

	st := runSync(t, pool, feed, doc)

	if got := scalarText(t, pool, `SELECT status FROM reservation WHERE id = $1`, gone); got != "active" {
		t.Errorf("status = %q, want active while a claim is live", got)
	}
	if st.Cancelled != 0 {
		t.Errorf("Cancelled = %d, want 0", st.Cancelled)
	}
	if got := scalarText(t, pool, `SELECT COALESCE(body_sha256, '') FROM ical_feed WHERE id = $1`, feed.ID); got != "" {
		t.Errorf("digest stored after a deferred cancel: %q", got)
	}

	_, err = pool.Exec(ctx, `DELETE FROM submission_claim WHERE guest_id = $1`, g)
	must(t, err)
	st = runSync(t, pool, feed, doc)

	if got := scalarText(t, pool, `SELECT status FROM reservation WHERE id = $1`, gone); got != "cancelled" || st.Cancelled != 1 {
		t.Errorf("after the claim ended: status = %q, Cancelled = %d, want cancelled and 1", got, st.Cancelled)
	}
}

func TestDateMoveFitsGuestWindowsInTheSameTransaction(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/fit-tx.ics")
	stay := seedStay(t, pool, aid, feed.ID, "u-fit-tx", "2027-08-01", "2027-08-05")
	g := seedGuest(t, pool, stay, "pending", "2027-08-01", "2027-08-05")
	cols := map[string]any{"date_from": "2027-08-10", "date_to": "2027-08-14", "updated_at": ubyport.UTCNow()}
	move := &dateMove{ApartmentID: aid, NewFrom: "2027-08-10", NewTo: "2027-08-14"}
	ok, err := updateReservationUnlessClaimed(ctx, pool, stay, "2027-08-01", "2027-08-05", cols, move)
	must(t, err)
	if !ok {
		t.Fatal("date move skipped without a claim")
	}
	if got := scalarText(t, pool, `SELECT date_from || ' ' || date_to FROM reservation WHERE id = $1`, stay); got != "2027-08-10 2027-08-14" {
		t.Fatalf("stay = %q", got)
	}
	if got := scalarText(t, pool, `SELECT stay_from || ' ' || stay_to FROM guest WHERE id = $1`, g); got != "2027-08-10 2027-08-14" {
		t.Fatalf("guest window = %q, want fitted with the move", got)
	}
	if move.Fitted != 1 {
		t.Fatalf("Fitted = %d, want 1", move.Fitted)
	}
	if n := scalarInt(t, pool, `SELECT COUNT(*) FROM audit WHERE action = 'guest_stay_window_fitted'`); n != 1 {
		t.Fatalf("audit rows = %d, want 1", n)
	}
}

func TestDeferredDateMoveChangesNeitherStayNorWindows(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/defer-tx.ics")
	stay := seedStay(t, pool, aid, feed.ID, "u-defer-tx", "2027-09-01", "2027-09-05")
	g := seedGuest(t, pool, stay, "pending", "2027-09-01", "2027-09-05")
	_, err := pool.Exec(ctx, `INSERT INTO submission_claim (guest_id, claim_token, claimed_at) VALUES ($1, 'race', $2)`,
		g, epochSeconds())
	must(t, err)
	cols := map[string]any{"date_from": "2027-09-10", "date_to": "2027-09-14", "updated_at": ubyport.UTCNow()}
	check := func(wantStay, wantWindow string) {
		t.Helper()
		if got := scalarText(t, pool, `SELECT date_from || ' ' || date_to FROM reservation WHERE id = $1`, stay); got != wantStay {
			t.Fatalf("stay = %q, want %q", got, wantStay)
		}
		if got := scalarText(t, pool, `SELECT stay_from || ' ' || stay_to FROM guest WHERE id = $1`, g); got != wantWindow {
			t.Fatalf("guest window = %q, want %q", got, wantWindow)
		}
	}
	move := &dateMove{ApartmentID: aid, NewFrom: "2027-09-10", NewTo: "2027-09-14"}
	ok, err := updateReservationUnlessClaimed(ctx, pool, stay, "2027-09-01", "2027-09-05", cols, move)
	must(t, err)
	if ok || move.Reason != "claimed" || move.Fitted != 0 {
		t.Fatalf("live claim: ok=%v reason=%q fitted=%d", ok, move.Reason, move.Fitted)
	}
	check("2027-09-01 2027-09-05", "2027-09-01 2027-09-05")

	_, err = pool.Exec(ctx, `DELETE FROM submission_claim WHERE guest_id = $1`, g)
	must(t, err)
	move = &dateMove{ApartmentID: aid, NewFrom: "2027-09-10", NewTo: "2027-09-14"}
	ok, err = updateReservationUnlessClaimed(ctx, pool, stay, "2027-09-02", "2027-09-05", cols, move)
	must(t, err)
	if ok || move.Reason != "changed" || move.Fitted != 0 {
		t.Fatalf("stored dates moved: ok=%v reason=%q fitted=%d", ok, move.Reason, move.Fitted)
	}
	check("2027-09-01 2027-09-05", "2027-09-01 2027-09-05")
}

func seedSubmission(t *testing.T, pool *pgxpool.Pool, aid, guestID int64, state string, age time.Duration, point bool) int64 {
	t.Helper()
	created := time.Now().UTC().Add(-age).Format("2006-01-02T15:04:05") + "+00:00"
	var id int64
	must(t, pool.QueryRow(context.Background(),
		`INSERT INTO submission (apartment_id, created_at, mode, state, guest_ids)
		 VALUES ($1, $2, 'auto', $3, $4) RETURNING id`,
		aid, created, state, fmt.Sprintf("[%d]", guestID)).Scan(&id))
	if point {
		_, err := pool.Exec(context.Background(), `UPDATE guest SET submission_id = $1 WHERE id = $2`, id, guestID)
		must(t, err)
	}
	return id
}

func TestSyncFeedCancelEventWithUnconfirmedFilingCancelsAndAlerts(t *testing.T) {
	pool := testPool(t)
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/cancel-unknown.ics")
	stay := seedStay(t, pool, aid, feed.ID, "u-cu", "2999-03-01", "2999-03-05")
	g := seedGuest(t, pool, stay, "pending", "2999-03-01", "2999-03-05")
	seedSubmission(t, pool, aid, g, "outcome_unknown", 0, true)
	doc := icsDoc(icsEvent("u-cu", "29990301", "29990305", "Guest A", "STATUS:CANCELLED"))

	st := runSync(t, pool, feed, doc)

	if got := scalarText(t, pool, `SELECT status FROM reservation WHERE id = $1`, stay); got != "cancelled" || st.Cancelled != 1 {
		t.Errorf("status = %q, Cancelled = %d, want cancelled and 1", got, st.Cancelled)
	}
	if n := openAlerts(t, pool, fmt.Sprintf("cancelled_filing_unconfirmed:%d", stay)); n != 1 {
		t.Errorf("cancelled_filing_unconfirmed alerts = %d, want 1", n)
	}
}

func TestSyncFeedCancelEventWithSettledFilingRaisesNoUnconfirmedAlert(t *testing.T) {
	pool := testPool(t)
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/cancel-ok.ics")
	stay := seedStay(t, pool, aid, feed.ID, "u-co", "2999-03-01", "2999-03-05")
	g := seedGuest(t, pool, stay, "pending", "2999-03-01", "2999-03-05")
	seedSubmission(t, pool, aid, g, "ok", 0, true)
	doc := icsDoc(icsEvent("u-co", "29990301", "29990305", "Guest A", "STATUS:CANCELLED"))

	runSync(t, pool, feed, doc)

	if got := scalarText(t, pool, `SELECT status FROM reservation WHERE id = $1`, stay); got != "cancelled" {
		t.Errorf("status = %q, want cancelled", got)
	}
	if n := openAlerts(t, pool, fmt.Sprintf("cancelled_filing_unconfirmed:%d", stay)); n != 0 {
		t.Errorf("alerts = %d, want 0", n)
	}
}

func TestSyncFeedFreshRunningFilingDefersTheCancel(t *testing.T) {
	pool := testPool(t)
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/cancel-running.ics")
	stay := seedStay(t, pool, aid, feed.ID, "u-cr", "2999-03-01", "2999-03-05")
	g := seedGuest(t, pool, stay, "pending", "2999-03-01", "2999-03-05")
	sub := seedSubmission(t, pool, aid, g, "running", 0, false)
	_, err := pool.Exec(context.Background(),
		`INSERT INTO submission_claim (guest_id, claim_token, claimed_at) VALUES ($1, 'old', $2)`, g, epochSeconds()-3600)
	must(t, err)
	doc := icsDoc(icsEvent("u-cr", "29990301", "29990305", "Guest A", "STATUS:CANCELLED"))

	st := runSync(t, pool, feed, doc)

	if got := scalarText(t, pool, `SELECT status FROM reservation WHERE id = $1`, stay); got != "active" || st.Cancelled != 0 {
		t.Errorf("status = %q, Cancelled = %d, want active and 0", got, st.Cancelled)
	}
	if got := scalarText(t, pool, `SELECT COALESCE(body_sha256, '') FROM ical_feed WHERE id = $1`, feed.ID); got != "" {
		t.Errorf("digest stored after a deferred cancel: %q", got)
	}
	if n := openAlerts(t, pool, fmt.Sprintf("cancelled_filing_unconfirmed:%d", stay)); n != 0 {
		t.Errorf("alerts = %d, want 0 while deferred", n)
	}

	_, err = pool.Exec(context.Background(), `UPDATE submission SET state = 'outcome_unknown' WHERE id = $1`, sub)
	must(t, err)
	_, err = pool.Exec(context.Background(), `UPDATE guest SET submission_id = $1 WHERE id = $2`, sub, g)
	must(t, err)

	st = runSync(t, pool, feed, doc)

	if got := scalarText(t, pool, `SELECT status FROM reservation WHERE id = $1`, stay); got != "cancelled" || st.Cancelled != 1 {
		t.Errorf("after recovery: status = %q, Cancelled = %d, want cancelled and 1", got, st.Cancelled)
	}
	if n := openAlerts(t, pool, fmt.Sprintf("cancelled_filing_unconfirmed:%d", stay)); n != 1 {
		t.Errorf("alerts = %d, want 1", n)
	}
}

func TestSyncFeedOldRunningFilingDoesNotHoldTheCancel(t *testing.T) {
	pool := testPool(t)
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/cancel-old-running.ics")
	stay := seedStay(t, pool, aid, feed.ID, "u-cold", "2999-03-01", "2999-03-05")
	g := seedGuest(t, pool, stay, "pending", "2999-03-01", "2999-03-05")
	seedSubmission(t, pool, aid, g, "running", 2*time.Hour, false)
	doc := icsDoc(icsEvent("u-cold", "29990301", "29990305", "Guest A", "STATUS:CANCELLED"))

	st := runSync(t, pool, feed, doc)

	if got := scalarText(t, pool, `SELECT status FROM reservation WHERE id = $1`, stay); got != "cancelled" || st.Cancelled != 1 {
		t.Errorf("status = %q, Cancelled = %d, want cancelled and 1", got, st.Cancelled)
	}
	if n := openAlerts(t, pool, fmt.Sprintf("cancelled_filing_unconfirmed:%d", stay)); n != 1 {
		t.Errorf("alerts = %d, want 1", n)
	}
}

func TestSyncFeedVanishedStayWithUnconfirmedFilingCancelsAndAlerts(t *testing.T) {
	pool := testPool(t)
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/vanish-unknown.ics")
	seedStay(t, pool, aid, feed.ID, "u1", "2999-03-01", "2999-03-05")
	gone := seedStay(t, pool, aid, feed.ID, "u2", "2999-04-01", "2999-04-05")
	g := seedGuest(t, pool, gone, "pending", "2999-04-01", "2999-04-05")
	seedSubmission(t, pool, aid, g, "outcome_unknown", 0, true)
	doc := icsDoc(icsEvent("u1", "29990301", "29990305", "Guest A"))

	st := runSync(t, pool, feed, doc)

	if got := scalarText(t, pool, `SELECT status FROM reservation WHERE id = $1`, gone); got != "cancelled" || st.Cancelled != 1 {
		t.Errorf("status = %q, Cancelled = %d, want cancelled and 1", got, st.Cancelled)
	}
	if n := openAlerts(t, pool, fmt.Sprintf("cancelled_filing_unconfirmed:%d", gone)); n != 1 {
		t.Errorf("alerts = %d, want 1", n)
	}
}

func TestSyncFeedVanishedStayWithFreshRunningFilingIsDeferred(t *testing.T) {
	pool := testPool(t)
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/vanish-running.ics")
	seedStay(t, pool, aid, feed.ID, "u1", "2999-03-01", "2999-03-05")
	gone := seedStay(t, pool, aid, feed.ID, "u2", "2999-04-01", "2999-04-05")
	g := seedGuest(t, pool, gone, "pending", "2999-04-01", "2999-04-05")
	seedSubmission(t, pool, aid, g, "running", 0, false)
	doc := icsDoc(icsEvent("u1", "29990301", "29990305", "Guest A"))

	st := runSync(t, pool, feed, doc)

	if got := scalarText(t, pool, `SELECT status FROM reservation WHERE id = $1`, gone); got != "active" || st.Cancelled != 0 {
		t.Errorf("status = %q, Cancelled = %d, want active and 0", got, st.Cancelled)
	}
	if got := scalarText(t, pool, `SELECT COALESCE(body_sha256, '') FROM ical_feed WHERE id = $1`, feed.ID); got != "" {
		t.Errorf("digest stored after a deferred cancel: %q", got)
	}
}

func TestSyncFeedDateMoveWaitsForCrashStuckRunningBatchThenLands(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/move-running.ics")
	stay := seedStay(t, pool, aid, feed.ID, "u-mr", "2999-03-01", "2999-03-05")
	g := seedGuest(t, pool, stay, "pending", "2999-03-01", "2999-03-05")
	sub := seedSubmission(t, pool, aid, g, "running", 0, false)
	doc := icsDoc(icsEvent("u-mr", "29990302", "29990306", "Guest A"))

	runSync(t, pool, feed, doc)

	if got := scalarText(t, pool, `SELECT date_from FROM reservation WHERE id = $1`, stay); got != "2999-03-01" {
		t.Errorf("stay moved over a crash-stuck running batch: %q", got)
	}
	if got := scalarText(t, pool, `SELECT stay_from FROM guest WHERE id = $1`, g); got != "2999-03-01" {
		t.Errorf("guest window moved over a crash-stuck running batch: %q", got)
	}
	if got := scalarText(t, pool, `SELECT COALESCE(body_sha256, '') FROM ical_feed WHERE id = $1`, feed.ID); got != "" {
		t.Errorf("digest stored while deferred: %q", got)
	}

	_, err := pool.Exec(ctx, `UPDATE submission SET state = 'ok' WHERE id = $1`, sub)
	must(t, err)

	runSync(t, pool, feed, doc)

	if got := scalarText(t, pool, `SELECT date_from FROM reservation WHERE id = $1`, stay); got != "2999-03-02" {
		t.Errorf("after the batch settled: date_from = %q, want 2999-03-02", got)
	}
}

func TestSyncFeedOldRunningBatchStillDefersTheDateMove(t *testing.T) {
	pool := testPool(t)
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/move-old-running.ics")
	stay := seedStay(t, pool, aid, feed.ID, "u-mo", "2999-03-01", "2999-03-05")
	g := seedGuest(t, pool, stay, "pending", "2999-03-01", "2999-03-05")
	seedSubmission(t, pool, aid, g, "running", 3*time.Hour, false)

	runSync(t, pool, feed, icsDoc(icsEvent("u-mo", "29990302", "29990306", "Guest A")))

	if got := scalarText(t, pool, `SELECT date_from FROM reservation WHERE id = $1`, stay); got != "2999-03-01" {
		t.Errorf("stay moved over an old running batch: %q", got)
	}
	if n := openAlerts(t, pool, fmt.Sprintf("moved_after_report:%d", stay)); n != 0 {
		t.Errorf("moved_after_report alerts = %d, want 0", n)
	}
}

func TestSyncFeedConcurrentInsertDoesNotError(t *testing.T) {
	pool := testPool(t)
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/concurrent.ics")
	var events []string
	for i := 0; i < 8; i++ {
		events = append(events, icsEvent(fmt.Sprintf("u-race-%d", i), fmt.Sprintf("299904%02d", 1+i*2), fmt.Sprintf("299904%02d", 2+i*2), "Guest"))
	}
	doc := icsDoc(events...)

	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, 2)
	stats := make([]SyncStats, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			text := doc
			stats[idx], errs[idx] = SyncFeed(context.Background(), pool, noEnv, feed, FetchOptions{}, &text)
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent SyncFeed[%d] err = %v", i, err)
		}
		if stats[i].Error != "" {
			t.Fatalf("concurrent SyncFeed[%d] stats.Error = %q", i, stats[i].Error)
		}
	}
	if n := scalarInt(t, pool, `SELECT COUNT(*) FROM reservation WHERE apartment_id = $1`, aid); n != 8 {
		t.Fatalf("reservation count = %d, want 8", n)
	}
	if got := scalarText(t, pool, `SELECT last_status FROM ical_feed WHERE id = $1`, feed.ID); got != "ok" {
		t.Fatalf("last_status = %q, want ok", got)
	}
	if n := openAlerts(t, pool, fmt.Sprintf("feed_error:%d", feed.ID)); n != 0 {
		t.Fatalf("feed_error alerts = %d, want 0", n)
	}
}

func TestSyncFeedConcurrentInsertSameUID(t *testing.T) {
	pool := testPool(t)
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/concurrent-same-uid.ics")
	const uid = "u-race-same"
	doc := icsDoc(icsEvent(uid, "29990501", "29990504", "Same guest"))

	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			text := doc
			_, errs[idx] = SyncFeed(context.Background(), pool, noEnv, feed, FetchOptions{}, &text)
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent same-UID SyncFeed[%d] err = %v", i, err)
		}
	}
	if n := scalarInt(t, pool, `SELECT COUNT(*) FROM reservation WHERE apartment_id = $1 AND uid = $2`, aid, uid); n != 1 {
		t.Fatalf("duplicate reservations for one UID: count = %d, want 1", n)
	}
	if got := scalarText(t, pool, `SELECT last_status FROM ical_feed WHERE id = $1`, feed.ID); got != "ok" {
		t.Fatalf("last_status = %q, want ok", got)
	}
}

func TestDateMoveRaisesMovedAfterReportAtomically(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	aid := seedApartment(t, pool)
	feed := newIcalFeed(t, pool, aid, "https://feed.test/moved-alert-tx.ics")
	stay := seedStay(t, pool, aid, feed.ID, "u-moved-tx", "2027-10-01", "2027-10-05")
	g := seedGuest(t, pool, stay, "sent", "2027-10-01", "2027-10-05")

	// Deferred move under a live claim must not raise moved_after_report.
	_, err := pool.Exec(ctx, `INSERT INTO submission_claim (guest_id, claim_token, claimed_at) VALUES ($1, 'race', $2)`,
		g, epochSeconds())
	must(t, err)
	cols := map[string]any{"date_from": "2027-10-10", "date_to": "2027-10-14", "updated_at": ubyport.UTCNow()}
	move := &dateMove{ApartmentID: aid, NewFrom: "2027-10-10", NewTo: "2027-10-14"}
	ok, err := updateReservationUnlessClaimed(ctx, pool, stay, "2027-10-01", "2027-10-05", cols, move)
	must(t, err)
	if ok || move.Reported != 0 {
		t.Fatalf("claimed move: ok=%v reported=%d, want false and 0", ok, move.Reported)
	}
	if n := openAlerts(t, pool, fmt.Sprintf("moved_after_report:%d", stay)); n != 0 {
		t.Fatalf("deferred move raised alert: %d", n)
	}

	// Once claim clears, updateReservationUnlessClaimed commits both the move and alert atomically.
	_, err = pool.Exec(ctx, `DELETE FROM submission_claim WHERE guest_id = $1`, g)
	must(t, err)
	move = &dateMove{ApartmentID: aid, NewFrom: "2027-10-10", NewTo: "2027-10-14"}
	ok, err = updateReservationUnlessClaimed(ctx, pool, stay, "2027-10-01", "2027-10-05", cols, move)
	must(t, err)
	if !ok || move.Reported != 1 {
		t.Fatalf("applied move: ok=%v reported=%d, want true and 1", ok, move.Reported)
	}
	if n := openAlerts(t, pool, fmt.Sprintf("moved_after_report:%d", stay)); n != 1 {
		t.Fatalf("moved_after_report alerts = %d, want 1", n)
	}
}
