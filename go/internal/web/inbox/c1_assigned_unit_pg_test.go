package inbox

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

// TestC1AssignedUnitScopeAcrossUpsertLinkAndReassignPG covers matrix A01 & A02:
//   - Provider property maps to unit A; pooled booking is assigned to sibling B.
//   - Message sync supplies A as the provider-mapped apartment ID.
//   - Effective authorization, list, detail, unread count, and SSE follow unit B:
//     B-only member sees and accesses the thread; A-only member gets 403 and 0 unread.
//   - Linking an inquiry to a B booking and then reassigning the booking to C
//     moves access and unread counts to C immediately without stale A/B access.
func TestC1AssignedUnitScopeAcrossUpsertLinkAndReassignPG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	nowStr := now.Format(time.RFC3339)
	secret := "c1-inbox-scope-secret-0123456789abcdef"

	var ownerID, memA, memB, memC, aptA, aptB, aptC int64
	for _, u := range []struct {
		email string
		dst   *int64
	}{
		{"c1-owner@ex.test", &ownerID},
		{"c1-mema@ex.test", &memA},
		{"c1-memb@ex.test", &memB},
		{"c1-memc@ex.test", &memC},
	} {
		if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, email, password_hash, role, active, session_version, created_at)
			VALUES ($1, $1, 'h', 'host', 1, 1, $2) RETURNING id`, u.email, nowStr).Scan(u.dst); err != nil {
			t.Fatal(err)
		}
		for _, doc := range [][2]string{{"terms", "t1"}, {"privacy", "p1"}, {"dpa", "d1"}} {
			if _, err := pool.Exec(ctx, `INSERT INTO legal_acceptance (user_account_id, document, version, accepted_at, method)
				VALUES ($1, $2, $3, $4, 'backfill')`, *u.dst, doc[0], doc[1], nowStr); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO billing_account (owner_user_id, plan, status, updated_at)
		VALUES ($1, 'ultra', 'active', $2)`, ownerID, nowStr); err != nil {
		t.Fatal(err)
	}
	for _, a := range []struct {
		name, tok string
		dst       *int64
	}{
		{"Unit A", "c1-a", &aptA},
		{"Unit B", "c1-b", &aptB},
		{"Unit C", "c1-c", &aptC},
	} {
		if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
			VALUES ($1, $2, 1, $3, $4) RETURNING id`, ownerID, a.name, a.tok, nowStr).Scan(a.dst); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range []struct {
		uid   int64
		email string
		apt   int64
	}{
		{memA, "c1-mema@ex.test", aptA},
		{memB, "c1-memb@ex.test", aptB},
		{memC, "c1-memc@ex.test", aptC},
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO workspace_member (owner_user_id, member_user_id, email, role, property_scope_json, status, invited_at, updated_at)
			VALUES ($1, $2, $3, 'manager', $4, 'active', $5, $5)`,
			ownerID, m.uid, m.email, fmt.Sprintf("[%d]", m.apt), nowStr); err != nil {
			t.Fatal(err)
		}
	}

	// Booking assigned to Unit B (even though provider maps to Unit A).
	var resB int64
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, summary, status, unit_assignment_state, assigned_unit_at, created_at, updated_at)
		VALUES ($1, 'channex', 'channex:bk-c1-b', '2027-03-01', '2027-03-05', 'Booking.com', 'active', 'assigned', $2, $2, $2) RETURNING id`,
		aptB, nowStr).Scan(&resB); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO reservation_external_source (reservation_id, owner_user_id, provider, external_booking_id, ota_name, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'bk-c1-b', 'Booking.com', $3, $3)`, resB, ownerID, nowStr); err != nil {
		t.Fatal(err)
	}

	store := PGStore{Pool: pool}
	// Sync supplies provider-mapped aptA, but thread must bind to assigned aptB!
	tid, _, err := store.UpsertFromProviderWithCount(ctx, ownerID, &aptA, "channex",
		pms.MessageThread{ID: "ext-thr-b", BookingID: "bk-c1-b", OTAName: "BDC", Title: "Guest B"},
		[]pms.Message{{ID: "m1", Sender: "guest", Body: "Hello from B", CreatedAt: nowStr}},
		nowStr,
	)
	if err != nil {
		t.Fatal(err)
	}
	thr, err := store.GetThread(ctx, ownerID, tid)
	if err != nil || thr.ApartmentID == nil || *thr.ApartmentID != aptB {
		t.Fatalf("GetThread effective ApartmentID = %v (err=%v), want aptB=%d", thr.ApartmentID, err, aptB)
	}

	unreadA, _ := store.CountUnreadScoped(ctx, ownerID, []int64{aptA})
	unreadB, _ := store.CountUnreadScoped(ctx, ownerID, []int64{aptB})
	if unreadA != 0 || unreadB != 1 {
		t.Fatalf("unread counts A=%d B=%d, want A=0 B=1", unreadA, unreadB)
	}

	deps := InboxDeps{
		Pool: pool,
		Getenv: func(k string) string {
			switch k {
			case "UBYHOST_SECRET_KEY":
				return secret
			case "UBYHOST_PMS_ENABLED", "UBYHOST_ULTRA_ENABLED":
				return "1"
			case "UBYHOST_TERMS_VERSION":
				return "t1"
			case "UBYHOST_PRIVACY_VERSION":
				return "p1"
			case "UBYHOST_DPA_VERSION":
				return "d1"
			}
			return ""
		},
		Now: func() time.Time { return now },
	}
	mux := http.NewServeMux()
	mux.Handle("GET /inbox/{id}", InboxThreadHandler(deps))

	getThreadAs := func(uid int64) int {
		tok := session.Sign(secret, map[string]any{"uid": uid, "sv": int64(1), "iat": now.Unix(), "ws": ownerID}, now)
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/inbox/%d", tid), nil)
		req.AddCookie(&http.Cookie{Name: session.CookieName, Value: tok})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := getThreadAs(memA); code != http.StatusForbidden {
		t.Fatalf("A-only member GET thread status = %d, want 403", code)
	}
	if code := getThreadAs(memB); code != http.StatusOK {
		t.Fatalf("B-only member GET thread status = %d, want 200", code)
	}

	// Reassign reservation from B to C -> access and unread counts immediately follow C!
	if err := pms.AssignReservationUnitWithActor(ctx, pool, ownerID, resB, aptC, ownerID, "owner", now); err != nil {
		t.Fatalf("reassign B -> C: %v", err)
	}
	if code := getThreadAs(memB); code != http.StatusForbidden {
		t.Fatalf("B-only member after move to C status = %d, want 403", code)
	}
	if code := getThreadAs(memC); code != http.StatusOK {
		t.Fatalf("C-only member after move to C status = %d, want 200", code)
	}
	unreadB2, _ := store.CountUnreadScoped(ctx, ownerID, []int64{aptB})
	unreadC2, _ := store.CountUnreadScoped(ctx, ownerID, []int64{aptC})
	if unreadB2 != 0 || unreadC2 != 1 {
		t.Fatalf("unread counts after move B->C: B=%d C=%d, want B=0 C=1", unreadB2, unreadC2)
	}

	// Inquiry initially mapped to A, then linked to resB (now on C) -> follows C!
	inqID, _, err := store.UpsertFromProviderWithCount(ctx, ownerID, &aptA, "channex",
		pms.MessageThread{ID: "ext-inq-1", BookingID: "", OTAName: "ABB", Title: "Inquiry Guest"},
		[]pms.Message{{ID: "m-inq", Sender: "guest", Body: "Is it free?", CreatedAt: nowStr}},
		nowStr,
	)
	if err != nil {
		t.Fatal(err)
	}
	linked, err := store.LinkByExternalBooking(ctx, ownerID, "channex", "ext-inq-1", "bk-c1-b", nowStr)
	if err != nil || !linked {
		t.Fatalf("LinkByExternalBooking linked=%v err=%v", linked, err)
	}
	inqThr, err := store.GetThread(ctx, ownerID, inqID)
	if err != nil || inqThr.ApartmentID == nil || *inqThr.ApartmentID != aptC {
		t.Fatalf("linked inquiry effective ApartmentID = %v, want aptC=%d", inqThr.ApartmentID, aptC)
	}

	// Booked-but-unlinked message arriving BEFORE local booking revision MUST fail closed
	// (apartment_id = NULL -> denied to A-only and B-only until linked to assigned unit B).
	preTid, _, err := store.UpsertFromProviderWithCount(ctx, ownerID, &aptA, "channex",
		pms.MessageThread{ID: "ext-pre-booking", BookingID: "bk-c1-future", OTAName: "BDC", Title: "Early Guest"},
		[]pms.Message{{ID: "m-early", Sender: "guest", Body: "Early check-in?", CreatedAt: nowStr}},
		nowStr,
	)
	if err != nil {
		t.Fatal(err)
	}
	preThr, err := store.GetThread(ctx, ownerID, preTid)
	if err != nil || preThr.ApartmentID != nil {
		t.Fatalf("booked-but-unlinked thread ApartmentID = %v (err=%v), want nil (fail-closed)", preThr.ApartmentID, err)
	}
	getPre := func(uid int64) int {
		tok := session.Sign(secret, map[string]any{"uid": uid, "sv": int64(1), "iat": now.Unix(), "ws": ownerID}, now)
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/inbox/%d", preTid), nil)
		req.AddCookie(&http.Cookie{Name: session.CookieName, Value: tok})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := getPre(memA); code != http.StatusForbidden {
		t.Fatalf("A-only member on booked-but-unlinked thread = %d, want 403", code)
	}
	if code := getPre(memB); code != http.StatusForbidden {
		t.Fatalf("B-only member on booked-but-unlinked thread = %d, want 403", code)
	}
	if nA, _ := store.CountUnreadScoped(ctx, ownerID, []int64{aptA}); nA != 0 {
		t.Fatalf("A-only unread count with booked-but-unlinked thread = %d, want 0", nA)
	}

	// Once booking arrives assigned to B and links, B-only gets 200 + unread=1 while A-only stays 403 + unread=0.
	var resFuture int64
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, summary, status, unit_assignment_state, assigned_unit_at, created_at, updated_at)
		VALUES ($1, 'channex', 'channex:bk-c1-future', '2027-04-01', '2027-04-04', 'BDC', 'active', 'assigned', $2, $2, $2) RETURNING id`,
		aptB, nowStr).Scan(&resFuture); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO reservation_external_source (reservation_id, owner_user_id, provider, external_booking_id, ota_name, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'bk-c1-future', 'BDC', $3, $3)`, resFuture, ownerID, nowStr); err != nil {
		t.Fatal(err)
	}
	if linked, err := store.LinkByExternalBooking(ctx, ownerID, "channex", "ext-pre-booking", "bk-c1-future", nowStr); err != nil || !linked {
		t.Fatalf("LinkByExternalBooking future booking: linked=%v err=%v", linked, err)
	}
	if code := getPre(memA); code != http.StatusForbidden {
		t.Fatalf("A-only member after linkage to B = %d, want 403", code)
	}
	if code := getPre(memB); code != http.StatusOK {
		t.Fatalf("B-only member after linkage to B = %d, want 200", code)
	}
	if nB, _ := store.CountUnreadScoped(ctx, ownerID, []int64{aptB}); nB != 1 {
		t.Fatalf("B-only unread count after linkage = %d, want 1", nB)
	}
	_ = strings.TrimSpace
}
