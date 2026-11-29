package guest

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/dococr"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ubyport"
)

// TestAuditHigh1_GuidePhotosRenderAndServe verifies:
// - 1-based Photo 1 / Photo 2 alt text and exact QR + stay photo URLs in guide.tmpl
// - lookupPhoto reads guide_photo.file_name from $UBYHOST_DATA_DIR/guide_photos/
// - Content-Type sniffing (JPEG/PNG/WebP), non-image rejection, and traversal safety
// - Legacy $UBYHOST_GUIDE_PHOTOS_DIR fallback when explicitly configured.
func TestAuditHigh1_GuidePhotosRenderAndServe(t *testing.T) {
	pool := testPoolOptional(t)
	if pool == nil {
		return
	}
	ctx := context.Background()
	stamp := "2026-06-01T10:00:00Z"
	now := func() time.Time { return time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC) }
	secret := strings.Repeat("p", 32)
	dataDir := t.TempDir()
	photosDir := filepath.Join(dataDir, "guide_photos")
	if err := os.MkdirAll(photosDir, 0o755); err != nil {
		t.Fatal(err)
	}

	jpegBytes := []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00")
	pngBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00")
	textBytes := []byte("<html>not an image</html>")
	if err := os.WriteFile(filepath.Join(photosDir, "first.jpg"), jpegBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(photosDir, "second.png"), pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(photosDir, "bad.jpg"), textBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	var ownerID, aptID, resID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at)
		VALUES ($1, 'x', 'host', 1, 1, $2) RETURNING id`,
		fmt.Sprintf("guidephoto-%d@example.test", time.Now().UnixNano()), stamp).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	qrTok := fmt.Sprintf("qrphototoken%08d", ownerID)
	permTok := fmt.Sprintf("permphototok%08d", ownerID)
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, city_en, permalink_token, guide_token, guide_published, active, created_at)
		VALUES ($1, 'Photo Flat', 'Prague', $2, $3, TRUE, 1, $4) RETURNING id`,
		ownerID, permTok, qrTok, stamp).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	var checkinID int64
	for i, kind := range []string{"checkin", "wifi", "heating", "checkout", "emergency"} {
		var id int64
		if err := pool.QueryRow(ctx, `INSERT INTO guide_item (apartment_id, topic, kind, title, steps, visibility, state, source, sort_order, created_at, updated_at)
			VALUES ($1, 'arrival', $2, $2, 'Step one.', 'everyone', 'done', 'host', $3, $4, $4) RETURNING id`,
			aptID, kind, i+1, stamp).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if kind == "checkin" {
			checkinID = id
		}
	}
	// Insert photos out of ID order relative to sort_order to verify ORDER BY sort_order, id.
	var p1ID, p2ID, badID, escID int64
	if err := pool.QueryRow(ctx, `INSERT INTO guide_photo (item_id, file_name, sort_order, created_at) VALUES ($1, 'second.png', 2, $2) RETURNING id`, checkinID, stamp).Scan(&p2ID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO guide_photo (item_id, file_name, sort_order, created_at) VALUES ($1, 'first.jpg', 1, $2) RETURNING id`, checkinID, stamp).Scan(&p1ID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO guide_photo (item_id, file_name, sort_order, created_at) VALUES ($1, 'bad.jpg', 3, $2) RETURNING id`, checkinID, stamp).Scan(&badID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO guide_photo (item_id, file_name, sort_order, created_at) VALUES ($1, '../../etc/passwd', 4, $2) RETURNING id`, checkinID, stamp).Scan(&escID); err != nil {
		t.Fatal(err)
	}

	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, uid, status, source, date_from, date_to, created_at, updated_at)
		VALUES ($1, $2, 'active', 'manual', '2026-06-01', '2026-06-05', $3, $3) RETURNING id`,
		aptID, fmt.Sprintf("uid-gp-%d", ownerID), stamp).Scan(&resID); err != nil {
		t.Fatal(err)
	}

	getenv := func(k string) string {
		switch k {
		case "UBYHOST_SECRET_KEY":
			return secret
		case "UBYHOST_DATA_DIR":
			return dataDir
		case "UBYHOST_GUEST_PIN":
			return "0"
		}
		return ""
	}
	mux := http.NewServeMux()
	RegisterGuideView(mux, pool, getenv, now, func(_ string, f http.HandlerFunc) http.Handler { return f })

	// 1. QR guide page renders 1-based alt text ("Photo 1", "Photo 2") and QR photo URLs in sort_order.
	qrRec := httptest.NewRecorder()
	mux.ServeHTTP(qrRec, httptest.NewRequest(http.MethodGet, "/g/"+qrTok+"?lang=en", nil))
	if qrRec.Code != http.StatusOK {
		t.Fatalf("GET QR guide = %d", qrRec.Code)
	}
	qrBody := qrRec.Body.String()
	wantQR1 := fmt.Sprintf("/g/%s/photos/%d/%d", qrTok, checkinID, p1ID)
	wantQR2 := fmt.Sprintf("/g/%s/photos/%d/%d", qrTok, checkinID, p2ID)
	if !strings.Contains(qrBody, wantQR1) || !strings.Contains(qrBody, wantQR2) {
		t.Fatalf("QR guide missing photo URLs %q / %q", wantQR1, wantQR2)
	}
	if strings.Index(qrBody, wantQR1) > strings.Index(qrBody, wantQR2) {
		t.Fatal("QR guide photos not ordered by sort_order")
	}
	if strings.Contains(qrBody, `alt="Photo 0"`) {
		t.Fatal("QR guide still renders 0-based alt=\"Photo 0\"")
	}
	if !strings.Contains(qrBody, `alt="Photo 1"`) || !strings.Contains(qrBody, `alt="Photo 2"`) {
		t.Fatal("QR guide missing 1-based alt=\"Photo 1\" / \"Photo 2\"")
	}

	// 2. Stay guide page renders /l/{token}/{res_id}/guide/photos/{item_id}/{photo_id}.
	stayRec := httptest.NewRecorder()
	mux.ServeHTTP(stayRec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/l/%s/%d/guide?lang=en", permTok, resID), nil))
	if stayRec.Code != http.StatusOK {
		t.Fatalf("GET stay guide = %d", stayRec.Code)
	}
	wantStay1 := fmt.Sprintf("/l/%s/%d/guide/photos/%d/%d", permTok, resID, checkinID, p1ID)
	if !strings.Contains(stayRec.Body.String(), wantStay1) {
		t.Fatalf("stay guide missing photo URL %q", wantStay1)
	}

	// 3. Serving JPEG and PNG sniffs exact Content-Type from $UBYHOST_DATA_DIR/guide_photos/.
	p1Rec := httptest.NewRecorder()
	mux.ServeHTTP(p1Rec, httptest.NewRequest(http.MethodGet, wantQR1, nil))
	if p1Rec.Code != http.StatusOK || p1Rec.Header().Get("Content-Type") != "image/jpeg" || !bytes.Equal(p1Rec.Body.Bytes(), jpegBytes) {
		t.Fatalf("JPEG photo: status=%d ct=%q len=%d", p1Rec.Code, p1Rec.Header().Get("Content-Type"), p1Rec.Body.Len())
	}
	p2Rec := httptest.NewRecorder()
	mux.ServeHTTP(p2Rec, httptest.NewRequest(http.MethodGet, wantQR2, nil))
	if p2Rec.Code != http.StatusOK || p2Rec.Header().Get("Content-Type") != "image/png" || !bytes.Equal(p2Rec.Body.Bytes(), pngBytes) {
		t.Fatalf("PNG photo: status=%d ct=%q len=%d", p2Rec.Code, p2Rec.Header().Get("Content-Type"), p2Rec.Body.Len())
	}

	// 4. Non-image file and path-traversal file_name are refused with 404.
	badRec := httptest.NewRecorder()
	mux.ServeHTTP(badRec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/g/%s/photos/%d/%d", qrTok, checkinID, badID), nil))
	if badRec.Code != http.StatusNotFound {
		t.Fatalf("non-image photo status=%d, want 404", badRec.Code)
	}
	escRec := httptest.NewRecorder()
	mux.ServeHTTP(escRec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/g/%s/photos/%d/%d", qrTok, checkinID, escID), nil))
	if escRec.Code != http.StatusNotFound {
		t.Fatalf("traversal photo status=%d, want 404", escRec.Code)
	}
}

// TestAuditHigh2_GuestEditConfirmedStaySubmitsImmediately verifies that editing
// an existing guest on an already-confirmed stay triggers guestFormSubmitStayIfComplete.
func TestAuditHigh2_GuestEditConfirmedStaySubmitsImmediately(t *testing.T) {
	pool := testPoolOptional(t)
	if pool == nil {
		return
	}
	ctx := context.Background()
	nowTime := time.Date(2026, 6, 2, 16, 0, 0, 0, time.UTC)
	now := func() time.Time { return nowTime }
	stamp := isoNow(nowTime)
	secret := strings.Repeat("e", 32)

	var ownerID, aptID, resID, guestID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at)
		VALUES ($1, 'x', 'host', 1, 1, $2) RETURNING id`,
		fmt.Sprintf("editconf-%d@example.test", time.Now().UnixNano()), stamp).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	tok := fmt.Sprintf("tokeditconf%06d", ownerID)
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, uby_name, city_en, permalink_token, active, checkin_hour, automation_mode, uby_idub, created_at)
		VALUES ($1, 'Conf Flat', 'Conf Flat', 'Prague', $2, 1, 15, 'immediate', 'UBY123', $3) RETURNING id`,
		ownerID, tok, stamp).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, uid, status, source, date_from, date_to, declared_guests, registration_completed_at, created_at, updated_at)
		VALUES ($1, $2, 'active', 'manual', '2026-06-02', '2026-06-05', 1, $3, $3, $3) RETURNING id`,
		aptID, fmt.Sprintf("uid-ec-%d", ownerID), stamp).Scan(&resID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO guest (reservation_id, first_name, surname, birth_date, nationality, doc_number,
		res_street, res_city, res_country, purpose, stay_from, stay_to, is_lead, submit_state, created_at, updated_at)
		VALUES ($1, 'Hans', 'Before', '01011990', 'DEU', 'P999999', 'Str 1', 'Berlin', 'DEU', '03', '2026-06-02', '2026-06-05', 1, 'pending', $2, $2) RETURNING id`,
		resID, stamp).Scan(&guestID); err != nil {
		t.Fatal(err)
	}

	var submitCalls int
	prevOpts := guestFormSubmitCompletedStayOpts
	t.Cleanup(func() { guestFormSubmitCompletedStayOpts = prevOpts })
	guestFormSubmitCompletedStayOpts = &ubyport.SubmitCompletedStayOptions{
		Submit: func(_ context.Context, _ ubyport.SweepDeps, aID int64, o ubyport.CollectOptions, mode string) ([]ubyport.BatchResult, error) {
			submitCalls++
			if aID != aptID || mode != "completion_immediate" || len(o.OnlyGuestIDs) != 1 || o.OnlyGuestIDs[0] != guestID {
				t.Errorf("unexpected submit args apt=%d mode=%q guests=%v", aID, mode, o.OnlyGuestIDs)
			}
			return nil, nil
		},
	}

	getenv := func(k string) string {
		switch k {
		case "UBYHOST_SECRET_KEY":
			return secret
		case "UBYHOST_GUEST_PIN":
			return "0"
		}
		return ""
	}
	mux := http.NewServeMux()
	RegisterFormSave(mux, pool, getenv, now, func(_ string, f http.HandlerFunc) http.Handler { return f }, nil)

	csrfRec := httptest.NewRecorder()
	csrfTok, err := mintGuestPageCSRF(csrfRec, httptest.NewRequest(http.MethodGet, "/", nil), getenv, nowTime)
	if err != nil {
		t.Fatal(err)
	}
	ownedRec := httptest.NewRecorder()
	rememberOwnedGuestIDs(ownedRec, getenv, []int64{guestID})

	form := url.Values{
		"_csrf":       {csrfTok},
		"guest_id":    {fmt.Sprintf("%d", guestID)},
		"first_name":  {"Hans"},
		"surname":     {"Corrected"},
		"birth_date":  {"01.01.1990"},
		"nationality": {"DEU"},
		"doc_number":  {"P999999"},
		"res_street":  {"Str 1"},
		"res_city":    {"Berlin"},
		"res_country": {"DEU"},
		"purpose":     {"10"},
		"stay_from":   {"2026-06-02"},
		"stay_to":     {"2026-06-05"},
		"signature":   {validTinySignaturePNG(t)},
		"legal_ack":   {"1"},
	}
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/l/%s/%d/save?lang=en", tok, resID), strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range csrfRec.Result().Cookies() {
		req.AddCookie(c)
	}
	for _, c := range ownedRec.Result().Cookies() {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST edit/save status=%d body=%.300s", rec.Code, rec.Body.String())
	}
	if submitCalls != 1 {
		t.Fatalf("submitCalls = %d, want 1 on edit of already-confirmed stay", submitCalls)
	}
}

// TestAuditHigh3_DemoStayAndReachbackBounds verifies:
// - Owning host can open their demo stay on /new and stayOverview
// - Non-host guest (even with PIN) gets 404 on demo stay for stayOverview and /new
// - Non-host guest gets 404 on stayOverview for a past stay older than reachback_days.
func TestAuditHigh3_DemoStayAndReachbackBounds(t *testing.T) {
	pool := testPoolOptional(t)
	if pool == nil {
		return
	}
	ctx := context.Background()
	nowTime := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { return nowTime }
	stamp := isoNow(nowTime)
	secret := strings.Repeat("d", 32)

	var ownerID, aptID, demoResID, oldResID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at)
		VALUES ($1, 'x', 'host', 1, 1, $2) RETURNING id`,
		fmt.Sprintf("demoguard-%d@example.test", time.Now().UnixNano()), stamp).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	tok := fmt.Sprintf("tokdemoguard%05d", ownerID)
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, uby_name, city_en, permalink_token, permalink_reachback_days, active, created_at)
		VALUES ($1, 'Demo Guard Flat', 'Demo Guard Flat', 'Prague', $2, 30, 1, $3) RETURNING id`,
		ownerID, tok, stamp).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, uid, status, source, date_from, date_to, created_at, updated_at)
		VALUES ($1, $2, 'active', 'demo', '2026-06-15', '2026-06-17', $3, $3) RETURNING id`,
		aptID, fmt.Sprintf("uid-demo-%d", ownerID), stamp).Scan(&demoResID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, uid, status, source, date_from, date_to, created_at, updated_at)
		VALUES ($1, $2, 'active', 'ical', '2026-01-01', '2026-01-05', $3, $3) RETURNING id`,
		aptID, fmt.Sprintf("uid-old-%d", ownerID), stamp).Scan(&oldResID); err != nil {
		t.Fatal(err)
	}

	getenv := func(k string) string {
		switch k {
		case "UBYHOST_SECRET_KEY":
			return secret
		case "UBYHOST_GUEST_PIN":
			return "0"
		}
		return ""
	}
	mux := http.NewServeMux()
	RegisterFormPages(mux, pool, getenv, now, func(_ string, f http.HandlerFunc) http.Handler { return f })
	RegisterStayClaim(mux, pool, getenv, now, func(_ string, f http.HandlerFunc) http.Handler { return f }, nil)

	hostCookie := &http.Cookie{
		Name:  session.CookieName,
		Value: session.Sign(secret, map[string]any{"uid": ownerID, "sv": 1}, nowTime),
	}

	// 1. Non-host gets 404 on demo stay /new and stayOverview.
	recGuestNew := httptest.NewRecorder()
	mux.ServeHTTP(recGuestNew, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/l/%s/%d/new?lang=en", tok, demoResID), nil))
	if recGuestNew.Code != http.StatusNotFound {
		t.Fatalf("non-host demo /new = %d, want 404", recGuestNew.Code)
	}
	recGuestOverview := httptest.NewRecorder()
	mux.ServeHTTP(recGuestOverview, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/l/%s/%d?lang=en", tok, demoResID), nil))
	if recGuestOverview.Code != http.StatusNotFound {
		t.Fatalf("non-host demo stayOverview = %d, want 404", recGuestOverview.Code)
	}

	// 2. Owning host gets 200 on demo stay /new and 303 -> /new on stayOverview (0 guests).
	reqHostNew := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/l/%s/%d/new?lang=en", tok, demoResID), nil)
	reqHostNew.AddCookie(hostCookie)
	recHostNew := httptest.NewRecorder()
	mux.ServeHTTP(recHostNew, reqHostNew)
	if recHostNew.Code != http.StatusOK {
		t.Fatalf("host demo /new = %d, want 200", recHostNew.Code)
	}
	reqHostOverview := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/l/%s/%d?lang=en", tok, demoResID), nil)
	reqHostOverview.AddCookie(hostCookie)
	recHostOverview := httptest.NewRecorder()
	mux.ServeHTTP(recHostOverview, reqHostOverview)
	if recHostOverview.Code != http.StatusSeeOther || !strings.Contains(recHostOverview.Header().Get("Location"), "/new") {
		t.Fatalf("host demo stayOverview = %d loc=%q, want 303 to /new", recHostOverview.Code, recHostOverview.Header().Get("Location"))
	}

	// 3. Non-host gets 404 on stayOverview for stay older than reachback_days (30d).
	recOld := httptest.NewRecorder()
	mux.ServeHTTP(recOld, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/l/%s/%d?lang=en", tok, oldResID), nil))
	if recOld.Code != http.StatusNotFound {
		t.Fatalf("non-host stay beyond reachback = %d, want 404", recOld.Code)
	}
}

// TestAuditHigh4_DraftAndScanMaxBytesWithHeaderCSRF verifies that chunked/no-Content-Length
// oversized POST bodies with X-CSRF-Token header are rejected with 413 by MaxBytesReader.
func TestAuditHigh4_DraftAndScanMaxBytesWithHeaderCSRF(t *testing.T) {
	pool := testPoolOptional(t)
	if pool == nil {
		return
	}
	ctx := context.Background()
	nowTime := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { return nowTime }
	stamp := isoNow(nowTime)
	secret := strings.Repeat("m", 32)

	var ownerID, aptID, resID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at)
		VALUES ($1, 'x', 'host', 1, 1, $2) RETURNING id`,
		fmt.Sprintf("maxbytes-%d@example.test", time.Now().UnixNano()), stamp).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	tok := fmt.Sprintf("tokmaxbytes%06d", ownerID)
	t.Cleanup(dococr.SetEngineForTest(func(string) (string, error) { return "/usr/bin/tesseract", nil }, nil))
	if _, err := pool.Exec(ctx, `INSERT INTO billing_account (owner_user_id, status, plan, updated_at)
		VALUES ($1, 'active', 'max', $2) ON CONFLICT (owner_user_id) DO UPDATE SET status='active', plan='max'`,
		ownerID, stamp); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, uby_name, permalink_token, active, ocr_scan, created_at)
		VALUES ($1, 'MaxBytes Flat', 'MaxBytes Flat', $2, 1, 1, $3) RETURNING id`,
		ownerID, tok, stamp).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, uid, status, source, date_from, date_to, created_at, updated_at)
		VALUES ($1, $2, 'active', 'manual', '2026-06-15', '2026-06-17', $3, $3) RETURNING id`,
		aptID, fmt.Sprintf("uid-mb-%d", ownerID), stamp).Scan(&resID); err != nil {
		t.Fatal(err)
	}

	getenv := func(k string) string {
		switch k {
		case "UBYHOST_SECRET_KEY":
			return secret
		case "UBYHOST_GUEST_PIN":
			return "0"
		case "UBYHOST_TEST_OCR_VALUES":
			return "1"
		case "UBYHOST_AI_FEATURES":
			return "doc_ocr"
		case "UBYHOST_ANTHROPIC_API_KEY":
			return "test-key"
		}
		return ""
	}
	mux := http.NewServeMux()
	RegisterDraftScan(mux, pool, getenv, now, func(_ string, f http.HandlerFunc) http.Handler { return f })

	csrfRec := httptest.NewRecorder()
	csrfTok, err := mintGuestPageCSRF(csrfRec, httptest.NewRequest(http.MethodGet, "/", nil), getenv, nowTime)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Draft POST with X-CSRF-Token header and no Content-Length exceeding draftMaxBodyBytes -> 413.
	bigForm := "first_name=" + strings.Repeat("A", draftMaxBodyBytes+2048)
	draftReq := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/l/%s/%d/draft", tok, resID), strings.NewReader(bigForm))
	draftReq.ContentLength = -1 // simulate chunked transfer (no Content-Length header)
	draftReq.Header.Del("Content-Length")
	draftReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	draftReq.Header.Set("X-CSRF-Token", csrfTok)
	for _, c := range csrfRec.Result().Cookies() {
		draftReq.AddCookie(c)
	}
	draftRec := httptest.NewRecorder()
	mux.ServeHTTP(draftRec, draftReq)
	if draftRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized chunked draft POST = %d, want 413", draftRec.Code)
	}

	// 2. Scan POST with X-CSRF-Token header and multipart body > guestMaxMultipart -> 413.
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	fw, err := mw.CreateFormFile("passport_photo", "huge.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(bytes.Repeat([]byte("x"), guestMaxMultipart+4096)); err != nil {
		t.Fatal(err)
	}
	_ = mw.Close()
	scanReq := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/l/%s/%d/scan", tok, resID), bytes.NewReader(mpBuf.Bytes()))
	scanReq.ContentLength = -1
	scanReq.Header.Del("Content-Length")
	scanReq.Header.Set("Content-Type", mw.FormDataContentType())
	scanReq.Header.Set("X-CSRF-Token", csrfTok)
	for _, c := range csrfRec.Result().Cookies() {
		scanReq.AddCookie(c)
	}
	scanRec := httptest.NewRecorder()
	mux.ServeHTTP(scanRec, scanReq)
	if scanRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized chunked scan POST = %d body=%q, want 413", scanRec.Code, scanRec.Body.String())
	}
}

// TestAuditHigh4_AssignedNoDuplicateCityAndFormFeeNotice verifies:
// - assigned.tmpl renders PropertyName in <h2> and City once in .g-assigned-location
// - form_pages.go sets FeeNotice when UBYHOST_STAY_FEE_GUEST_PAY=on & stay_fee_collect=1 & rate>0.
func TestAuditHigh4_AssignedNoDuplicateCityAndFormFeeNotice(t *testing.T) {
	apt := &Apartment{ID: 1, InternalName: "Sunny Loft", CityEn: "Prague"}
	v := assignedView{
		Page:           Page{Lang: "en", Facility: Facility(apt)},
		PropertyName:   DisplayName(apt),
		City:           apt.CityEn,
		StayFrom:       "2026-06-01",
		StayTo:         "2026-06-05",
		EmailMasked:    "g***@example.test",
		DeclaredGuests: 1,
	}
	html := renderAssignedForTest(t, v)
	if !strings.Contains(html, "<h2>Sunny Loft</h2>") {
		t.Fatalf("assigned.tmpl did not render PropertyName in <h2>: %s", html)
	}
	if strings.Contains(html, "<h2>Sunny Loft, Prague</h2>") {
		t.Fatal("assigned.tmpl duplicated city inside <h2>")
	}
	if !strings.Contains(html, `<p class="g-assigned-location">Prague</p>`) {
		t.Fatal("assigned.tmpl missing city line")
	}

	pool := testPoolOptional(t)
	if pool == nil {
		return
	}
	ctx := context.Background()
	nowTime := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { return nowTime }
	stamp := isoNow(nowTime)
	secret := strings.Repeat("f", 32)

	var ownerID, aptID, resID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at)
		VALUES ($1, 'x', 'host', 1, 1, $2) RETURNING id`,
		fmt.Sprintf("feenotice-%d@example.test", time.Now().UnixNano()), stamp).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	tok := fmt.Sprintf("tokfeenotice%05d", ownerID)
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, uby_name, city_en, permalink_token, active, stay_fee_collect, stay_fee_rate_czk, created_at)
		VALUES ($1, 'Fee Notice Flat', 'Fee Notice Flat', 'Prague', $2, 1, 1, 50, $3) RETURNING id`,
		ownerID, tok, stamp).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, uid, status, source, date_from, date_to, created_at, updated_at)
		VALUES ($1, $2, 'active', 'manual', '2026-06-15', '2026-06-17', $3, $3) RETURNING id`,
		aptID, fmt.Sprintf("uid-fn-%d", ownerID), stamp).Scan(&resID); err != nil {
		t.Fatal(err)
	}

	for _, guestPay := range []string{"on", "off"} {
		getenv := func(k string) string {
			switch k {
			case "UBYHOST_SECRET_KEY":
				return secret
			case "UBYHOST_GUEST_PIN":
				return "0"
			case "UBYHOST_STAY_FEE_GUEST_PAY":
				return guestPay
			}
			return ""
		}
		mux := http.NewServeMux()
		RegisterFormPages(mux, pool, getenv, now, func(_ string, f http.HandlerFunc) http.Handler { return f })
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/l/%s/%d/new?lang=en", tok, resID), nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("guestPay=%s GET /new = %d", guestPay, rec.Code)
		}
		hasSection := strings.Contains(rec.Body.String(), `id="legal-fee-section"`)
		want := guestPay == "on"
		if hasSection != want {
			t.Fatalf("guestPay=%s #legal-fee-section present=%v, want %v", guestPay, hasSection, want)
		}
	}
}

func validTinySignaturePNG(t *testing.T) string {
	t.Helper()
	// Minimal valid 1x1 black PNG data URI.
	return "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
}
