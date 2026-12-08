package guest

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

func TestClaimTemplateTurnstileWidgetAndScript(t *testing.T) {
	const widget = `<div class="cf-turnstile" data-sitekey="site-key-123" data-action="guest_claim"></div>`
	const script = `<script src="https://challenges.cloudflare.com/turnstile/v0/api.js" async defer></script>`

	cases := []struct {
		name     string
		required bool
		key      string
		want     bool
	}{
		{"required with key", true, "site-key-123", true},
		{"disabled", false, "site-key-123", false},
		{"required without key", true, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			v := claimView{
				Page:             Page{Lang: "en"},
				StayFrom:         "2026-06-01",
				StayTo:           "2026-06-05",
				DeclaredGuests:   1,
				RequireTurnstile: tc.required,
				TurnstileSiteKey: tc.key,
			}
			if err := claimSet.ExecuteTemplate(&buf, "guest.base", v); err != nil {
				t.Fatalf("render claimSet: %v", err)
			}
			html := buf.String()
			if got := strings.Contains(html, widget); got != tc.want {
				t.Errorf("widget present = %v, want %v", got, tc.want)
			}
			if got := strings.Contains(html, script); got != tc.want {
				t.Errorf("api.js script present = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRenderClaimPageProductionTurnstileEnv(t *testing.T) {
	pool := testPoolOptional(t)
	if pool == nil {
		return
	}
	secret := strings.Repeat("k", 32)
	t.Setenv("UBYHOST_SECRET_KEY", secret)
	t.Setenv("UBYHOST_GUEST_PIN", "0")
	t.Setenv("UBYHOST_MAIL_BACKEND", "console")
	now := func() time.Time { return time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC) }
	ctx := context.Background()
	stamp := "2026-01-01T00:00:00Z"
	wrap := func(_ string, h http.HandlerFunc) http.Handler { return h }

	aptID := time.Now().UnixNano()%8000000000 + 7100000
	userID := aptID
	resID := aptID + 1
	tok := fmt.Sprintf("claimts%d", aptID)
	mustExecGuest(t, ctx, pool, `INSERT INTO user_account (id, username, password_hash, role, active, created_at)
		VALUES ($1, $2, 'x', 'host', 1, $3) ON CONFLICT DO NOTHING`, userID, fmt.Sprintf("h%d@example.test", aptID), stamp)
	mustExecGuest(t, ctx, pool, `INSERT INTO apartment (id, owner_user_id, internal_name, city_en, active, permalink_token, created_at)
		VALUES ($1, $2, 'Flat', 'Prague', 1, $3, $4)`, aptID, userID, tok, stamp)
	mustExecGuest(t, ctx, pool, `INSERT INTO reservation (id, apartment_id, uid, status, source, date_from, date_to, created_at, updated_at)
		VALUES ($1, $2, $3, 'active', 'manual', $4, $5, $6, $6)`, resID, aptID, fmt.Sprintf("stay-%d", resID), "2026-06-10", "2026-06-12", stamp)

	const siteKey = "0x4AAAAAAAtestSiteKey"
	const wantWidget = `<div class="cf-turnstile" data-sitekey="` + siteKey + `" data-action="guest_claim"></div>`
	const wantScript = `<script src="https://challenges.cloudflare.com/turnstile/v0/api.js" async defer></script>`

	t.Run("production turnstile threshold", func(t *testing.T) {
		getenv := func(k string) string {
			switch k {
			case "UBYHOST_SECRET_KEY":
				return secret
			case "UBYHOST_GUEST_PIN":
				return "0"
			case "UBYHOST_MAIL_BACKEND":
				return "console"
			case "UBYHOST_DEPLOYMENT":
				return "production"
			case "TURNSTILE_SITE_KEY":
				return siteKey
			case "TURNSTILE_SECRET":
				return "0x4AAAAAAAtestSecret"
			case "TURNSTILE_HOSTNAMES":
				return "ubyhost.com"
			}
			return os.Getenv(k)
		}
		mux := http.NewServeMux()
		RegisterStayClaim(mux, pool, getenv, now, wrap, nil)

		// First attempts from a fresh IP do not require Turnstile.
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/l/%s/%d?lang=en", tok, resID), nil)
		req.RemoteAddr = "198.51.100.10:12345"
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET status %d", rec.Code)
		}
		if body := rec.Body.String(); strings.Contains(body, "cf-turnstile") || strings.Contains(body, "challenges.cloudflare.com/turnstile/v0/api.js") {
			t.Errorf("fresh IP should not require Turnstile on initial claim attempt")
		}

		// After claimTurnstileThreshold prior claim_start attempts, Turnstile activates.
		for i := 0; i < claimTurnstileThreshold; i++ {
			if err := rateRecord(ctx, pool, "claim_start", "198.51.100.10:claim:"+tok, now()); err != nil {
				t.Fatalf("rateRecord %d: %v", i, err)
			}
		}
		req2 := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/l/%s/%d?lang=en", tok, resID), nil)
		req2.RemoteAddr = "198.51.100.10:12345"
		rec2 := httptest.NewRecorder()
		mux.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusOK {
			t.Fatalf("GET status %d", rec2.Code)
		}
		body2 := rec2.Body.String()
		if !strings.Contains(body2, wantWidget) {
			t.Errorf("missing turnstile widget in claim page after threshold")
		}
		if !strings.Contains(body2, wantScript) {
			t.Errorf("missing turnstile api.js script in claim page after threshold")
		}
	})

	t.Run("turnstile disabled", func(t *testing.T) {
		getenv := func(k string) string {
			switch k {
			case "UBYHOST_SECRET_KEY":
				return secret
			case "UBYHOST_GUEST_PIN":
				return "0"
			case "UBYHOST_MAIL_BACKEND":
				return "console"
			case "UBYHOST_DEPLOYMENT":
				return "development"
			case "TURNSTILE_SITE_KEY", "TURNSTILE_SECRET", "TURNSTILE_HOSTNAMES":
				return ""
			}
			return ""
		}
		mux := http.NewServeMux()
		RegisterStayClaim(mux, pool, getenv, now, wrap, nil)
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/l/%s/%d?lang=en", tok, resID), nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET status %d", rec.Code)
		}
		body := rec.Body.String()
		if strings.Contains(body, "cf-turnstile") {
			t.Errorf("unexpected turnstile widget when disabled")
		}
		if strings.Contains(body, "challenges.cloudflare.com/turnstile/v0/api.js") {
			t.Errorf("unexpected turnstile script when disabled")
		}
	})
}

func TestConfirmTemplateIncludesClaimJS(t *testing.T) {
	var buf bytes.Buffer
	v := confirmView{
		Page:      Page{Lang: "en"},
		StayFrom:  "2026-06-01",
		StayTo:    "2026-06-05",
		CSRFToken: "tok",
		ActionURL: "/l/abc/1/claim?lang=en",
	}
	if err := confirmSet.ExecuteTemplate(&buf, "guest.base", v); err != nil {
		t.Fatalf("render confirmSet: %v", err)
	}
	html := buf.String()
	if !strings.Contains(html, `<script src="/static/claim.js?v=20260918a"></script>`) {
		t.Errorf("confirm template missing claim.js script tag")
	}
	if !strings.Contains(html, `id="claim-secret"`) {
		t.Errorf("confirm template missing #claim-secret input")
	}
}

func TestFormContentTemplateScripts(t *testing.T) {
	var buf bytes.Buffer
	v := formView{
		Page:            Page{Lang: "en"},
		ReservationID:   42,
		RequirePassport: true,
		RuianSuggestURL: "/l/abc/42/ruian",
		Values:          map[string]string{},
		SaveActionLabel: "Save",
	}
	if err := formPagesFormSet.ExecuteTemplate(&buf, "guest.base", v); err != nil {
		t.Fatalf("render formPagesFormSet: %v", err)
	}
	html := buf.String()

	// Passport photo upload JS
	for _, needle := range []string{
		"document.getElementById('passport-take-btn')",
		"document.getElementById('passport-choose-btn')",
		"var MAX_IMAGE = 5 * 1024 * 1024;",
		"var MAX_PDF = 15 * 1024 * 1024;",
	} {
		if !strings.Contains(html, needle) {
			t.Errorf("form HTML missing %q", needle)
		}
	}
	// Verify Go html/template produced valid JS strings, not double-quoted twice (""..."").
	wantTooLarge := `tooLargeImage: "` + v.T("passport_photo_too_large_image") + `",`
	if !strings.Contains(html, wantTooLarge) {
		t.Errorf("expected single-quoted JS string %q in form HTML", wantTooLarge)
	}
	if strings.Contains(html, `tooLargeImage: ""`) {
		t.Errorf("tooLargeImage was double-quoted twice")
	}

	// Nationality -> res_country auto-sync JS
	if !strings.Contains(html, "if (!touched) residence.value = nationality.value || '';") {
		t.Errorf("form HTML missing nationality->res_country auto-sync script")
	}

	// RUIAN suggest JS
	if !strings.Contains(html, `var url = "\/l\/abc\/42\/ruian";`) && !strings.Contains(html, `var url = "/l/abc/42/ruian";`) {
		t.Errorf("form HTML missing RUIAN suggest URL assignment")
	}
	if !strings.Contains(html, "fetch(url + '?q=' + encodeURIComponent(q)") {
		t.Errorf("form HTML missing RUIAN suggest fetch logic")
	}
}

func TestPartySizeHostOwnedUnclaimedSkipsTurnstile(t *testing.T) {
	pool := testPoolOptional(t)
	if pool == nil {
		return
	}
	secret := strings.Repeat("k", 32)
	t.Setenv("UBYHOST_SECRET_KEY", secret)
	t.Setenv("UBYHOST_GUEST_PIN", "0")
	t.Setenv("UBYHOST_MAIL_BACKEND", "console")
	nowTime := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { return nowTime }
	ctx := context.Background()
	stamp := "2026-01-01T00:00:00Z"
	wrap := func(_ string, h http.HandlerFunc) http.Handler { return h }

	getenv := func(k string) string {
		switch k {
		case "UBYHOST_SECRET_KEY":
			return secret
		case "UBYHOST_GUEST_PIN":
			return "0"
		case "UBYHOST_MAIL_BACKEND":
			return "console"
		case "UBYHOST_DEPLOYMENT":
			return "production"
		case "TURNSTILE_SITE_KEY":
			return "0x4AAAAAAAtestSiteKey"
		case "TURNSTILE_SECRET":
			return "0x4AAAAAAAtestSecret"
		case "TURNSTILE_HOSTNAMES":
			return "ubyhost.com"
		}
		return os.Getenv(k)
	}

	aptID := time.Now().UnixNano()%8000000000 + 7200000
	userID := aptID
	resID := aptID + 1
	tok := fmt.Sprintf("hostparty%d", aptID)
	mustExecGuest(t, ctx, pool, `INSERT INTO user_account (id, username, password_hash, role, active, session_version, created_at)
		VALUES ($1, $2, 'x', 'host', 1, 1, $3) ON CONFLICT DO NOTHING`, userID, fmt.Sprintf("h%d@example.test", aptID), stamp)
	mustExecGuest(t, ctx, pool, `INSERT INTO apartment (id, owner_user_id, internal_name, city_en, active, permalink_token, created_at)
		VALUES ($1, $2, 'Flat', 'Prague', 1, $3, $4)`, aptID, userID, tok, stamp)
	mustExecGuest(t, ctx, pool, `INSERT INTO reservation (id, apartment_id, uid, status, source, date_from, date_to, created_at, updated_at)
		VALUES ($1, $2, $3, 'active', 'manual', $4, $5, $6, $6)`, resID, aptID, fmt.Sprintf("stay-%d", resID), "2026-06-10", "2026-06-12", stamp)

	hostCookieVal, err := session.IssueSession(secret, userID, 1, session.IssueOptions{}, nowTime)
	if err != nil {
		t.Fatalf("IssueSession: %v", err)
	}

	mux := http.NewServeMux()
	RegisterStayClaim(mux, pool, getenv, now, wrap, nil)
	RegisterParty(mux, pool, getenv, now, wrap, nil)

	// Mint a valid CSRF token via an unclaimed GET (or mintGuestPageCSRF directly).
	csrfRec := httptest.NewRecorder()
	csrfReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/l/%s/%d?lang=en", tok, resID), nil)
	csrfTok, err := mintGuestPageCSRF(csrfRec, csrfReq, getenv, nowTime)
	if err != nil {
		t.Fatalf("mintGuestPageCSRF: %v", err)
	}
	csrfCookieVal := csrfCookie(csrfRec.Result().Cookies())
	if csrfCookieVal == "" {
		t.Fatal("missing ubyhost_csrf cookie")
	}

	postPath := fmt.Sprintf("/l/%s/%d/party?lang=en", tok, resID)
	body := url.Values{"_csrf": {csrfTok}, "party_size": {"2"}}
	req := httptest.NewRequest(http.MethodPost, postPath, strings.NewReader(body.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "ubyhost_csrf", Value: csrfCookieVal})
	req.AddCookie(&http.Cookie{Name: session.CookieName, Value: hostCookieVal})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303; body=%q", rec.Code, rec.Body.String())
	}
	loc := rec.Header().Get("Location")
	if strings.Contains(loc, "claim_error=bot") || strings.Contains(loc, "party_error=") {
		t.Fatalf("signed-in host party update failed: Location=%q", loc)
	}
	var declared int
	if err := pool.QueryRow(ctx, `SELECT declared_guests FROM reservation WHERE id = $1`, resID).Scan(&declared); err != nil {
		t.Fatalf("query reservation.declared_guests: %v", err)
	}
	if declared != 2 {
		t.Fatalf("declared_guests = %d, want 2", declared)
	}
}

func TestSafeReturnToPreservesClaimFragment(t *testing.T) {
	cases := []struct {
		name      string
		requested string
		token     string
		lang      string
		want      string
	}{
		{
			name:      "claim path with secret fragment",
			requested: "/l/tok/42/claim#c=AbCdEfGhIjKlMnOpQrStUvWx",
			token:     "tok",
			lang:      "en",
			want:      "/l/tok/42/claim#c=AbCdEfGhIjKlMnOpQrStUvWx",
		},
		{
			name:      "claim path with query and secret fragment",
			requested: "/l/tok/42/claim?lang=cs#c=AbCdEfGhIjKlMnOpQrStUvWx",
			token:     "tok",
			lang:      "en",
			want:      "/l/tok/42/claim?lang=cs#c=AbCdEfGhIjKlMnOpQrStUvWx",
		},
		{
			name:      "non-claim fragment dropped",
			requested: "/l/tok/42/claim#evil",
			token:     "tok",
			lang:      "en",
			want:      "/l/tok/42/claim",
		},
		{
			name:      "external redirect falls back without fragment",
			requested: "https://evil.test/#c=AbCdEfGhIjKlMnOpQrStUvWx",
			token:     "tok",
			lang:      "en",
			want:      "/l/tok?lang=en",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := safeReturnTo(tc.requested, tc.token, tc.lang); got != tc.want {
				t.Errorf("safeReturnTo(%q, %q, %q) = %q, want %q", tc.requested, tc.token, tc.lang, got, tc.want)
			}
		})
	}
}

func TestClaimErrorTextAllLanguages(t *testing.T) {
	codes := []string{"bad_email", "bad_party", "held", "already_claimed", "rate", "cooldown", "recipient_rate", "bot"}
	langs := []string{"cs", "de", "en", "es", "fr", "uk"}
	for _, lang := range langs {
		for _, code := range codes {
			got := claimErrorText(lang, code)
			rawKey := "claim_error_" + code
			if got == "" || got == rawKey {
				t.Errorf("claimErrorText(%q, %q) = %q, want translated message", lang, code, got)
			}
		}
	}
}
