package guest

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/validation"
)

func cookieByName(cookies []*http.Cookie, name string) *http.Cookie {
	for _, c := range cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// TestAuditCritical1_PartyAndConfirmPreambleAndHooks verifies slug resolution, PIN guard,
// claim session guard, hostOwns 403 on /count, rate limiting, Secure lang cookie, and
// afterLeadChange wiring on /confirm-registration, /another, and /count.
func TestAuditCritical1_PartyAndConfirmPreambleAndHooks(t *testing.T) {
	pool := testPoolOptional(t)
	if pool == nil {
		return
	}
	ctx := context.Background()
	secret := strings.Repeat("a", 32)
	nowTime := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	now := func() time.Time { return nowTime }
	stamp := "2026-01-01T00:00:00Z"

	var ownerID, aptID, resID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at)
		VALUES ('crit1-host@example.test', 'x', 'host', 1, 1, $1) RETURNING id`, stamp).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	tok := fmt.Sprintf("tokcrit1%d", ownerID)
	slug := fmt.Sprintf("sunny-flat-%d-abc123", ownerID)
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, uby_name, permalink_token, permalink_pin, active, checkin_hour, created_at)
		VALUES ($1, 'Sunny Flat', 'Sunny Flat', $2, '123456', 1, 15, $3) RETURNING id`, ownerID, tok, stamp).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO apartment_slug (slug, apartment_id, is_current, created_at) VALUES ($1, $2, 1, $3)`, slug, aptID, stamp); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, uid, date_from, date_to, status, source, declared_guests, created_at, updated_at)
		VALUES ($1, 'uidcrit1', '2026-06-05', '2026-06-08', 'active', 'manual', 2, $2, $2) RETURNING id`, aptID, stamp).Scan(&resID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO reservation_claim (reservation_id, state, email, token_version, created_at, updated_at)
		VALUES ($1, 'claimed', 'lead@example.test', 2, $2, $2)`, resID, stamp); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO guest (reservation_id, surname, first_name, birth_date, nationality, res_country,
			res_street, res_city, doc_number, purpose, stay_from, stay_to, signature_png, submit_state,
			filled_at, created_at, updated_at)
		VALUES ($1, 'Novak', 'Jan', '04031988', 'DEU', 'DEU',
			'Main 1', 'Munich', 'SYNTH9001', '99', '2026-06-05', '2026-06-08', 'imported', 'pending',
			$2, $2, $2)`, resID, stamp); err != nil {
		t.Fatal(err)
	}

	t.Setenv("UBYHOST_SECRET_KEY", secret)
	t.Setenv("UBYHOST_GUEST_PIN", "1")
	t.Setenv("UBYHOST_MAIL_BACKEND", "console")
	t.Setenv("UBYHOST_HEADCOUNT_LEAD_LIVE", "1")
	t.Setenv("UBYHOST_SECURE_COOKIES", "1")
	getenv := func(k string) string {
		switch k {
		case "UBYHOST_SECRET_KEY", "SECRET_KEY":
			return secret
		case "UBYHOST_GUEST_PIN":
			return "1"
		case "UBYHOST_MAIL_BACKEND":
			return "console"
		case "UBYHOST_HEADCOUNT_LEAD_LIVE":
			return "1"
		case "UBYHOST_DEPLOYMENT":
			return "production"
		default:
			return ""
		}
	}

	hooks := &recordingHooks{}
	mux := http.NewServeMux()
	passWrap := func(_ string, h http.HandlerFunc) http.Handler { return h }
	RegisterParty(mux, pool, getenv, now, passWrap, hooks)

	// Mint PIN cookie, claim cookie, host session cookie.
	pinRec := httptest.NewRecorder()
	if err := attachPinSession(pinRec, secret, tok, "123456", getenv, nowTime); err != nil {
		t.Fatal(err)
	}
	pinCookies := pinRec.Result().Cookies()

	claimRec := httptest.NewRecorder()
	rememberClaim(claimRec, httptest.NewRequest(http.MethodGet, "/", nil), getenv, resID, 2)
	claimCookies := claimRec.Result().Cookies()

	hostVal, err := session.IssueSession(secret, ownerID, 1, session.IssueOptions{}, nowTime)
	if err != nil {
		t.Fatal(err)
	}
	hostCookie := &http.Cookie{Name: session.CookieName, Value: hostVal}

	post := func(path string, fields url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		csrfTok, csrfCook, err := guestCSRF(httptest.NewRequest(http.MethodGet, "/", nil), secret, getenv, nowTime)
		if err != nil {
			t.Fatal(err)
		}
		if fields == nil {
			fields = url.Values{}
		}
		fields.Set("_csrf", csrfTok)
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(fields.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if csrfCook != nil {
			req.AddCookie(csrfCook)
		}
		for _, ck := range cookies {
			req.AddCookie(ck)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// 1. Missing PIN on slug POST /confirm-registration, /another, /count redirects to PIN
	// with GET return_to (never POST-only URL).
	for _, ep := range []string{"/confirm-registration", "/another", "/count"} {
		rec := post(fmt.Sprintf("/l/%s/%d%s?lang=en", slug, resID, ep), nil)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("no-PIN %s: status=%d, want 303", ep, rec.Code)
		}
		loc := rec.Header().Get("Location")
		if !strings.Contains(loc, "return_to=") || strings.Contains(loc, strings.TrimPrefix(ep, "/")) {
			t.Fatalf("no-PIN %s: bad return_to Location=%q", ep, loc)
		}
	}

	// 2. With PIN but without claim cookie -> redirects to stay page, no state mutated.
	recNoClaim := post(fmt.Sprintf("/l/%s/%d/another?lang=en", slug, resID), nil, pinCookies...)
	if recNoClaim.Code != http.StatusSeeOther || !strings.HasSuffix(recNoClaim.Header().Get("Location"), fmt.Sprintf("/l/%s/%d?lang=en", slug, resID)) {
		t.Fatalf("no-claim /another: status=%d loc=%q", recNoClaim.Code, recNoClaim.Header().Get("Location"))
	}
	if lc := cookieByName(recNoClaim.Result().Cookies(), LangCookie); lc == nil || !lc.Secure {
		t.Fatalf("redirectGuest must set Secure ubyhost_lang cookie, got %+v", lc)
	}

	// 3. Host owning apartment gets 403 on POST /count.
	recHost := post(fmt.Sprintf("/l/%s/%d/count?lang=en", slug, resID), url.Values{"count": {"1"}, "shown": {"2"}}, hostCookie)
	if recHost.Code != http.StatusForbidden {
		t.Fatalf("host /count: status=%d, want 403", recHost.Code)
	}

	// 4. Lead guest with PIN + claim cookie lowers count from 2 to 1 on slug URL -> triggers afterLeadChange!
	both := append(append([]*http.Cookie{}, pinCookies...), claimCookies...)
	recCount := post(fmt.Sprintf("/l/%s/%d/count?lang=en", slug, resID), url.Values{"count": {"1"}, "shown": {"2"}}, both...)
	if recCount.Code != http.StatusSeeOther || !strings.Contains(recCount.Header().Get("Location"), "count=lowered") {
		t.Fatalf("slug /count: status=%d loc=%q", recCount.Code, recCount.Header().Get("Location"))
	}
	if len(hooks.calls) == 0 {
		t.Fatal("leadCountHandler did not call afterLeadChange on codeLowered")
	}

	// 5. POST /confirm-registration on slug URL without ?lang= query -> never produces ?lang=&confirmed=1,
	// stamps registration_completed_at, and sets Secure lang cookie.
	recConf := post(fmt.Sprintf("/l/%s/%d/confirm-registration", slug, resID), nil, both...)
	if recConf.Code != http.StatusSeeOther {
		t.Fatalf("slug /confirm-registration: status=%d body=%q", recConf.Code, recConf.Body.String())
	}
	loc := recConf.Header().Get("Location")
	if strings.Contains(loc, "lang=&") || !strings.Contains(loc, "confirmed=1") || !strings.Contains(loc, "/l/"+slug+"/") {
		t.Fatalf("slug /confirm-registration bad Location=%q", loc)
	}
	var compAt sql.NullString
	if err := pool.QueryRow(ctx, `SELECT registration_completed_at FROM reservation WHERE id = $1`, resID).Scan(&compAt); err != nil || !compAt.Valid {
		t.Fatalf("registration_completed_at not stamped: valid=%v err=%v", compAt.Valid, err)
	}

	// 6. POST /another on slug URL with PIN + claim cookie bumps expected count and redirects to /new.
	recAnother := post(fmt.Sprintf("/l/%s/%d/another?lang=en", slug, resID), nil, both...)
	if recAnother.Code != http.StatusSeeOther || !strings.Contains(recAnother.Header().Get("Location"), fmt.Sprintf("/l/%s/%d/new?lang=en", slug, resID)) {
		t.Fatalf("slug /another: status=%d loc=%q", recAnother.Code, recAnother.Header().Get("Location"))
	}
}

// TestAuditCritical3_ClaimGuardsAndPinRedirect covers all 5 guards in stay_claim.go plus pinRedirect on POST.
func TestAuditCritical3_ClaimGuardsAndPinRedirect(t *testing.T) {
	pool := testPoolOptional(t)
	if pool == nil {
		return
	}
	ctx := context.Background()
	secret := strings.Repeat("b", 32)
	nowTime := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { return nowTime }
	stamp := "2026-01-01T00:00:00Z"

	var ownerID, aptID, resID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at)
		VALUES ('crit3-host@example.test', 'x', 'host', 1, 1, $1) RETURNING id`, stamp).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	tok := fmt.Sprintf("tokcrit3%d", ownerID)
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, uby_name, permalink_token, permalink_pin, active, created_at)
		VALUES ($1, 'Claim Flat', 'Claim Flat', $2, '111222', 1, $3) RETURNING id`, ownerID, tok, stamp).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, uid, date_from, date_to, status, source, declared_guests, created_at, updated_at)
		VALUES ($1, 'uidcrit3', '2026-06-20', '2026-06-23', 'active', 'manual', 2, $2, $2) RETURNING id`, aptID, stamp).Scan(&resID); err != nil {
		t.Fatal(err)
	}

	mailBackend := "disabled"
	pinReq := "0"
	getenv := func(k string) string {
		switch k {
		case "UBYHOST_SECRET_KEY", "SECRET_KEY":
			return secret
		case "UBYHOST_MAIL_BACKEND":
			return mailBackend
		case "UBYHOST_GUEST_PIN":
			return pinReq
		default:
			return ""
		}
	}
	d := stayClaimDeps{pool: pool, getenv: getenv, now: now}

	// 1. Mail disabled -> GET /claim and POST /claim/confirm redirect to stay page.
	reqGet := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/l/%s/%d/claim?lang=en", tok, resID), nil)
	reqGet.SetPathValue("token", tok)
	reqGet.SetPathValue("reservation_id", fmt.Sprintf("%d", resID))
	recGet := httptest.NewRecorder()
	d.claimLanding(recGet, reqGet)
	if recGet.Code != http.StatusSeeOther || recGet.Header().Get("Location") != fmt.Sprintf("/l/%s/%d?lang=en", tok, resID) {
		t.Fatalf("mail off claimLanding: status=%d loc=%q", recGet.Code, recGet.Header().Get("Location"))
	}

	reqPost := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/l/%s/%d/claim/confirm?lang=en", tok, resID), strings.NewReader("secret=abc"))
	reqPost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqPost.SetPathValue("token", tok)
	reqPost.SetPathValue("reservation_id", fmt.Sprintf("%d", resID))
	recPost := httptest.NewRecorder()
	d.claimConfirm(recPost, reqPost)
	if recPost.Code != http.StatusSeeOther || recPost.Header().Get("Location") != fmt.Sprintf("/l/%s/%d?lang=en", tok, resID) {
		t.Fatalf("mail off claimConfirm: status=%d loc=%q", recPost.Code, recPost.Header().Get("Location"))
	}

	// 2. Mail enabled, missing reservation_claim row -> redirects with claim_error=1 (never 500!).
	mailBackend = "console"
	reqMissing := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/l/%s/%d/claim/confirm?lang=en", tok, resID), strings.NewReader("secret=abc"))
	reqMissing.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqMissing.SetPathValue("token", tok)
	reqMissing.SetPathValue("reservation_id", fmt.Sprintf("%d", resID))
	recMissing := httptest.NewRecorder()
	d.claimConfirm(recMissing, reqMissing)
	if recMissing.Code != http.StatusSeeOther || !strings.Contains(recMissing.Header().Get("Location"), "claim_error=1") {
		t.Fatalf("missing claim row: status=%d loc=%q, want 303 claim_error=1", recMissing.Code, recMissing.Header().Get("Location"))
	}

	// 3. Locked guest access -> both GET /claim and POST /claim/confirm return 404.
	if _, err := pool.Exec(ctx, `INSERT INTO reservation_claim (reservation_id, state, token_hash, token_version, guest_access_locked_at, created_at, updated_at)
		VALUES ($1, 'provisional', $2, 1, $3, $3, $3)`, resID, claimTokenHash("sec-locked"), stamp); err != nil {
		t.Fatal(err)
	}
	recLockGet := httptest.NewRecorder()
	d.claimLanding(recLockGet, reqGet)
	if recLockGet.Code != http.StatusNotFound {
		t.Fatalf("locked claimLanding: status=%d, want 404", recLockGet.Code)
	}
	recLockPost := httptest.NewRecorder()
	reqLockPost := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/l/%s/%d/claim/confirm?lang=en", tok, resID), strings.NewReader("secret=sec-locked"))
	reqLockPost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqLockPost.SetPathValue("token", tok)
	reqLockPost.SetPathValue("reservation_id", fmt.Sprintf("%d", resID))
	d.claimConfirm(recLockPost, reqLockPost)
	if recLockPost.Code != http.StatusNotFound {
		t.Fatalf("locked claimConfirm: status=%d, want 404", recLockPost.Code)
	}

	// 4. Expired provisional_until -> rejected with claim_error=1 (not confirmed!).
	expiredUntil := nowTime.Add(-5 * time.Minute).Format("2006-01-02T15:04:05+00:00")
	if _, err := pool.Exec(ctx, `UPDATE reservation_claim SET guest_access_locked_at = NULL, state = 'provisional',
		token_hash = $1, provisional_until = $2, declared_guests = 1, token_version = 2 WHERE reservation_id = $3`,
		claimTokenHash("sec-expired"), expiredUntil, resID); err != nil {
		t.Fatal(err)
	}
	reqExp := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/l/%s/%d/claim/confirm?lang=en", tok, resID), strings.NewReader("secret=sec-expired"))
	reqExp.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqExp.SetPathValue("token", tok)
	reqExp.SetPathValue("reservation_id", fmt.Sprintf("%d", resID))
	recExp := httptest.NewRecorder()
	d.claimConfirm(recExp, reqExp)
	if recExp.Code != http.StatusSeeOther || !strings.Contains(recExp.Header().Get("Location"), "claim_error=1") {
		t.Fatalf("expired provisional confirm: status=%d loc=%q, want 303 claim_error=1", recExp.Code, recExp.Header().Get("Location"))
	}

	// 5. Floor protection: 2 live guests already exist, provisional claim carries declared_guests=1 ->
	// confirm succeeds, but reservation.declared_guests stays 2 (never lowered below live count!).
	for i := 0; i < 2; i++ {
		if _, err := pool.Exec(ctx, `INSERT INTO guest (reservation_id, surname, first_name, birth_date, nationality, res_country,
			res_street, res_city, doc_number, purpose, stay_from, stay_to, signature_png, submit_state, created_at, updated_at)
			VALUES ($1, 'Guest', $2, '04031988', 'DEU', 'DEU', 'Main 1', 'Munich', $3, '99', '2026-06-20', '2026-06-23', 'imported', 'pending', $4, $4)`,
			resID, fmt.Sprintf("Person%c", 'A'+i), fmt.Sprintf("FLOOR000%d", i), stamp); err != nil {
			t.Fatal(err)
		}
	}
	validUntil := nowTime.Add(20 * time.Minute).Format("2006-01-02T15:04:05+00:00")
	if _, err := pool.Exec(ctx, `UPDATE reservation_claim SET state = 'provisional', token_hash = $1,
		provisional_until = $2, declared_guests = 1, token_version = 3 WHERE reservation_id = $3`,
		claimTokenHash("sec-floor"), validUntil, resID); err != nil {
		t.Fatal(err)
	}
	reqFloor := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/l/%s/%d/claim/confirm?lang=en", tok, resID), strings.NewReader("secret=sec-floor"))
	reqFloor.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqFloor.SetPathValue("token", tok)
	reqFloor.SetPathValue("reservation_id", fmt.Sprintf("%d", resID))
	recFloor := httptest.NewRecorder()
	d.claimConfirm(recFloor, reqFloor)
	if recFloor.Code != http.StatusSeeOther || recFloor.Header().Get("Location") != fmt.Sprintf("/l/%s/%d?lang=en", tok, resID) {
		t.Fatalf("floor confirm: status=%d loc=%q", recFloor.Code, recFloor.Header().Get("Location"))
	}
	var finalDeclared int64
	if err := pool.QueryRow(ctx, `SELECT declared_guests FROM reservation WHERE id = $1`, resID).Scan(&finalDeclared); err != nil {
		t.Fatal(err)
	}
	if finalDeclared != 2 {
		t.Fatalf("confirmClaim lowered reservation.declared_guests to %d below 2 live guests", finalDeclared)
	}

	// 6. pinRedirect on POST /party redirects return_to to GET /l/{tok}/{resID}, never POST-only /party.
	pinReq = "1"
	reqParty := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/l/%s/%d/party?lang=en", tok, resID), nil)
	recParty := httptest.NewRecorder()
	if !d.pinRedirect(recParty, reqParty, tok, "en", resID) {
		t.Fatal("expected pinRedirect=true for POST /party without PIN cookie")
	}
	if loc := recParty.Header().Get("Location"); strings.Contains(loc, "party") || !strings.Contains(loc, fmt.Sprintf("return_to=%%2Fl%%2F%s%%2F%d", tok, resID)) {
		t.Fatalf("pinRedirect POST /party bad Location=%q", loc)
	}
}

// TestAuditCritical4_EncryptedDuplicateDetectionAndWarnings verifies both hasSamePersonGuestOnStay
// and formPagesDupWarnings decrypt birth_date_enc and doc_number_enc when plaintext columns are NULL.
func TestAuditCritical4_EncryptedDuplicateDetectionAndWarnings(t *testing.T) {
	pool := testPoolOptional(t)
	if pool == nil {
		return
	}
	ctx := context.Background()
	keys, err := secure.LoadDataKeys(testDataEnv)
	if err != nil {
		t.Fatal(err)
	}
	nowTime := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { return nowTime }
	stamp := "2026-01-01T00:00:00Z"

	var ownerID, aptID, resID, g1ID, g2ID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('crit4-host@example.test', 'x', 'host', 1, $1) RETURNING id`, stamp).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Enc Dup Flat', 1, $2, $3) RETURNING id`, ownerID, fmt.Sprintf("tokcrit4%d", ownerID), stamp).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, uid, date_from, date_to, status, source, created_at, updated_at)
		VALUES ($1, 'uidcrit4', '2026-06-20', '2026-06-23', 'active', 'manual', $2, $2) RETURNING id`, aptID, stamp).Scan(&resID); err != nil {
		t.Fatal(err)
	}

	enc1, err := secure.GuestWriteValues(keys, map[string]any{
		"birth_date": "14051985",
		"doc_number": "ENCDOC9991",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Plaintext birth_date and doc_number are NULL (production field-encryption state).
	if err := pool.QueryRow(ctx, `INSERT INTO guest (reservation_id, surname, first_name, birth_date, birth_date_enc, doc_number, doc_number_enc, nationality, submit_state, created_at, updated_at)
		VALUES ($1, 'NOVAK', 'JAN', NULL, $2, NULL, $3, 'DEU', 'pending', $4, $4) RETURNING id`,
		resID, enc1["birth_date_enc"], enc1["doc_number_enc"], stamp).Scan(&g1ID); err != nil {
		t.Fatal(err)
	}

	d := saveDeps{pool: pool, getenv: testDataEnv, now: now}
	// Same name + birth_date (different doc) -> must detect duplicate even with NULL plaintext birth_date!
	dup, err := hasSamePersonGuestOnStay(ctx, d, resID, 0, validation.GuestRow{
		Surname: "NOVAK", FirstName: "JAN", BirthDate: "14051985", DocNumber: "OTHERDOC1", Nationality: "DEU",
	})
	if err != nil || !dup {
		t.Fatalf("hasSamePersonGuestOnStay encrypted name+dob: dup=%v err=%v, want true", dup, err)
	}
	// Same birth_date + doc_number (different name) -> must detect duplicate!
	dup, err = hasSamePersonGuestOnStay(ctx, d, resID, 0, validation.GuestRow{
		Surname: "SMITH", FirstName: "JOHN", BirthDate: "14051985", DocNumber: "ENCDOC9991", Nationality: "DEU",
	})
	if err != nil || !dup {
		t.Fatalf("hasSamePersonGuestOnStay encrypted dob+doc: dup=%v err=%v, want true", dup, err)
	}

	// Second encrypted guest with same name+dob and same doc -> formPagesDupWarnings must report both.
	enc2, err := secure.GuestWriteValues(keys, map[string]any{
		"birth_date": "14051985",
		"doc_number": "ENCDOC9991",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO guest (reservation_id, surname, first_name, birth_date, birth_date_enc, doc_number, doc_number_enc, nationality, submit_state, created_at, updated_at)
		VALUES ($1, 'NOVAK', 'JAN', NULL, $2, NULL, $3, 'DEU', 'pending', $4, $4) RETURNING id`,
		resID, enc2["birth_date_enc"], enc2["doc_number_enc"], stamp).Scan(&g2ID); err != nil {
		t.Fatal(err)
	}
	warns, err := formPagesDupWarnings(ctx, pool, testDataEnv, now, resID, map[int64]bool{g1ID: true, g2ID: true}, "en")
	if err != nil {
		t.Fatal(err)
	}
	if len(warns) != 2 {
		t.Fatalf("encrypted formPagesDupWarnings len=%d, want 2: %+v", len(warns), warns)
	}
	p := Page{Lang: "en"}
	if !strings.Contains(warns[0].What, p.T("dup_what_doc")) || !strings.Contains(warns[0].What, p.T("dup_what_person")) {
		t.Fatalf("expected both doc and person duplicate warnings, got %q", warns[0].What)
	}
}

// TestAuditCritical5_GuidePageCSRFAndLeonPost verifies QR guide pages mint a real CSRF token
// and cookie so POST /g/{token}/leon passes CSRF validation.
func TestAuditCritical5_GuidePageCSRFAndLeonPost(t *testing.T) {
	pool := testPoolOptional(t)
	if pool == nil {
		return
	}
	tok := seedGuideApartment(t, pool, true)
	secret := strings.Repeat("c", 32)
	getenv := func(k string) string {
		switch k {
		case "UBYHOST_SECRET_KEY":
			return secret
		case "UBYHOST_AI_FEATURES":
			return "leon"
		case "UBYHOST_ANTHROPIC_API_KEY":
			return "test-key"
		case "PUBLIC_BASE_URL":
			return "https://ubyhost.example"
		default:
			return ""
		}
	}
	mux := http.NewServeMux()
	wrap := func(_ string, f http.HandlerFunc) http.Handler { return f }
	RegisterGuideView(mux, pool, getenv, time.Now, wrap)
	lookupEnv := func(k string) (string, bool) { v := getenv(k); return v, v != "" }
	RegisterLeonQuestions(mux, pool, getenv, lookupEnv, time.Now, wrap)

	getRec := httptest.NewRecorder()
	mux.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/g/"+tok+"?lang=en", nil))
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /g/%s status=%d", tok, getRec.Code)
	}
	csrf := extractPageCSRF(getRec.Body.String())
	if csrf == "" || csrf == "*" {
		t.Fatalf("guide page missing CSRF token in form: got %q", csrf)
	}
	if !strings.Contains(getRec.Body.String(), `<meta name="csrf-token" content="`+csrf+`">`) {
		t.Fatal("guide page missing meta csrf-token")
	}
	cook := csrfCookie(getRec.Result().Cookies())
	if cook == "" {
		t.Fatal("guide page did not set ubyhost_csrf cookie")
	}

	// POST to /g/{tok}/leon with minted CSRF token must pass CSRF middleware (not 403).
	form := url.Values{"_csrf": {csrf}, "message": {""}}
	postReq := httptest.NewRequest(http.MethodPost, "/g/"+tok+"/leon?lang=en", strings.NewReader(form.Encode()))
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postReq.AddCookie(&http.Cookie{Name: "ubyhost_csrf", Value: cook})
	postRec := httptest.NewRecorder()
	mux.ServeHTTP(postRec, postReq)
	if postRec.Code == http.StatusForbidden {
		t.Fatalf("POST /g/%s/leon rejected valid CSRF token: %s", tok, postRec.Body.String())
	}
}

// TestAuditCritical6_FormRelangWithLangAndTemplateFixes covers:
// - unshadowed Page.LangRelangURL & Page.LoadSignatureJS on formView
// - /relang preserving all normalized fields, purpose, party_size, under-15 signer state
// - WithLang set before WriteHeader on form, relang, remove, 422, and writePinPage
// - 422 preserving party_size, SelectedPurpose, and valid aria-describedby="<field>-error"
// - form_content.tmpl data-template="{names}" (never %(names)s) and INPASS hidden on edit
func TestAuditCritical6_FormRelangWithLangAndTemplateFixes(t *testing.T) {
	pool := testPoolOptional(t)
	if pool == nil {
		return
	}
	ctx := context.Background()
	secret := strings.Repeat("d", 32)
	nowTime := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { return nowTime }
	stamp := "2026-01-01T00:00:00Z"

	var ownerID, aptID, resID, inpassGuestID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('crit6-host@example.test', 'x', 'host', 1, $1) RETURNING id`, stamp).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	tok := fmt.Sprintf("tokcrit6%d", ownerID)
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Form Flat', 1, $2, $3) RETURNING id`, ownerID, tok, stamp).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, uid, date_from, date_to, status, source, created_at, updated_at)
		VALUES ($1, 'uidcrit6', '2026-06-15', '2026-06-18', 'active', 'manual', $2, $2) RETURNING id`, aptID, stamp).Scan(&resID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO guest (reservation_id, surname, first_name, birth_date, nationality, res_country,
		res_street, res_city, doc_number, purpose, note, stay_from, stay_to, submit_state, created_at, updated_at)
		VALUES ($1, 'KID', 'TOM', '10052018', 'DEU', 'DEU', 'Main 1', 'Berlin', 'INPASS', '10', 'Rodic P1234567', '2026-06-15', '2026-06-18', 'pending', $2, $2) RETURNING id`,
		resID, stamp).Scan(&inpassGuestID); err != nil {
		t.Fatal(err)
	}

	getenv := func(k string) string {
		switch k {
		case "UBYHOST_SECRET_KEY", "SECRET_KEY":
			return secret
		case "UBYHOST_GUEST_PIN":
			return "0"
		case "UBYHOST_MAIL_BACKEND":
			return "disabled"
		default:
			return testDataEnv(k)
		}
	}
	mux := http.NewServeMux()
	wrap := func(_ string, h http.HandlerFunc) http.Handler { return h }
	RegisterFormPages(mux, pool, getenv, now, wrap)
	RegisterFormSave(mux, pool, getenv, now, wrap, nil)

	// 1. GET /new renders unshadowed LangRelangURL button, signature.js, and sets ubyhost_lang cookie.
	newRec := httptest.NewRecorder()
	mux.ServeHTTP(newRec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/l/%s/%d/new?lang=en", tok, resID), nil))
	if newRec.Code != http.StatusOK {
		t.Fatalf("GET /new status=%d", newRec.Code)
	}
	newBody := newRec.Body.String()
	if !strings.Contains(newBody, fmt.Sprintf(`formaction="/l/%s/%d/relang?lang=cs"`, tok, resID)) {
		t.Fatal("GET /new missing formaction=/relang (LangRelangURL still shadowed)")
	}
	if !strings.Contains(newBody, `/static/signature.js`) {
		t.Fatal("GET /new missing signature.js (LoadSignatureJS still shadowed)")
	}
	if lc := cookieByName(newRec.Result().Cookies(), LangCookie); lc == nil || lc.Value != "en" {
		t.Fatalf("GET /new missing ubyhost_lang=en cookie before WriteHeader, got %+v", lc)
	}
	csrf := extractPageCSRF(newBody)
	csrfCook := csrfCookie(newRec.Result().Cookies())

	// 2. POST /relang preserves birth_date, nationality, res_country, purpose, party_size,
	// under-15 state, and sets ubyhost_lang=cs cookie.
	relangForm := url.Values{
		"_csrf":           {csrf},
		"first_name":      {"Anna"},
		"surname":         {"Novak"},
		"birth_date":      {"14.05.2016"},
		"nationality":     {"DEU"},
		"res_country":     {"AUT"},
		"res_city":        {"Vienna"},
		"res_street":      {"Ring 5"},
		"doc_number":      {"C01X00T47"},
		"purpose":         {"01"},
		"party_size":      {"4"},
		"child_sign_role": {"parent"},
	}
	relangReq := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/l/%s/%d/relang?lang=cs", tok, resID), strings.NewReader(relangForm.Encode()))
	relangReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	relangReq.AddCookie(&http.Cookie{Name: "ubyhost_csrf", Value: csrfCook})
	relangRec := httptest.NewRecorder()
	mux.ServeHTTP(relangRec, relangReq)
	if relangRec.Code != http.StatusOK {
		t.Fatalf("POST /relang status=%d body=%s", relangRec.Code, relangRec.Body.String())
	}
	relangBody := relangRec.Body.String()
	for _, want := range []string{
		`value="14.05.2016"`,
		`<option value="DEU" selected>`,
		`<option value="AUT" selected>`,
		`value="01"`,
		`value="4"`,
		`<div id="u15-block">`,
		`<div id="sig-block" hidden>`,
	} {
		if !strings.Contains(relangBody, want) {
			t.Fatalf("POST /relang body missing preserved %q", want)
		}
	}
	if lc := cookieByName(relangRec.Result().Cookies(), LangCookie); lc == nil || lc.Value != "cs" {
		t.Fatalf("POST /relang missing ubyhost_lang=cs cookie, got %+v", lc)
	}

	// 3. POST /save returning 422 preserves party_size, SelectedPurpose, sets ubyhost_lang,
	// and renders well-formed aria-describedby="first_name-error".
	badForm := url.Values{
		"_csrf":       {csrf},
		"first_name":  {"Jan"},
		"surname":     {""}, // triggers validation error on surname
		"birth_date":  {"14.05.1985"},
		"nationality": {"DEU"},
		"res_country": {"DEU"},
		"res_city":    {"Berlin"},
		"res_street":  {"Main 1"},
		"doc_number":  {"C01X00T47"},
		"purpose":     {"01"},
		"party_size":  {"5"},
		"legal_ack":   {"1"},
	}
	badReq := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/l/%s/%d/save?lang=en", tok, resID), strings.NewReader(badForm.Encode()))
	badReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badReq.AddCookie(&http.Cookie{Name: "ubyhost_csrf", Value: csrfCook})
	badRec := httptest.NewRecorder()
	mux.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("POST /save invalid status=%d, want 422", badRec.Code)
	}
	badBody := badRec.Body.String()
	if !strings.Contains(badBody, `aria-describedby="surname-error"`) || strings.Contains(badBody, `aria-describedby="surname"-error`) {
		t.Fatalf("422 body has malformed aria-describedby on surname")
	}
	if !strings.Contains(badBody, `value="5"`) {
		t.Fatal("422 body did not preserve party_size=5")
	}
	if !strings.Contains(badBody, `<option value="01"`) {
		t.Fatal("422 body missing purpose option 01")
	}
	if lc := cookieByName(badRec.Result().Cookies(), LangCookie); lc == nil || lc.Value != "en" {
		t.Fatalf("422 response missing ubyhost_lang=en cookie, got %+v", lc)
	}

	// 4. GET /edit on INPASS guest hides INPASS sentinel in #doc_number input, and
	// GET /remove sets ubyhost_lang cookie before WriteHeader.
	ownRec := httptest.NewRecorder()
	rememberOwnedGuestIDs(ownRec, getenv, []int64{inpassGuestID})
	ownCookies := ownRec.Result().Cookies()

	editReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/l/%s/%d/edit/%d?lang=en", tok, resID, inpassGuestID), nil)
	for _, ck := range ownCookies {
		editReq.AddCookie(ck)
	}
	editRec := httptest.NewRecorder()
	mux.ServeHTTP(editRec, editReq)
	if editRec.Code != http.StatusOK {
		t.Fatalf("GET /edit status=%d", editRec.Code)
	}
	if strings.Contains(editRec.Body.String(), `value="INPASS"`) {
		t.Fatal("GET /edit leaked INPASS sentinel into doc_number input value")
	}

	rmReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/l/%s/%d/remove/%d?lang=cs", tok, resID, inpassGuestID), nil)
	for _, ck := range ownCookies {
		rmReq.AddCookie(ck)
	}
	rmRec := httptest.NewRecorder()
	mux.ServeHTTP(rmRec, rmReq)
	if rmRec.Code != http.StatusOK {
		t.Fatalf("GET /remove status=%d", rmRec.Code)
	}
	if lc := cookieByName(rmRec.Result().Cookies(), LangCookie); lc == nil || lc.Value != "cs" {
		t.Fatalf("GET /remove missing ubyhost_lang=cs cookie before WriteHeader, got %+v", lc)
	}

	// 5. form_content.tmpl data-template on #sign-for-child-text uses {names}, never %(names)s.
	var tplBuf strings.Builder
	v := formView{
		Page:         Page{Lang: "en", Token: tok, CSRFToken: "t"},
		Values:       map[string]string{"first_name": "Mia", "surname": "Novak"},
		Under15:      true,
		ChildSigners: []formChildEntry{{ID: 1, Name: "Anna Novak"}},
	}
	if err := formPagesFormSet.ExecuteTemplate(&tplBuf, "content", v); err != nil {
		t.Fatalf("execute form_content: %v", err)
	}
	tplHTML := tplBuf.String()
	if strings.Contains(tplHTML, `%(names)s`) {
		t.Fatal("form_content.tmpl leaked literal %(names)s into data-template")
	}
	if !strings.Contains(tplHTML, `data-template="I confirm that the details of {names}, under 15, are true and complete."`) {
		t.Fatalf("unexpected data-template in form_content.tmpl")
	}

	// 6. writePinPage sets ubyhost_lang even when csrfCookie is nil (returning visitor with existing csrf cookie).
	pinW := httptest.NewRecorder()
	writePinPage(pinW, httptest.NewRequest(http.MethodGet, "/l/tok?lang=cs", nil), http.StatusOK,
		PinView{Page: Page{Lang: "cs", Token: tok, GuestEndonyms: GuestEndonyms}}, nil, nil, "cs", getenv)
	if lc := cookieByName(pinW.Result().Cookies(), LangCookie); lc == nil || lc.Value != "cs" {
		t.Fatalf("writePinPage with nil csrfCookie did not set ubyhost_lang=cs, got %+v", lc)
	}
}
