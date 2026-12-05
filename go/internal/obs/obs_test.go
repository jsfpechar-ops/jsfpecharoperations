package obs

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestParseTraceparent(t *testing.T) {
	valid := "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"
	tc, ok := ParseTraceparent(valid)
	if !ok || tc.TraceID != "0af7651916cd43dd8448eb211c80319c" || tc.SpanID != "b7ad6b7169203331" || !tc.Sampled {
		t.Fatalf("valid traceparent rejected or misparsed: %+v ok=%v", tc, ok)
	}
	bad := []string{
		"",
		"garbage",
		"00-00000000000000000000000000000000-b7ad6b7169203331-01",
		"00-0af7651916cd43dd8448eb211c80319c-0000000000000000-01",
		"00-0AF7651916CD43DD8448EB211C80319C-b7ad6b7169203331-01",
		"00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-1",
	}
	for _, h := range bad {
		if _, ok := ParseTraceparent(h); ok {
			t.Errorf("malformed traceparent accepted: %q", h)
		}
	}
}

func TestEnsureTraceID(t *testing.T) {
	incoming := "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"
	ctx, tc := EnsureTraceID(context.Background(), incoming)
	if tc.TraceID != "0af7651916cd43dd8448eb211c80319c" {
		t.Fatalf("incoming trace id not preserved: %s", tc.TraceID)
	}
	if tc.SpanID == "b7ad6b7169203331" || len(tc.SpanID) != 16 {
		t.Fatalf("expected new span id, got %s", tc.SpanID)
	}
	if TraceIDFromContext(ctx) != tc.TraceID {
		t.Fatalf("trace id not attached to context")
	}

	_, gen := EnsureTraceID(context.Background(), "")
	if len(gen.TraceID) != 32 || !isLowerHex(gen.TraceID) || isAllZero(gen.TraceID) {
		t.Fatalf("generated trace id invalid: %q", gen.TraceID)
	}
}

func TestJSONHandlerTraceID(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))

	ctx, _ := EnsureTraceID(context.Background(), "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01")
	logger.InfoContext(ctx, "with_trace")
	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatalf("output is not JSON: %v", err)
	}
	if rec["trace_id"] != "0af7651916cd43dd8448eb211c80319c" {
		t.Fatalf("trace_id missing from log: %v", rec)
	}

	buf.Reset()
	logger.InfoContext(context.Background(), "no_trace")
	if strings.Contains(buf.String(), `"trace_id"`) {
		t.Fatalf("trace_id present without context trace: %s", buf.String())
	}
}

func TestSummarizeSQL(t *testing.T) {
	cases := []struct {
		sql  string
		want string
	}{
		{"", "SQL"},
		{"SELECT id FROM guests WHERE email = $1", "SELECT guests"},
		{"delete from stay_guests where id=$2", "DELETE stay_guests"},
		{"INSERT INTO reservations (id) VALUES ($1)", "INSERT reservations"},
		{"UPDATE apartments SET name=$1 WHERE id=$2", "UPDATE apartments"},
		{"WITH x AS (SELECT 1) SELECT * FROM x", "WITH"},
		{"BEGIN", "BEGIN"},
		{"COMMIT", "COMMIT"},
		{"ROLLBACK", "ROLLBACK"},
		{"EXECUTE stmt", "EXECUTE"},
	}
	for _, tc := range cases {
		if got := SummarizeSQL(tc.sql); got != tc.want {
			t.Errorf("SummarizeSQL(%q) = %q, want %q", tc.sql, got, tc.want)
		}
	}
	for _, secret := range []string{"guest@example.com", "$1", "P99887766", "secret-value"} {
		out := SummarizeSQL("SELECT passport_no FROM guests WHERE email = '" + secret + "'")
		if strings.Contains(out, secret) {
			t.Errorf("summary must not contain literal %q: %s", secret, out)
		}
	}
}

func TestSlowQueryTracerPIISafe(t *testing.T) {
	var buf bytes.Buffer
	tracer := &SlowQueryTracer{
		Threshold: time.Nanosecond,
		Logger:    slog.New(NewJSONHandler(&buf, nil)),
	}
	sql := "SELECT id FROM guests WHERE email = $1 AND passport = $2"
	ctx := tracer.TraceQueryStart(context.Background(), nil, pgx.TraceQueryStartData{
		SQL:  sql,
		Args: []any{"guest@example.com", "P99887766"},
	})
	time.Sleep(2 * time.Millisecond)
	tracer.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{})

	out := buf.String()
	if !strings.Contains(out, "slow_query") {
		t.Fatalf("slow query not logged: %s", out)
	}
	if !strings.Contains(out, "SELECT guests") {
		t.Fatalf("expected sanitized op summary, got: %s", out)
	}
	for _, secret := range []string{"guest@example.com", "P99887766", "passport", "$1"} {
		if strings.Contains(out, secret) {
			t.Fatalf("log leaked %q: %s", secret, out)
		}
	}
}

func TestMetricsCumulativeBuckets(t *testing.T) {
	m := NewMetrics()
	m.ObserveHTTP("/x", 200, 3*time.Millisecond)
	m.ObserveHTTP("/x", 200, 20*time.Second)
	m.ObserveUbyPort("submit", "ok", 300*time.Millisecond)
	m.ObserveJob("sweep", true, 2*time.Second)
	m.ObserveAI("summarise", false, 70*time.Second)

	var b strings.Builder
	m.WritePrometheus(&b)
	out := b.String()

	for _, want := range []string{
		`ubyhost_go_http_request_duration_seconds_bucket{route="/x",code="200",le="+Inf"} 2`,
		`ubyhost_go_http_request_duration_seconds_count{route="/x",code="200"} 2`,
		`ubyhost_go_ubyport_duration_seconds_bucket{op="submit",le="+Inf"} 1`,
		`ubyhost_go_job_runs_total{kind="sweep",ok="1"} 1`,
		`ubyhost_go_ai_calls_total{feature="summarise",ok="0"} 1`,
		`ubyhost_go_ai_duration_seconds_bucket{feature="summarise",le="+Inf"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in output:\n%s", want, out)
		}
	}
	if !strings.Contains(out, `ubyhost_go_http_request_duration_seconds_bucket{route="/x",code="200",le="0.005"} 1`) {
		t.Errorf("buckets are not cumulative:\n%s", out)
	}
}

func TestWritePoolMetrics(t *testing.T) {
	var b strings.Builder
	WritePoolMetricsHeader(&b)
	WritePoolMetrics(&b, "web", PoolStatSnapshot{AcquiredConns: 1, IdleConns: 2, TotalConns: 3, MaxConns: 4, EmptyAcquireCount: 5})
	series := 0
	for _, line := range strings.Split(b.String(), "\n") {
		if strings.HasPrefix(line, "ubyhost_go_db_pool_") && !strings.HasPrefix(line, "# ") {
			series++
		}
	}
	if series != 5 {
		t.Fatalf("expected 5 pool series, got %d:\n%s", series, b.String())
	}
}
