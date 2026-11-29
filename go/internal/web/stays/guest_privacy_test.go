package stays

import (
	"context"
	"encoding/json"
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

func TestGuestPrivacyGoldenHTTP(t *testing.T) {
	g := loadGuestPrivacyGolden(t)
	if len(g.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range g.Cases {
		switch c.Method {
		case http.MethodPost:
			if c.Status != http.StatusSeeOther && c.Status != http.StatusOK {
				t.Errorf("%s: status %d", c.Name, c.Status)
			}
			if c.Status == http.StatusSeeOther && c.Location != "" && !strings.HasPrefix(c.Location, "/") {
				t.Errorf("%s: location %q", c.Name, c.Location)
			}
		case http.MethodGet:
			if c.Status != http.StatusOK && c.Status != http.StatusNotFound && c.Status != http.StatusSeeOther && c.Status != http.StatusForbidden {
				t.Errorf("%s: status %d", c.Name, c.Status)
			}
		}
	}
}

func TestPassportFilenameUnit(t *testing.T) {
	if passportDownloadFilename(9, "image/jpeg") != "passport-9.jpg" {
		t.Fatal("filename")
	}
}

func loadGuestPrivacyGolden(t *testing.T) guestEditGolden {
	t.Helper()
	raw, err := os.ReadFile("testdata/guest_privacy_golden.json")
	if err != nil {
		t.Fatalf("golden: %v", err)
	}
	var g guestEditGolden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestGuestPrivacySignedOutRedirects(t *testing.T) {
	g := loadGuestPrivacyGolden(t)
	for _, c := range g.Cases {
		if c.User != 0 {
			continue
		}
		if c.Status != http.StatusSeeOther || c.Location != "/login" {
			t.Fatalf("%s: signed-out want 303 /login, got %d %q", c.Name, c.Status, c.Location)
		}
	}
}

func TestGuestPrivacyKeepsSignature(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	sig := validGuestSignature()
	if got := keptGuestSignature(sig, ""); got != sig {
		t.Fatalf("kept %q", got)
	}
	if keptGuestSignature("not-a-data-url", "data:image/png;base64,OLD") != "data:image/png;base64,OLD" {
		t.Fatal("fallback stored")
	}
	_ = now
}

func TestImpersonationAuditReasonAndPayloadHelpers(t *testing.T) {
	if got := impersonationAuditReason(""); got != "support" {
		t.Fatalf("empty = %q, want support", got)
	}
	if got := impersonationAuditReason("   \t\n  "); got != "support" {
		t.Fatalf("blank = %q, want support", got)
	}
	if got := impersonationAuditReason("abcd"); got != "support" {
		t.Fatalf("short = %q, want support", got)
	}
	if got := impersonationAuditReason(strings.Repeat("a", 301)); got != "support" {
		t.Fatalf("too long = %q, want support", got)
	}
	if got := impersonationAuditReason("  check\npassport\tnumber  "); got != "check passport number" {
		t.Fatalf("normalized = %q, want %q", got, "check passport number")
	}

	p := map[string]any{
		"iat": int64(1700000100),
		"ast": float64(1700000500),
		"num": json.Number("1700000900"),
		"rm":  int64(1),
	}
	if got := payloadInt64Ptr(p, "iat"); got == nil || *got != 1700000100 {
		t.Fatalf("iat = %v, want 1700000100", got)
	}
	if got := payloadInt64Ptr(p, "ast"); got == nil || *got != 1700000500 {
		t.Fatalf("ast = %v, want 1700000500", got)
	}
	if got := payloadInt64Ptr(p, "num"); got == nil || *got != 1700000900 {
		t.Fatalf("num = %v, want 1700000900", got)
	}
	if !payloadBool(p, "rm") {
		t.Fatal("rm=int64(1) should be true")
	}
	if payloadBool(map[string]any{"rm": int64(0)}, "rm") {
		t.Fatal("rm=int64(0) should be false")
	}
	if !payloadBool(map[string]any{"rm": true}, "rm") {
		t.Fatal("rm=true should be true")
	}
	if payloadBool(map[string]any{}, "rm") {
		t.Fatal("missing rm should be false")
	}
}

func TestGuestRevealIdentitySetsCookieAndPreservesSession(t *testing.T) {
	pool := dbPool(t)
	ctx := context.Background()
	now := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
	stamp := isoStamp(now)

	var adminID, hostID, aptID, resID, guestID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at)
		VALUES ('reveal-admin', 'x', 'admin', 1, 1, $1) RETURNING id`, stamp).Scan(&adminID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at)
		VALUES ('reveal-host', 'x', 'host', 1, 1, $1) RETURNING id`, stamp).Scan(&hostID); err != nil {
		t.Fatal(err)
	}
	seedLegalAcceptance(t, pool, adminID, now)
	seedLegalAcceptance(t, pool, hostID, now)
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, uby_name, permalink_token, active, created_at)
		VALUES ($1, 'Reveal Flat', 'Reveal Flat', 'revealflat', 1, $2) RETURNING id`, hostID, stamp).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, uid, status, source, date_from, date_to, created_at, updated_at)
		VALUES ($1, 'uid-reveal', 'active', 'manual', '2026-07-10', '2026-07-12', $2, $2) RETURNING id`, aptID, stamp).Scan(&resID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO guest (reservation_id, first_name, surname, nationality, submit_state, created_at, updated_at)
		VALUES ($1, 'Eva', 'Guest', 'DEU', 'pending', $2, $2) RETURNING id`, resID, stamp).Scan(&guestID); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	RegisterGuestPrivacy(mux, pool, createGetenv, func() time.Time { return now },
		func(_ string, h http.HandlerFunc) http.Handler { return h })

	iat := now.Add(-30 * time.Minute).Unix()
	ast := now.Add(-5 * time.Minute).Unix()

	for _, tc := range []struct {
		name         string
		remember     bool
		reasonInput  string
		wantReason   string
		wantMaxAge   int
		wantRemember bool
	}{
		{"short_reason_non_remember", false, "hi", "support", session.SessionMaxAge, false},
		{"valid_reason_remember", true, "  verify\tpassport  ", "verify passport", session.SessionRememberMaxAge, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inTok, err := session.IssueSession(createTestSecret, adminID, 1, session.IssueOptions{
				Workspace:              hostID,
				Remember:               tc.remember,
				IssuedAt:               &iat,
				ImpersonationStartedAt: &ast,
			}, now)
			if err != nil {
				t.Fatal(err)
			}
			nonce := "nonce-reveal-" + tc.name
			csrfTok := makeCSRFToken(t, now, nonce)
			form := url.Values{"reason": {tc.reasonInput}}
			req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/guests/%d/reveal-identity", guestID), strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("X-CSRF-Token", csrfTok)
			req.AddCookie(&http.Cookie{Name: "ubyhost_csrf", Value: nonce})
			req.AddCookie(&http.Cookie{Name: session.CookieName, Value: inTok})
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			if rec.Code != http.StatusSeeOther {
				t.Fatalf("status = %d, want 303 (body=%q)", rec.Code, rec.Body.String())
			}
			var sessionCookie *http.Cookie
			for _, ck := range rec.Result().Cookies() {
				if ck.Name == session.CookieName {
					sessionCookie = ck
				}
			}
			if sessionCookie == nil {
				t.Fatalf("missing Set-Cookie %s on 303 response", session.CookieName)
			}
			if sessionCookie.MaxAge != tc.wantMaxAge {
				t.Fatalf("MaxAge = %d, want %d", sessionCookie.MaxAge, tc.wantMaxAge)
			}
			payload, ok := session.ReadPayload(createTestSecret, sessionCookie.Value, now)
			if !ok {
				t.Fatal("returned session cookie failed ReadPayload")
			}
			if got := payloadInt64Ptr(payload, "iat"); got == nil || *got != iat {
				t.Fatalf("iat = %v, want %d", got, iat)
			}
			if got := payloadInt64Ptr(payload, "ast"); got == nil || *got != ast {
				t.Fatalf("ast = %v, want %d", got, ast)
			}
			if got := payloadBool(payload, "rm"); got != tc.wantRemember {
				t.Fatalf("rm = %v, want %v", got, tc.wantRemember)
			}
			rv, _ := payload["rv"].([]any)
			foundID := false
			for _, v := range rv {
				if id, ok := v.(int64); ok && id == guestID {
					foundID = true
				}
			}
			if !foundID {
				t.Fatalf("rv = %#v, want guestID %d", payload["rv"], guestID)
			}
			var auditDetail string
			if err := pool.QueryRow(ctx, `SELECT detail FROM audit WHERE action = 'guest_identity_revealed' ORDER BY id DESC LIMIT 1`).Scan(&auditDetail); err != nil {
				t.Fatal(err)
			}
			wantDetail := fmt.Sprintf("guest_id=%d reason=%s", guestID, tc.wantReason)
			if auditDetail != wantDetail {
				t.Fatalf("audit detail = %q, want %q", auditDetail, wantDetail)
			}
		})
	}
}
