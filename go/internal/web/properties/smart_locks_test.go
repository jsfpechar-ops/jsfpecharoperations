package properties

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

func TestSmartLocksReturnTo(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/smart-locks/setup", nil)
	r.PostForm = map[string][]string{"return_to": {"/apartments/5"}}
	if got := smartLocksReturnTo(r, "/smart-locks"); got != "/apartments/5" {
		t.Fatalf("got %q", got)
	}
	r = httptest.NewRequest(http.MethodPost, "/smart-locks/setup", strings.NewReader(""))
	r.PostForm = map[string][]string{"return_to": {"https://evil.example/x"}}
	if got := smartLocksReturnTo(r, "/smart-locks"); got != "/smart-locks" {
		t.Fatalf("unsafe: %q", got)
	}
}

func TestSmartLocksSection(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/smart-locks/refresh", nil)
	r.PostForm = map[string][]string{"section": {"share"}}
	if smartLocksSection(r, true) != "share" {
		t.Fatal("share")
	}
	if smartLocksSection(httptest.NewRequest(http.MethodPost, "/smart-locks/refresh", nil), true) != "list" {
		t.Fatal("default list")
	}
	if smartLocksSection(httptest.NewRequest(http.MethodPost, "/smart-locks/refresh", nil), false) != "share" {
		t.Fatal("default share")
	}
}

func TestSmartLocksRemove(t *testing.T) {
	pool := testPool(t)
	seedHosts(t, pool)
	mustExec(t, pool, `INSERT INTO apartment (id, owner_user_id, internal_name, lock_provider, lock_id, active, created_at) VALUES
		(130201, 130001, 'Flat A', 'ttlock', '999', 1, $1),
		(130202, 130002, 'Flat B', 'ttlock', '888', 1, $1)`, stamp0)
	mustExec(t, pool, `INSERT INTO lock_account (id, owner_user_id, provider, username, status, created_at, updated_at)
		VALUES (130601, 130001, 'ttlock', 'u_130001', 'ok', $1, $1)`, stamp0)

	var deletedUser string
	ttlockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.URL.Path == "/v3/user/delete" {
			deletedUser = r.PostForm.Get("username")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"errcode":0}`))
	}))
	defer ttlockSrv.Close()

	getenv := func(k string) string {
		switch k {
		case "UBYHOST_DOOR_CODES":
			return "1"
		case "UBYHOST_TTLOCK_CLIENT_ID":
			return "cid"
		case "UBYHOST_TTLOCK_CLIENT_SECRET":
			return "csecret"
		case "UBYHOST_TTLOCK_API_BASE":
			return ttlockSrv.URL
		default:
			return testEnv(k)
		}
	}
	mux := http.NewServeMux()
	RegisterSmartLocks(mux, noWrap, pool, getenv, testClock)

	rec := post(t, mux, "/smart-locks/remove", 130001, 0, "en", nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303 (body=%q)", rec.Code, rec.Body.String())
	}
	loc := rec.Header().Get("Location")
	if !strings.Contains(loc, "msg=") || !strings.HasSuffix(loc, "#smart-locks-how") {
		t.Errorf("Location = %q", loc)
	}
	if deletedUser != "u_130001" {
		t.Errorf("TTLock delete called with %q, want u_130001", deletedUser)
	}
	if n := oneInt(t, pool, `SELECT COUNT(*) FROM apartment WHERE id = 130201 AND lock_provider IS NULL`); n != 1 {
		t.Error("owner apartment lock_provider was not cleared")
	}
	if n := oneInt(t, pool, `SELECT COUNT(*) FROM apartment WHERE id = 130202 AND lock_provider = 'ttlock'`); n != 1 {
		t.Error("another owner's apartment lock_provider was modified")
	}
	if n := oneInt(t, pool, `SELECT COUNT(*) FROM lock_account WHERE id = 130601`); n != 0 {
		t.Error("lock_account row was not deleted")
	}
	if n := oneInt(t, pool, `SELECT COUNT(*) FROM audit WHERE owner_user_id = 130001 AND action = 'smart_locks_removed'`); n != 1 {
		t.Error("smart_locks_removed audit entry missing")
	}
}

func makeMultipartReq(t *testing.T, path string, headerCSRF bool, fieldVal string) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if !headerCSRF {
		_ = mw.WriteField("_csrf", csrfToken(t, csrfCookie))
	}
	_ = mw.WriteField("return_to", fieldVal)
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.AddCookie(&http.Cookie{Name: "ubyhost_csrf", Value: csrfCookie})
	req.AddCookie(&http.Cookie{Name: "ubyhost_lang", Value: "en"})
	if headerCSRF {
		req.Header.Set("X-CSRF-Token", csrfToken(t, csrfCookie))
	}
	return req
}

func TestParsePostFormOversizedReturns413(t *testing.T) {
	t.Run("oversized multipart with X-CSRF-Token header", func(t *testing.T) {
		req := makeMultipartReq(t, "/smart-locks/refresh", true, strings.Repeat("a", postMaxMultipartBytes+1024))
		rec := httptest.NewRecorder()
		if !hostweb.CSRF(rec, req, testEnv, testNow) {
			t.Fatalf("expected CSRF header check to succeed, got %d", rec.Code)
		}
		if parsePostForm(rec, req) {
			t.Fatal("expected parsePostForm to reject oversized multipart body")
		}
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", rec.Code)
		}
	})

	t.Run("oversized urlencoded with X-CSRF-Token header", func(t *testing.T) {
		body := "return_to=" + strings.Repeat("b", postMaxFormBytes+1024)
		req := httptest.NewRequest(http.MethodPost, "/sync", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-CSRF-Token", csrfToken(t, csrfCookie))
		req.AddCookie(&http.Cookie{Name: "ubyhost_csrf", Value: csrfCookie})
		rec := httptest.NewRecorder()
		if !hostweb.CSRF(rec, req, testEnv, testNow) {
			t.Fatalf("expected CSRF header check to succeed, got %d", rec.Code)
		}
		if parsePostForm(rec, req) {
			t.Fatal("expected parsePostForm to reject oversized urlencoded body")
		}
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", rec.Code)
		}
	})

	t.Run("valid small multipart with X-CSRF-Token header", func(t *testing.T) {
		req := makeMultipartReq(t, "/entities", true, "/entities")
		rec := httptest.NewRecorder()
		if !hostweb.CSRF(rec, req, testEnv, testNow) {
			t.Fatalf("expected CSRF header check to succeed, got %d", rec.Code)
		}
		if !parsePostForm(rec, req) {
			t.Fatalf("expected parsePostForm to accept small multipart body, got %d", rec.Code)
		}
		if got := formStr(req, "return_to"); got != "/entities" {
			t.Fatalf("return_to = %q, want /entities", got)
		}
	})

	t.Run("valid small multipart with form _csrf preserves parsed form", func(t *testing.T) {
		req := makeMultipartReq(t, "/entities", false, "/apartments")
		rec := httptest.NewRecorder()
		if !hostweb.CSRF(rec, req, testEnv, testNow) {
			t.Fatalf("expected CSRF form check to succeed, got %d", rec.Code)
		}
		if !parsePostForm(rec, req) {
			t.Fatalf("expected parsePostForm to succeed, got %d", rec.Code)
		}
		if got := formStr(req, "return_to"); got != "/apartments" {
			t.Fatalf("return_to = %q, want /apartments", got)
		}
	})
}

func TestPropertiesOversizedMultipartHeaderCSRF(t *testing.T) {
	pool := testPool(t)
	seedHosts(t, pool)
	mustExec(t, pool, `INSERT INTO apartment (id, owner_user_id, internal_name, active, created_at) VALUES (130201, 130001, 'Flat A', 1, $1)`, stamp0)

	mux := http.NewServeMux()
	Register(mux, noWrap, pool, testEnv, testClock)
	RegisterEntities(mux, noWrap, pool, testEnv, testClock)
	RegisterSync(mux, noWrap, pool, testEnv, testClock, nil)
	RegisterSmartLocks(mux, noWrap, pool, testEnv, testClock)

	tok := session.Sign(testSecret, map[string]any{"uid": int64(130001), "sv": int64(1), "iat": testNow.Unix()}, testNow)
	for _, path := range []string{"/apartments/130201/archive", "/entities", "/sync", "/smart-locks/refresh"} {
		req := makeMultipartReq(t, path, true, strings.Repeat("x", postMaxMultipartBytes+1024))
		req.AddCookie(&http.Cookie{Name: session.CookieName, Value: tok})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("POST %s: status = %d, want 413", path, rec.Code)
		}
	}
}
