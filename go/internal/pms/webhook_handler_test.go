package pms

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

const testTimestamp = "1800000000"

var handlerTestNow = time.Unix(1_800_000_000, 0)

func signFor(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(testTimestamp + "."))
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}

func testVerify(secret, ts, sig string, body []byte, _ time.Time) bool {
	return ts == testTimestamp && sig != "" && hmac.Equal([]byte(sig), []byte(signFor(secret, body)))
}

func testParse(body []byte) (WebhookEvent, error) {
	var raw struct {
		Event      string `json:"event"`
		UserID     string `json:"user_id"`
		PropertyID string `json:"property_id"`
	}
	err := json.Unmarshal(body, &raw)
	return WebhookEvent{Event: raw.Event, UserID: raw.UserID, PropertyID: raw.PropertyID}, err
}

func TestWebhookHandler(t *testing.T) {
	const secret = "test-secret"
	booking := []byte(`{"event":"booking_new","property_id":"p1"}`)
	ownEcho := []byte(`{"event":"ari","user_id":"own","property_id":"p1"}`)
	otherEcho := []byte(`{"event":"ari","user_id":"other","property_id":"p1"}`)
	big := bytes.Repeat([]byte("a"), webhookMaxBody+1)
	cases := []struct {
		name    string
		enabled bool
		method  string
		body    []byte
		sig     string
		code    int
		enq     int
	}{
		{"disabled", false, http.MethodPost, booking, signFor(secret, booking), 404, 0},
		{"bad signature", true, http.MethodPost, booking, "deadbeef", 401, 0},
		{"valid booking", true, http.MethodPost, booking, signFor(secret, booking), 200, 1},
		{"own ari echo ignored", true, http.MethodPost, ownEcho, signFor(secret, ownEcho), 200, 0},
		{"other ari echo accepted", true, http.MethodPost, otherEcho, signFor(secret, otherEcho), 200, 1},
		{"get not allowed", true, http.MethodGet, booking, signFor(secret, booking), 405, 0},
		{"oversized body", true, http.MethodPost, big, signFor(secret, big), 413, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []WebhookEvent
			h := &WebhookHandler{Secret: secret, OwnUserID: "own", SignatureHeader: ChannexSignatureHeader,
				TimestampHeader: ChannexTimestampHeader, Now: func() time.Time { return handlerTestNow },
				Enabled: func() bool { return tc.enabled }, Verify: testVerify, Parse: testParse,
				Enqueue: func(_ context.Context, ev WebhookEvent) error { got = append(got, ev); return nil }}
			req := httptest.NewRequest(tc.method, "/webhooks/channex", bytes.NewReader(tc.body))
			req.Header.Set(ChannexSignatureHeader, tc.sig)
			req.Header.Set(ChannexTimestampHeader, testTimestamp)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.code || len(got) != tc.enq {
				t.Fatalf("code %d enqueued %d, want %d and %d", rec.Code, len(got), tc.code, tc.enq)
			}
		})
	}
}
