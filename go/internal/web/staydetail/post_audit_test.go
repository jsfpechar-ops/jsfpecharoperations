package staydetail

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
)

const auditTestSecret = "staydetail-audit-test-secret-32!!"

func auditGetenv(k string) string {
	if k == "UBYHOST_SECRET_KEY" {
		return auditTestSecret
	}
	return ""
}

func auditCSRFToken(t *testing.T, at time.Time, nonce string) string {
	t.Helper()
	sum := sha256.Sum256([]byte(nonce))
	token, err := secure.NewTimedSerializer(auditTestSecret, "ubyhost-csrf").Dumps(
		map[string]any{"nonce": hex.EncodeToString(sum[:])}, at)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func auditMultipartBody(t *testing.T, fields map[string]string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf, mw.FormDataContentType()
}

func TestParseBoundedFormMultipartAndMaxBytes(t *testing.T) {
	buf, ct := auditMultipartBody(t, map[string]string{
		"guest_email": "guest@example.test",
		"host_note":   "late arrival",
	})
	req := httptest.NewRequest(http.MethodPost, "/reservations/1", buf)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	if !parseBoundedForm(rec, req, staySaveMaxBytes) {
		t.Fatalf("parseBoundedForm(multipart) returned false, status=%d", rec.Code)
	}
	if got := saveFormStr(req, "host_note"); got != "late arrival" {
		t.Fatalf("host_note = %q, want late arrival", got)
	}

	reqPre := httptest.NewRequest(http.MethodPost, "/reservations/1", strings.NewReader("host_note=KeepMe"))
	reqPre.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := reqPre.ParseForm(); err != nil {
		t.Fatal(err)
	}
	recPre := httptest.NewRecorder()
	if !parseBoundedForm(recPre, reqPre, 8) {
		t.Fatal("pre-parsed form should succeed without re-reading body")
	}
	if got := saveFormStr(reqPre, "host_note"); got != "KeepMe" {
		t.Fatalf("host_note = %q, want KeepMe", got)
	}
}

func TestUpdateHandlerOversizedPostWithCSRFHeaderReturns413(t *testing.T) {
	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	mux := http.NewServeMux()
	mux.Handle("POST /reservations/{reservation_id}", UpdateHandler(nil, auditGetenv, func() time.Time { return now }))

	nonce := "nonce-oversized-staydetail"
	token := auditCSRFToken(t, now, nonce)

	for _, tc := range []struct {
		name      string
		multipart bool
	}{
		{"urlencoded", false},
		{"multipart", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var req *http.Request
			if tc.multipart {
				buf, ct := auditMultipartBody(t, map[string]string{
					"host_note": strings.Repeat("x", staySaveMaxBytes+2048),
				})
				req = httptest.NewRequest(http.MethodPost, "/reservations/1", buf)
				req.Header.Set("Content-Type", ct)
			} else {
				req = httptest.NewRequest(http.MethodPost, "/reservations/1",
					strings.NewReader("host_note="+strings.Repeat("x", staySaveMaxBytes+2048)))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			}
			req.Header.Set("X-CSRF-Token", token)
			req.AddCookie(&http.Cookie{Name: "ubyhost_csrf", Value: nonce})
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("%s: status = %d, want 413 (body=%q)", tc.name, rec.Code, rec.Body.String())
			}
		})
	}
}
