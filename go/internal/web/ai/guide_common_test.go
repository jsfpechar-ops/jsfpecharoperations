package ai

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

func TestGuideParseID(t *testing.T) {
	cases := []struct {
		in   string
		want int64
		ok   bool
	}{
		{"12", 12, true}, {" 7 ", 7, true}, {"+3", 3, true}, {"1_000", 1000, true}, {"5.0", 5, true},
		{"abc", 0, false}, {"", 0, false}, {"1.5", 0, false}, {"1__0", 0, false},
		{"99999999999999999999", 0, true}, // past int64: a valid int that matches no row
	}
	for _, c := range cases {
		got, ok := guideParseID(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("guideParseID(%q) = %d, %v; want %d, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestGuideStamp(t *testing.T) {
	if got := guideStamp(guideTestNow); got != "2026-11-13T10:00:00+00:00" {
		t.Errorf("guideStamp = %q", got)
	}
}

// The routes of every guide brief together: no pattern twice, and building the
// list never touches the pool.
func TestGuideRoutesUniqueAndPoolFree(t *testing.T) {
	routes := GuideRoutes(nil, os.Getenv, os.LookupEnv, guideTestClock)
	seen := map[string]bool{}
	for _, r := range routes {
		if seen[r.Pattern] {
			t.Errorf("pattern registered twice: %s", r.Pattern)
		}
		seen[r.Pattern] = true
	}
	mux := http.NewServeMux()
	for _, r := range routes {
		mux.Handle(r.Pattern, r.Handler) // panics on a conflicting pattern
	}
}

var guideStaticKey = regexp.MustCompile(`\(?\bt "([a-z0-9_.]+)"`)

// Every literal t "key" of the guide templates has text in the guide or the
// layout catalog, in English and Czech (a key built at run time is checked by
// the key lists in guide/i18n_keys.txt).
func TestGuideTemplatesUseKnownKeys(t *testing.T) {
	entries, err := guideTemplateFiles.ReadDir("guide/templates")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		raw, err := guideTemplateFiles.ReadFile("guide/templates/" + e.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range guideStaticKey.FindAllStringSubmatch(string(raw), -1) {
			key := m[1]
			if !strings.Contains(key, ".") {
				continue
			}
			for _, lang := range []string{"en", "cs"} {
				_, inGuide := guideCatalog[lang][key]
				_, inLayout := layout.Strings[lang][key]
				if !inGuide && !inLayout {
					t.Errorf("%s: key %q has no %s text", e.Name(), key, lang)
				}
			}
		}
	}
}

// Every key of guide/i18n_keys.txt that is not a prefix line is in the catalog.
func TestGuideCatalogHasEveryKey(t *testing.T) {
	raw, err := os.ReadFile("guide/i18n_keys.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasSuffix(line, ".*") {
			continue
		}
		for _, lang := range []string{"en", "cs"} {
			if _, ok := guideCatalog[lang][line]; !ok {
				t.Errorf("key %q has no %s text", line, lang)
			}
		}
	}
	for _, prefix := range []string{"guest_guide.kind.checkin.title", "guest_guide.topic.arrival", "flash.guest_guide.saved", "flash.error.guide_too_long", "leon_page.title"} {
		if _, ok := guideCatalog["en"][prefix]; !ok {
			t.Errorf("wildcard key %q missing", prefix)
		}
	}
}

func makeGuideMultipartReq(t *testing.T, path string, headerCSRF bool, payload []byte) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if !headerCSRF {
		_ = mw.WriteField("_csrf", guideTestCSRF(t))
	}
	fw, err := mw.CreateFormFile("photo", "pic.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(payload); err != nil {
		t.Fatal(err)
	}
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.AddCookie(&http.Cookie{Name: "ubyhost_csrf", Value: guideTestCSRFCookie})
	req.AddCookie(&http.Cookie{Name: "ubyhost_lang", Value: "en"})
	if headerCSRF {
		req.Header.Set("X-CSRF-Token", guideTestCSRF(t))
	}
	return req
}

func TestGuideParsePostFormOversizedReturns413(t *testing.T) {
	getenv := guideTestEnv(nil)

	t.Run("oversized multipart with X-CSRF-Token header", func(t *testing.T) {
		req := makeGuideMultipartReq(t, "/apartments/1/guide/2/photos", true, make([]byte, guideMaxMultipartBytes+1024))
		rec := httptest.NewRecorder()
		if !hostweb.CSRF(rec, req, getenv, guideTestNow) {
			t.Fatalf("expected CSRF header check to succeed, got %d", rec.Code)
		}
		if guideParsePostForm(rec, req) {
			t.Fatal("expected guideParsePostForm to reject oversized multipart body")
		}
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", rec.Code)
		}
	})

	t.Run("oversized urlencoded with X-CSRF-Token header", func(t *testing.T) {
		body := "title=" + strings.Repeat("b", guideMaxFormBytes+1024)
		req := httptest.NewRequest(http.MethodPost, "/apartments/1/guide/2", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-CSRF-Token", guideTestCSRF(t))
		req.AddCookie(&http.Cookie{Name: "ubyhost_csrf", Value: guideTestCSRFCookie})
		rec := httptest.NewRecorder()
		if !hostweb.CSRF(rec, req, getenv, guideTestNow) {
			t.Fatalf("expected CSRF header check to succeed, got %d", rec.Code)
		}
		if guideParsePostForm(rec, req) {
			t.Fatal("expected guideParsePostForm to reject oversized urlencoded body")
		}
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", rec.Code)
		}
	})

	t.Run("photo slightly over 10 MiB still passes body cap for flash validation", func(t *testing.T) {
		req := makeGuideMultipartReq(t, "/apartments/1/guide/2/photos", true, make([]byte, guidePhotoMaxUpload+1024))
		rec := httptest.NewRecorder()
		if !hostweb.CSRF(rec, req, getenv, guideTestNow) {
			t.Fatalf("expected CSRF header check to succeed, got %d", rec.Code)
		}
		if !guideParsePostForm(rec, req) {
			t.Fatalf("expected 10 MiB + 1 KiB photo to fit within 16 MiB cap, got %d", rec.Code)
		}
		if req.MultipartForm == nil || len(req.MultipartForm.File["photo"]) != 1 {
			t.Fatal("expected photo file part to be parsed")
		}
	})
}

func TestGuideOversizedMultipartHeaderCSRF(t *testing.T) {
	w := newGuideCardWorld(t)
	req := makeGuideMultipartReq(t, w.path("/", itoa64(w.checkin), "/photos"), true, make([]byte, guideMaxMultipartBytes+1024))
	tok := session.Sign(guideTestSecret, map[string]any{"uid": w.host, "sv": int64(1), "iat": guideTestNow.Unix()}, guideTestNow)
	req.AddCookie(&http.Cookie{Name: session.CookieName, Value: tok})
	rec := httptest.NewRecorder()
	w.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
}
