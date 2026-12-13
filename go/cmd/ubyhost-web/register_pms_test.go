package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

const pmsTestBody = `{"event":"booking_new","property_id":"p1"}`

func pmsTestMux() *http.ServeMux {
	mux := http.NewServeMux()
	registerPMSRoutes(mux, &metrics{counts: map[key]int64{}}, nil)
	return mux
}

func pmsTestPost(sig string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/webhooks/channex", strings.NewReader(pmsTestBody))
	req.Header.Set("x-hmac-timestamp", strconv.FormatInt(time.Now().Unix(), 10))
	req.Header.Set("x-hmac-signature-256", sig)
	return req
}

func TestPMSWorkerOffWhenDisabled(t *testing.T) {
	t.Setenv("UBYHOST_PMS_ENABLED", "0")
	t.Setenv("CHANNEX_API_KEY", "synthetic-api-key")
	fn, err := pmsWorkerTask(nil)
	if fn != nil || err != nil {
		t.Fatalf("worker on with UBYHOST_PMS_ENABLED off: fn=%v err=%v", fn != nil, err)
	}
}

func TestPMSWorkerOffWithoutAPIKey(t *testing.T) {
	t.Setenv("UBYHOST_PMS_ENABLED", "1")
	t.Setenv("UBYHOST_ULTRA_ENABLED", "1")
	t.Setenv("CHANNEX_API_KEY", "")
	fn, err := pmsWorkerTask(nil)
	if fn != nil || err != nil {
		t.Fatalf("worker on without CHANNEX_API_KEY: fn=%v err=%v", fn != nil, err)
	}
}

func TestChannexRouteIs404WhenDisabled(t *testing.T) {
	t.Setenv("UBYHOST_PMS_ENABLED", "0")
	t.Setenv("CHANNEX_WEBHOOK_SECRET", "synthetic-secret")
	rec := httptest.NewRecorder()
	pmsTestMux().ServeHTTP(rec, pmsTestPost("deadbeef"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404 when UBYHOST_PMS_ENABLED is off", rec.Code)
	}
}

func TestChannexRouteRejectsInvalidHMACWith401(t *testing.T) {
	t.Setenv("UBYHOST_PMS_ENABLED", "1")
	t.Setenv("UBYHOST_ULTRA_ENABLED", "1")
	t.Setenv("CHANNEX_WEBHOOK_SECRET", "synthetic-secret")
	rec := httptest.NewRecorder()
	pmsTestMux().ServeHTTP(rec, pmsTestPost(strings.Repeat("0", 64)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401 for an invalid HMAC", rec.Code)
	}
}

func TestChannexRouteAcceptsValidHMACAndNudgesWorker(t *testing.T) {
	const secret = "synthetic-secret"
	t.Setenv("UBYHOST_PMS_ENABLED", "1")
	t.Setenv("UBYHOST_ULTRA_ENABLED", "1")
	t.Setenv("CHANNEX_WEBHOOK_SECRET", secret)
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "."))
	mac.Write([]byte(pmsTestBody))
	for len(pmsEvents) > 0 {
		<-pmsEvents
	}
	rec := httptest.NewRecorder()
	pmsTestMux().ServeHTTP(rec, pmsTestPost(hex.EncodeToString(mac.Sum(nil))))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200 for a valid HMAC", rec.Code)
	}
	select {
	case ev := <-pmsEvents:
		if ev.Event == "" {
			t.Fatal("queued webhook event had empty Event name")
		}
	default:
		t.Fatal("worker was not nudged after an accepted webhook")
	}
}
