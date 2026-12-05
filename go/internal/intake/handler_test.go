package intake

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testIntakeSecret = "test-intake-secret-value"

func testIntakeDeps(secret string) HandlerDeps {
	return HandlerDeps{
		Getenv: func(k string) string {
			if k == "UBYHOST_INTAKE_SECRET" {
				return secret
			}
			return ""
		},
		Now: func() time.Time { return time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC) },
	}
}

func signBody(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func postIntake(t *testing.T, h http.HandlerFunc, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/intake/booking-email", strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func decodeErr(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %q", rec.Body.String())
	}
	s, _ := out["error"].(string)
	return s
}

func TestBookingEmailHandlerDormantWhenSecretUnset(t *testing.T) {
	h := BookingEmailHandler(testIntakeDeps(""))
	body := `{"owner_user_id":1,"subject":"Booking","body":"check-in 2026-12-20"}`
	rec := postIntake(t, h, body, map[string]string{"X-UbyHost-Intake-Secret": "anything"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestBookingEmailHandlerDormantWhenSecretWhitespace(t *testing.T) {
	h := BookingEmailHandler(testIntakeDeps("   "))
	rec := postIntake(t, h, `{}`, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestBookingEmailHandlerUnauthorized(t *testing.T) {
	h := BookingEmailHandler(testIntakeDeps(testIntakeSecret))
	body := `{"owner_user_id":1,"subject":"Booking","body":"check-in 2026-12-20"}`
	cases := map[string]map[string]string{
		"missing auth":    nil,
		"wrong secret":    {"X-UbyHost-Intake-Secret": "wrong"},
		"wrong signature": {"X-UbyHost-Intake-Signature": signBody("other-secret", []byte(body))},
	}
	for name, headers := range cases {
		t.Run(name, func(t *testing.T) {
			rec := postIntake(t, h, body, headers)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", rec.Code)
			}
			if got := decodeErr(t, rec); got != "unauthorized" {
				t.Fatalf("error = %q, want unauthorized", got)
			}
		})
	}
}

func TestVerifyAuth(t *testing.T) {
	body := []byte(`{"subject":"x"}`)
	good := signBody(testIntakeSecret, body)
	cases := []struct {
		name   string
		sig    string
		secret string
		want   bool
	}{
		{"valid hmac", good, "", true},
		{"hmac over other body", signBody(testIntakeSecret, []byte("other")), "", false},
		{"hmac wrong key", signBody("other", body), "", false},
		{"valid shared secret", "", testIntakeSecret, true},
		{"wrong shared secret", "", "nope", false},
		{"no headers", "", "", false},
		{"sig without prefix", strings.TrimPrefix(good, "sha256="), "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := VerifyAuth(testIntakeSecret, body, c.sig, c.secret); got != c.want {
				t.Fatalf("VerifyAuth = %v, want %v", got, c.want)
			}
		})
	}
}

func TestBookingEmailHandlerValidHMACPassesAuth(t *testing.T) {
	h := BookingEmailHandler(testIntakeDeps(testIntakeSecret))
	body := `{not json`
	rec := postIntake(t, h, body, map[string]string{
		"X-UbyHost-Intake-Signature": signBody(testIntakeSecret, []byte(body)),
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 after auth passes", rec.Code)
	}
	if got := decodeErr(t, rec); got != "invalid_request" {
		t.Fatalf("error = %q, want invalid_request", got)
	}
}

func TestBookingEmailHandlerBadJSON(t *testing.T) {
	h := BookingEmailHandler(testIntakeDeps(testIntakeSecret))
	cases := map[string]string{
		"malformed json": `{"owner_user_id":`,
		"missing owner":  `{"subject":"Booking","body":"2026-12-20"}`,
		"empty content":  `{"owner_user_id":1,"subject":" ","body":""}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			rec := postIntake(t, h, body, map[string]string{"X-UbyHost-Intake-Secret": testIntakeSecret})
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", rec.Code)
			}
			if got := decodeErr(t, rec); got != "invalid_request" {
				t.Fatalf("error = %q, want invalid_request", got)
			}
		})
	}
}

func TestBookingEmailHandlerUnparseableBooking(t *testing.T) {
	h := BookingEmailHandler(testIntakeDeps(testIntakeSecret))
	body := `{"owner_user_id":1,"subject":"Thanks for your message","body":"Looking forward to meeting you soon."}`
	rec := postIntake(t, h, body, map[string]string{"X-UbyHost-Intake-Secret": testIntakeSecret})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", rec.Code)
	}
	if got := decodeErr(t, rec); got != "unparseable_booking" {
		t.Fatalf("error = %q, want unparseable_booking", got)
	}
	if !strings.Contains(rec.Body.String(), "missing_fields") {
		t.Fatalf("response lacks missing_fields: %s", rec.Body.String())
	}
}
