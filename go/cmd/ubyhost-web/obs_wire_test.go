package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/obs"
)

const obsWireTraceparent = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"

const obsWireSecretPath = "/s/secret-guest-token-999"

func obsWireOK(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
}

func TestObsWireAccessLogHasTraceAndNoRawPath(t *testing.T) {
	var buf bytes.Buffer
	m := &metrics{counts: map[key]int64{}}
	h := m.wrapWith("/s/{token}", obsWireOK, obs.NewLoggerFromEnv(&buf, "json"))
	req := httptest.NewRequest(http.MethodGet, obsWireSecretPath+"?x=1", nil)
	req.Header.Set("traceparent", obsWireTraceparent)
	h.ServeHTTP(httptest.NewRecorder(), req)

	out := buf.String()
	if strings.Contains(out, "secret-guest-token-999") {
		t.Fatalf("raw path leaked into logs: %s", out)
	}
	var found bool
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("log line is not JSON: %q", line)
		}
		if rec["msg"] != "http_request" {
			continue
		}
		found = true
		if rec["trace_id"] != "0af7651916cd43dd8448eb211c80319c" {
			t.Fatalf("trace_id missing or wrong: %v", rec)
		}
		if rec["route"] != "/s/{token}" {
			t.Fatalf("route must be the template, got %v", rec["route"])
		}
	}
	if !found {
		t.Fatalf("no http_request access log line: %s", out)
	}
}

func TestObsWireMetricsExposesHTTPHistogram(t *testing.T) {
	m := &metrics{counts: map[key]int64{}}
	h := m.wrapWith("/s/{token}", obsWireOK, nil)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, obsWireSecretPath, nil))

	rec := httptest.NewRecorder()
	m.serve(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/metrics status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"ubyhost_go_http_request_duration_seconds_bucket",
		"ubyhost_go_http_request_duration_seconds_count",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("/metrics missing %s", want)
		}
	}
}

func TestObsWireHealthzNoAccessLog(t *testing.T) {
	var buf bytes.Buffer
	m := &metrics{counts: map[key]int64{}}
	h := m.wrapWith("/healthz", obsWireOK, obs.NewLoggerFromEnv(&buf, "json"))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if strings.Contains(buf.String(), "http_request") {
		t.Fatalf("/healthz must not emit an access log: %s", buf.String())
	}
}
