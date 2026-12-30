package guest

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
)

func TestGuestLanguage(t *testing.T) {
	SetGuestLanguages("en,cs,de")
	defer SetGuestLanguages("en,cs")
	if got := GuestLanguage("de-AT"); got != "de" {
		t.Fatalf("de-AT = %q", got)
	}
	if got := GuestLanguage("sk"); got != "cs" {
		t.Fatalf("sk = %q", got)
	}
	if got := GuestLanguage("xx"); got != defaultLang {
		t.Fatalf("xx = %q", got)
	}
}

func TestAcceptLanguage(t *testing.T) {
	SetGuestLanguages("en,cs,de")
	defer SetGuestLanguages("en,cs")
	if got := AcceptLanguage("de;q=0.9, en;q=0.8"); got != "de" {
		t.Fatalf("header = %q", got)
	}
}

func TestGuestLinkAndLangQuery(t *testing.T) {
	if got := GuestLink("tok", 0, "/privacy"); got != "/l/tok/privacy" {
		t.Fatalf("link %q", got)
	}
	if got := GuestLink("tok", 7, ""); got != "/l/tok/7" {
		t.Fatalf("res %q", got)
	}
	if got := LangQuery("de", ""); got != "?lang=de" {
		t.Fatalf("q %q", got)
	}
}

func TestLooksLikeSlug(t *testing.T) {
	if !looksLikeSlug("byt-dole-abc234") {
		t.Fatal("valid slug")
	}
	if looksLikeSlug("plaintexttoken") {
		t.Fatal("token not slug")
	}
}

func TestLanguageRequest(t *testing.T) {
	SetGuestLanguages("en,cs,de,fr")
	defer SetGuestLanguages("en,cs")
	r := httptest.NewRequest(http.MethodGet, "/l/tok?lang=fr", nil)
	r.AddCookie(&http.Cookie{Name: LangCookie, Value: "de"})
	if got := Language(r); got != "fr" {
		t.Fatalf("query wins: %q", got)
	}
	r = httptest.NewRequest(http.MethodGet, "/l/tok", nil)
	r.Header.Set("Accept-Language", "es")
	SetGuestLanguages("en,cs,es")
	if got := Language(r); got != "es" {
		t.Fatalf("accept %q", got)
	}
}

func TestResolveKeyToken(t *testing.T) {
	pool := testPoolOptional(t)
	if pool == nil {
		return
	}
	ctx := context.Background()
	stamp := "2026-01-01T00:00:00Z"
	aptID := time.Now().UnixNano() % 9000000000
	if aptID < 1000000 {
		aptID += 1000000
	}
	userID := aptID
	tok := fmt.Sprintf("perm%dtok", aptID)
	mustExecGuest(t, ctx, pool, `INSERT INTO user_account (id, username, password_hash, role, active, created_at)
		VALUES ($1, $2, 'x', 'host', 1, $3) ON CONFLICT DO NOTHING`, userID, fmt.Sprintf("g%d@example.test", aptID), stamp)
	mustExecGuest(t, ctx, pool, `INSERT INTO apartment (id, owner_user_id, internal_name, city_en, active, permalink_token, permalink_pin, created_at)
		VALUES ($1, $2, 'Flat', 'Prague', 1, $3, '1234', $4)`, aptID, userID, tok, stamp)
	apt, link, moved, ok := ResolveKey(ctx, pool, tok)
	if !ok || apt == nil || link != tok || moved {
		t.Fatalf("resolve token ok=%v link=%q moved=%v", ok, link, moved)
	}
}

func TestOpenLinkSlugRedirect(t *testing.T) {
	pool := testPoolOptional(t)
	if pool == nil {
		return
	}
	ctx := context.Background()
	stamp := "2026-01-01T00:00:00Z"
	aptID := time.Now().UnixNano()%9000000000 + 1000000
	userID := aptID
	curSlug := fmt.Sprintf("flat-%06d-abc234", aptID%1000000)
	oldSlug := fmt.Sprintf("old-%06d-abc235", aptID%1000000)
	tok := fmt.Sprintf("perm%dtok", aptID)
	mustExecGuest(t, ctx, pool, `INSERT INTO user_account (id, username, password_hash, role, active, created_at)
		VALUES ($1, $2, 'x', 'host', 1, $3) ON CONFLICT DO NOTHING`, userID, fmt.Sprintf("g%d@example.test", aptID), stamp)
	mustExecGuest(t, ctx, pool, `INSERT INTO apartment (id, owner_user_id, internal_name, city_en, active, permalink_token, permalink_pin, created_at)
		VALUES ($1, $2, 'Flat', 'Prague', 1, $3, '1234', $4)`, aptID, userID, tok, stamp)
	mustExecGuest(t, ctx, pool, `INSERT INTO apartment_slug (slug, apartment_id, is_current, created_at)
		VALUES ($1, $2, 1, $3)`, curSlug, aptID, stamp)
	mustExecGuest(t, ctx, pool, `INSERT INTO apartment_slug (slug, apartment_id, is_current, created_at)
		VALUES ($1, $2, 0, $3)`, oldSlug, aptID, stamp)
	r := httptest.NewRequest(http.MethodGet, "/l/"+oldSlug, nil)
	_, link, early := OpenLink(r, pool, oldSlug, "en")
	if early == nil {
		t.Fatal("want 301")
	}
	rr := httptest.NewRecorder()
	early.ServeHTTP(rr, r)
	if rr.Code != http.StatusMovedPermanently {
		t.Fatalf("status %d", rr.Code)
	}
	loc := rr.Header().Get("Location")
	if !strings.Contains(loc, curSlug) {
		t.Fatalf("location %q link %q", loc, link)
	}
}

func TestWritePageBase(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/l/tok", nil)
	rr := httptest.NewRecorder()
	WritePage(rr, r, http.StatusOK, Page{Lang: "en", LangURLs: map[string]string{"en": "/l/tok?lang=en"}}, nil)
	body := rr.Body.String()
	if !strings.Contains(body, "Guest registration") {
		t.Fatal("missing title")
	}
	if !strings.Contains(body, "tracking cookies") {
		t.Fatal("missing privacy line")
	}
}

func testPoolOptional(t *testing.T) *pgxpool.Pool {
	t.Helper()
	return pgtestdb.Open(t)
}

func mustExecGuest(t *testing.T, ctx context.Context, pool *pgxpool.Pool, q string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(ctx, q, args...); err != nil {
		t.Fatalf("exec: %v", err)
	}
}

// TestBadLinkPageIsTheGuestPage pins guest.py _open_link's early answer: an
// unknown key renders guest/unavailable.html with no key, so the page carries
// neither "start again" nor the privacy link. It used to be WritePage, which
// printed the shell with no wording at all.
func TestBadLinkPageIsTheGuestPage(t *testing.T) {
	rec := httptest.NewRecorder()
	unavailableHandler("en", "bad_link", http.StatusNotFound).
		ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/l/deadbeef", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"This guest link is not valid", "may have been replaced", "Please ask your host"} {
		if !strings.Contains(body, want) {
			t.Fatalf("bad link page is missing %q:\n%s", want, body)
		}
	}
	for _, unwanted := range []string{"Start again", "How your data is handled"} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("bad link page shows %q, which needs a key:\n%s", unwanted, body)
		}
	}
}
