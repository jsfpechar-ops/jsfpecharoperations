# 2104: Go observability package (Phase 1: trace_id, JSON slog, pgx slow-query tracer, Prometheus histograms)

Status: in-progress
Depends on: none | Base commit: 296ebc241 | Branch: cursor/otel-observability-phases-1-2-d43a
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Create the pure-Go `go/internal/obs` package with W3C `trace_id` context propagation, JSON `slog` handler with automatic `trace_id` injection, a PII-safe `pgx.QueryTracer` slow-query logger, and thread-safe Prometheus latency histograms/counters plus `pgxpool.Stat` export. Zero new dependencies are added.

## 2. Context

- Hard rule #2 (Privacy first): never log guest data, emails, tokens, query strings, or SQL bind arguments.
- Hard rule #4: zero new dependencies in `go/go.mod` for this brief (`go/go.mod` already has `github.com/jackc/pgx/v5 v5.13.0`).
- Hard rule #11: Go first.
- All code goes in new files under `go/internal/obs/`.

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/obs/trace.go` | create | W3C trace_id / span_id context helpers and traceparent parsing |
| `go/internal/obs/slog.go` | create | JSON `slog.Handler` wrapper that injects `trace_id` from context |
| `go/internal/obs/pgx_tracer.go` | create | PII-safe `pgx.QueryTracer` slow-query logger with optional hook for Phase 2 |
| `go/internal/obs/metrics.go` | create | Fixed-bucket Prometheus histograms/counters (HTTP, UbyPort, jobs, AI) + `pgxpool.Stat` writer |
| `go/internal/obs/obs_test.go` | create | Unit tests for trace, slog, pgx tracer PII safety, histograms, and pool metrics |

No other file may change.

## 4. Steps

### Step 1: Create `go/internal/obs/trace.go`

Create `go/internal/obs/trace.go` with this exact content:

```go
package obs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
)

type traceCtxKey struct{}

// TraceContext holds W3C-compatible trace and span identifiers.
type TraceContext struct {
	TraceID string
	SpanID  string
	Sampled bool
}

// TraceIDExtractor allows Phase 2 (OpenTelemetry) to override trace ID lookup
// from ctx when an active OTel span is present.
var TraceIDExtractor func(context.Context) string

// NewTraceID returns a random 16-byte lowercase hex W3C trace ID.
func NewTraceID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// NewSpanID returns a random 8-byte lowercase hex W3C span ID.
func NewSpanID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// ParseTraceparent parses a W3C traceparent header ("00-<32hex>-<16hex>-<2hex>").
func ParseTraceparent(header string) (TraceContext, bool) {
	parts := strings.Split(strings.TrimSpace(header), "-")
	if len(parts) != 4 || len(parts[0]) != 2 || len(parts[1]) != 32 || len(parts[2]) != 16 || len(parts[3]) != 2 {
		return TraceContext{}, false
	}
	if !isLowerHex(parts[1]) || !isLowerHex(parts[2]) || !isLowerHex(parts[3]) {
		return TraceContext{}, false
	}
	if isAllZero(parts[1]) || isAllZero(parts[2]) {
		return TraceContext{}, false
	}
	flags, err := hex.DecodeString(parts[3])
	if err != nil || len(flags) != 1 {
		return TraceContext{}, false
	}
	return TraceContext{
		TraceID: parts[1],
		SpanID:  parts[2],
		Sampled: (flags[0] & 0x01) != 0,
	}, true
}

// FormatTraceparent formats a W3C traceparent header value.
func FormatTraceparent(tc TraceContext) string {
	flag := "00"
	if tc.Sampled {
		flag = "01"
	}
	return "00-" + tc.TraceID + "-" + tc.SpanID + "-" + flag
}

// ContextWithTrace attaches tc to ctx.
func ContextWithTrace(ctx context.Context, tc TraceContext) context.Context {
	return context.WithValue(ctx, traceCtxKey{}, tc)
}

// TraceFromContext returns the TraceContext attached to ctx, if any.
func TraceFromContext(ctx context.Context) (TraceContext, bool) {
	if ctx == nil {
		return TraceContext{}, false
	}
	tc, ok := ctx.Value(traceCtxKey{}).(TraceContext)
	return tc, ok
}

// TraceIDFromContext returns the active trace ID (preferring TraceIDExtractor if set).
func TraceIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if TraceIDExtractor != nil {
		if id := TraceIDExtractor(ctx); id != "" {
			return id
		}
	}
	if tc, ok := TraceFromContext(ctx); ok {
		return tc.TraceID
	}
	return ""
}

// EnsureTraceID extracts a valid W3C traceparent if present or generates a new TraceContext.
func EnsureTraceID(ctx context.Context, traceparent string) (context.Context, TraceContext) {
	if tc, ok := ParseTraceparent(traceparent); ok {
		tc.SpanID = NewSpanID()
		return ContextWithTrace(ctx, tc), tc
	}
	if tc, ok := TraceFromContext(ctx); ok && tc.TraceID != "" {
		return ctx, tc
	}
	tc := TraceContext{
		TraceID: NewTraceID(),
		SpanID:  NewSpanID(),
		Sampled: false,
	}
	return ContextWithTrace(ctx, tc), tc
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func isAllZero(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '0' {
			return false
		}
	}
	return true
}
```

Command: `cd go && go build ./internal/obs/... 2>&1 | tail -30`
Commit: `2104 step 1`

### Step 2: Create `go/internal/obs/slog.go`

Create `go/internal/obs/slog.go` with this exact content:

```go
package obs

import (
	"context"
	"io"
	"log/slog"
	"strings"
)

type traceSlogHandler struct {
	inner slog.Handler
}

// NewJSONHandler returns a JSON slog.Handler that automatically attaches
// "trace_id" from ctx whenever one is present.
func NewJSONHandler(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
	return &traceSlogHandler{inner: slog.NewJSONHandler(w, opts)}
}

// NewTextHandler returns a text slog.Handler that automatically attaches
// "trace_id" from ctx whenever one is present.
func NewTextHandler(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
	return &traceSlogHandler{inner: slog.NewTextHandler(w, opts)}
}

// NewLoggerFromEnv returns a structured slog.Logger configured by format ("json" or "text").
// Defaults to JSON for Grafana Cloud Loki compatibility.
func NewLoggerFromEnv(w io.Writer, format string) *slog.Logger {
	opts := &slog.HandlerOptions{Level: slog.LevelInfo}
	if strings.EqualFold(strings.TrimSpace(format), "text") {
		return slog.New(NewTextHandler(w, opts))
	}
	return slog.New(NewJSONHandler(w, opts))
}

func (h *traceSlogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h *traceSlogHandler) Handle(ctx context.Context, r slog.Record) error {
	if tid := TraceIDFromContext(ctx); tid != "" {
		r = r.Clone()
		r.AddAttrs(slog.String("trace_id", tid))
	}
	return h.inner.Handle(ctx, r)
}

func (h *traceSlogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &traceSlogHandler{inner: h.inner.WithAttrs(attrs)}
}

func (h *traceSlogHandler) WithGroup(name string) slog.Handler {
	return &traceSlogHandler{inner: h.inner.WithGroup(name)}
}
```

Command: `cd go && go build ./internal/obs/... 2>&1 | tail -30`
Commit: `2104 step 2`

### Step 3: Create `go/internal/obs/pgx_tracer.go`

Create `go/internal/obs/pgx_tracer.go` with this exact content:

```go
package obs

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type pgxQueryMetaKey struct{}

type pgxQueryMeta struct {
	start time.Time
	op    string
	endFn func(err error)
}

// QuerySpanStarter is an optional hook set by Phase 2 (OpenTelemetry) to wrap
// each database query in a span without recording SQL bind arguments.
type QuerySpanStarter func(ctx context.Context, op string) (context.Context, func(err error))

// SlowQueryTracer implements pgx.QueryTracer. It logs a warning when a query
// exceeds Threshold, emitting only the SQL verb/table summary, duration, error
// type, and trace_id — NEVER SQL bind arguments or literal values.
type SlowQueryTracer struct {
	Threshold   time.Duration
	Logger      *slog.Logger
	StartSpanFn QuerySpanStarter
}

// TraceQueryStart records the query start time and sanitized operation name.
// data.Args is intentionally ignored to prevent PII leakage.
func (t *SlowQueryTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	op := SummarizeSQL(data.SQL)
	var endFn func(error)
	if t.StartSpanFn != nil {
		ctx, endFn = t.StartSpanFn(ctx, op)
	}
	return context.WithValue(ctx, pgxQueryMetaKey{}, pgxQueryMeta{
		start: time.Now(),
		op:    op,
		endFn: endFn,
	})
}

// TraceQueryEnd checks elapsed time and logs a warning if Threshold is exceeded.
func (t *SlowQueryTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	meta, ok := ctx.Value(pgxQueryMetaKey{}).(pgxQueryMeta)
	if !ok {
		return
	}
	if meta.endFn != nil {
		meta.endFn(data.Err)
	}
	thresh := t.Threshold
	if thresh <= 0 {
		thresh = 200 * time.Millisecond
	}
	dur := time.Since(meta.start)
	if dur < thresh {
		return
	}
	logger := t.Logger
	if logger == nil {
		logger = slog.Default()
	}
	attrs := []any{
		"db_op", meta.op,
		"ms", dur.Milliseconds(),
	}
	if data.Err != nil {
		attrs = append(attrs, "err_type", fmt.Sprintf("%T", data.Err))
	}
	logger.WarnContext(ctx, "slow_query", attrs...)
}

// SummarizeSQL extracts a PII-safe "<VERB> <table>" summary from SQL text.
// String literals and numeric constants are never included.
func SummarizeSQL(sql string) string {
	fields := strings.Fields(sql)
	if len(fields) == 0 {
		return "SQL"
	}
	verb := strings.ToUpper(fields[0])
	switch verb {
	case "SELECT", "DELETE":
		for i := 1; i+1 < len(fields); i++ {
			if strings.EqualFold(fields[i], "FROM") {
				return verb + " " + cleanIdent(fields[i+1])
			}
		}
	case "INSERT":
		for i := 1; i+1 < len(fields); i++ {
			if strings.EqualFold(fields[i], "INTO") {
				return verb + " " + cleanIdent(fields[i+1])
			}
		}
	case "UPDATE":
		if len(fields) >= 2 {
			return verb + " " + cleanIdent(fields[1])
		}
	case "WITH":
		return "WITH"
	case "BEGIN", "COMMIT", "ROLLBACK":
		return verb
	}
	return verb
}

func cleanIdent(tok string) string {
	tok = strings.Trim(tok, "(),;\"`")
	if idx := strings.IndexByte(tok, '('); idx > 0 {
		tok = tok[:idx]
	}
	if len(tok) > 48 {
		tok = tok[:48]
	}
	if tok == "" {
		return "unknown"
	}
	return tok
}
```

Command: `cd go && go build ./internal/obs/... 2>&1 | tail -30`
Commit: `2104 step 3`

### Step 4: Create `go/internal/obs/metrics.go`

Create `go/internal/obs/metrics.go` with this exact content:

```go
package obs

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	// HTTPDurationBuckets are Prometheus histogram bounds in seconds for HTTP routes.
	HTTPDurationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}
	// ExternalDurationBuckets are Prometheus histogram bounds in seconds for UbyPort, jobs, and AI calls.
	ExternalDurationBuckets = []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}
)

type histogramData struct {
	buckets []uint64 // one per upper bound (non-cumulative during recording)
	count   uint64
	sum     float64
}

func newHistogramData(n int) *histogramData {
	return &histogramData{buckets: make([]uint64, n)}
}

func (h *histogramData) observe(bounds []float64, seconds float64) {
	if seconds < 0 || math.IsNaN(seconds) {
		seconds = 0
	}
	h.count++
	h.sum += seconds
	for i, b := range bounds {
		if seconds <= b {
			h.buckets[i]++
			return
		}
	}
}

type httpHistKey struct {
	route string
	code  int
}

type ubyportKey struct {
	op     string
	result string
}

type jobKey struct {
	kind string
	ok   string
}

type aiKey struct {
	feature string
	ok      string
}

// Metrics stores thread-safe Prometheus histograms and counters without external dependencies.
type Metrics struct {
	mu           sync.Mutex
	httpDur      map[httpHistKey]*histogramData
	ubyportCount map[ubyportKey]uint64
	ubyportDur   map[string]*histogramData
	jobCount     map[jobKey]uint64
	jobDur       map[string]*histogramData
	aiCount      map[aiKey]uint64
	aiDur        map[string]*histogramData
}

// NewMetrics allocates an empty Metrics registry.
func NewMetrics() *Metrics {
	return &Metrics{
		httpDur:      map[httpHistKey]*histogramData{},
		ubyportCount: map[ubyportKey]uint64{},
		ubyportDur:   map[string]*histogramData{},
		jobCount:     map[jobKey]uint64{},
		jobDur:       map[string]*histogramData{},
		aiCount:      map[aiKey]uint64{},
		aiDur:        map[string]*histogramData{},
	}
}

// DefaultMetrics is the process-wide metrics registry scraped on /metrics.
var DefaultMetrics = NewMetrics()

// ObserveHTTP records an HTTP request duration for a matched route template and status code.
func (m *Metrics) ObserveHTTP(route string, code int, dur time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := httpHistKey{route: route, code: code}
	h := m.httpDur[k]
	if h == nil {
		h = newHistogramData(len(HTTPDurationBuckets))
		m.httpDur[k] = h
	}
	h.observe(HTTPDurationBuckets, dur.Seconds())
}

// ObserveUbyPort records a UbyPort SOAP call outcome and duration.
func (m *Metrics) ObserveUbyPort(op, result string, dur time.Duration) {
	if op == "" {
		op = "unknown"
	}
	if result == "" {
		result = "unknown"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ubyportCount[ubyportKey{op: op, result: result}]++
	h := m.ubyportDur[op]
	if h == nil {
		h = newHistogramData(len(ExternalDurationBuckets))
		m.ubyportDur[op] = h
	}
	h.observe(ExternalDurationBuckets, dur.Seconds())
}

// ObserveJob records a background job run outcome and duration.
func (m *Metrics) ObserveJob(kind string, ok bool, dur time.Duration) {
	if kind == "" {
		kind = "unknown"
	}
	okStr := "0"
	if ok {
		okStr = "1"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.jobCount[jobKey{kind: kind, ok: okStr}]++
	h := m.jobDur[kind]
	if h == nil {
		h = newHistogramData(len(ExternalDurationBuckets))
		m.jobDur[kind] = h
	}
	h.observe(ExternalDurationBuckets, dur.Seconds())
}

// ObserveAI records an AI Gateway call outcome and duration.
func (m *Metrics) ObserveAI(feature string, ok bool, dur time.Duration) {
	if feature == "" {
		feature = "unknown"
	}
	okStr := "0"
	if ok {
		okStr = "1"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.aiCount[aiKey{feature: feature, ok: okStr}]++
	h := m.aiDur[feature]
	if h == nil {
		h = newHistogramData(len(ExternalDurationBuckets))
		m.aiDur[feature] = h
	}
	h.observe(ExternalDurationBuckets, dur.Seconds())
}

// WritePrometheus appends all recorded counters and histograms in Prometheus text format.
func (m *Metrics) WritePrometheus(b *strings.Builder) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.httpDur) > 0 {
		b.WriteString("# TYPE ubyhost_go_http_request_duration_seconds histogram\n")
		keys := make([]httpHistKey, 0, len(m.httpDur))
		for k := range m.httpDur {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].route != keys[j].route {
				return keys[i].route < keys[j].route
			}
			return keys[i].code < keys[j].code
		})
		for _, k := range keys {
			lbl := fmt.Sprintf(`route=%q,code="%d"`, k.route, k.code)
			writeHistogram(b, "ubyhost_go_http_request_duration_seconds", lbl, HTTPDurationBuckets, m.httpDur[k])
		}
	}

	if len(m.ubyportCount) > 0 {
		b.WriteString("# TYPE ubyhost_go_ubyport_calls_total counter\n")
		keys := make([]ubyportKey, 0, len(m.ubyportCount))
		for k := range m.ubyportCount {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].op != keys[j].op {
				return keys[i].op < keys[j].op
			}
			return keys[i].result < keys[j].result
		})
		for _, k := range keys {
			fmt.Fprintf(b, "ubyhost_go_ubyport_calls_total{op=%q,result=%q} %d\n", k.op, k.result, m.ubyportCount[k])
		}
	}
	if len(m.ubyportDur) > 0 {
		b.WriteString("# TYPE ubyhost_go_ubyport_duration_seconds histogram\n")
		keys := sortedMapKeys(m.ubyportDur)
		for _, op := range keys {
			writeHistogram(b, "ubyhost_go_ubyport_duration_seconds", fmt.Sprintf("op=%q", op), ExternalDurationBuckets, m.ubyportDur[op])
		}
	}

	if len(m.jobCount) > 0 {
		b.WriteString("# TYPE ubyhost_go_job_runs_total counter\n")
		keys := make([]jobKey, 0, len(m.jobCount))
		for k := range m.jobCount {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].kind != keys[j].kind {
				return keys[i].kind < keys[j].kind
			}
			return keys[i].ok < keys[j].ok
		})
		for _, k := range keys {
			fmt.Fprintf(b, "ubyhost_go_job_runs_total{kind=%q,ok=%q} %d\n", k.kind, k.ok, m.jobCount[k])
		}
	}
	if len(m.jobDur) > 0 {
		b.WriteString("# TYPE ubyhost_go_job_duration_seconds histogram\n")
		keys := sortedMapKeys(m.jobDur)
		for _, kind := range keys {
			writeHistogram(b, "ubyhost_go_job_duration_seconds", fmt.Sprintf("kind=%q", kind), ExternalDurationBuckets, m.jobDur[kind])
		}
	}

	if len(m.aiCount) > 0 {
		b.WriteString("# TYPE ubyhost_go_ai_calls_total counter\n")
		keys := make([]aiKey, 0, len(m.aiCount))
		for k := range m.aiCount {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].feature != keys[j].feature {
				return keys[i].feature < keys[j].feature
			}
			return keys[i].ok < keys[j].ok
		})
		for _, k := range keys {
			fmt.Fprintf(b, "ubyhost_go_ai_calls_total{feature=%q,ok=%q} %d\n", k.feature, k.ok, m.aiCount[k])
		}
	}
	if len(m.aiDur) > 0 {
		b.WriteString("# TYPE ubyhost_go_ai_duration_seconds histogram\n")
		keys := sortedMapKeys(m.aiDur)
		for _, feature := range keys {
			writeHistogram(b, "ubyhost_go_ai_duration_seconds", fmt.Sprintf("feature=%q", feature), ExternalDurationBuckets, m.aiDur[feature])
		}
	}
}

func sortedMapKeys(m map[string]*histogramData) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func writeHistogram(b *strings.Builder, name, labels string, bounds []float64, h *histogramData) {
	var cum uint64
	for i, bound := range bounds {
		cum += h.buckets[i]
		fmt.Fprintf(b, "%s_bucket{%s,le=%q} %d\n", name, labels, strconv.FormatFloat(bound, 'g', -1, 64), cum)
	}
	fmt.Fprintf(b, "%s_bucket{%s,le=\"+Inf\"} %d\n", name, labels, h.count)
	fmt.Fprintf(b, "%s_sum{%s} %s\n", name, labels, strconv.FormatFloat(h.sum, 'g', -1, 64))
	fmt.Fprintf(b, "%s_count{%s} %d\n", name, labels, h.count)
}

// PoolStatSnapshot captures the subset of pgxpool.Stat exported as Prometheus gauges.
type PoolStatSnapshot struct {
	AcquiredConns     int32
	IdleConns         int32
	TotalConns        int32
	MaxConns          int32
	EmptyAcquireCount int64
}

// SnapshotPool converts a *pgxpool.Pool into a PoolStatSnapshot.
func SnapshotPool(pool *pgxpool.Pool) (PoolStatSnapshot, bool) {
	if pool == nil {
		return PoolStatSnapshot{}, false
	}
	st := pool.Stat()
	if st == nil {
		return PoolStatSnapshot{}, false
	}
	return PoolStatSnapshot{
		AcquiredConns:     st.AcquiredConns(),
		IdleConns:         st.IdleConns(),
		TotalConns:        st.TotalConns(),
		MaxConns:          st.MaxConns(),
		EmptyAcquireCount: st.EmptyAcquireCount(),
	}, true
}

// WritePoolMetricsHeader writes Prometheus TYPE headers for DB pool metrics once.
func WritePoolMetricsHeader(b *strings.Builder) {
	b.WriteString("# TYPE ubyhost_go_db_pool_acquired_conns gauge\n")
	b.WriteString("# TYPE ubyhost_go_db_pool_idle_conns gauge\n")
	b.WriteString("# TYPE ubyhost_go_db_pool_total_conns gauge\n")
	b.WriteString("# TYPE ubyhost_go_db_pool_max_conns gauge\n")
	b.WriteString("# TYPE ubyhost_go_db_pool_empty_acquire_total counter\n")
}

// WritePoolMetrics appends gauges for a single named pool ("web" or "bg").
func WritePoolMetrics(b *strings.Builder, poolName string, s PoolStatSnapshot) {
	fmt.Fprintf(b, "ubyhost_go_db_pool_acquired_conns{pool=%q} %d\n", poolName, s.AcquiredConns)
	fmt.Fprintf(b, "ubyhost_go_db_pool_idle_conns{pool=%q} %d\n", poolName, s.IdleConns)
	fmt.Fprintf(b, "ubyhost_go_db_pool_total_conns{pool=%q} %d\n", poolName, s.TotalConns)
	fmt.Fprintf(b, "ubyhost_go_db_pool_max_conns{pool=%q} %d\n", poolName, s.MaxConns)
	fmt.Fprintf(b, "ubyhost_go_db_pool_empty_acquire_total{pool=%q} %d\n", poolName, s.EmptyAcquireCount)
}
```

Command: `cd go && go build ./internal/obs/... 2>&1 | tail -30`
Commit: `2104 step 4`

### Step 5: Create `go/internal/obs/obs_test.go`

Create `go/internal/obs/obs_test.go` with unit tests verifying:
1. `ParseTraceparent` accepts valid W3C headers and rejects malformed/all-zero headers; `EnsureTraceID` preserves incoming `TraceID` with a new `SpanID` and generates a 32-hex ID when missing.
2. `NewJSONHandler` writes valid JSON containing `"trace_id"` from `ctx` and omits `"trace_id"` when none is in `ctx`.
3. `SlowQueryTracer` logs `slow_query` when elapsed >= threshold, uses `SummarizeSQL`, and **never** includes `data.Args` (pass a fake email `"guest@example.com"` and passport `"P99887766"` in `data.Args` and assert neither appears in the log buffer).
4. `Metrics.WritePrometheus` emits cumulative buckets (`le="+Inf"` equals `_count`) for HTTP, UbyPort, jobs, and AI, and `WritePoolMetrics` emits all 5 `ubyhost_go_db_pool_*` series.

Command: `cd go && go test -v ./internal/obs/... 2>&1 | tail -30`
Commit: `2104 step 5`

## 5. Do not touch

- Do not modify `go/go.mod`, `go/go.sum`, `App/`, or any existing file outside §3.
- Follow Hard Rules #2 (no PII in logs) and #4 (no new dependencies).

## 6. Commands

```bash
cd go && go test -race -v ./internal/obs/... 2>&1 | tail -30
```

Expected: `PASS` with 0 failures.

## 7. Acceptance

- [ ] `go/internal/obs/{trace,slog,pgx_tracer,metrics,obs_test}.go` exist and build cleanly.
- [ ] `go test -race -v ./internal/obs/...` passes.
- [ ] PII-safety test proves `SlowQueryTracer` never logs SQL bind arguments.
- [ ] `go/go.mod` is unchanged.

## 8. Stop and ask

Stop, and write the report, if:

- a test fails twice;
- you reach 25 tool calls or about 50k tokens (write the report as `blocked`, see executor.md);
- a new dependency seems needed;
- a file outside §3 needs a change;
- §5 would be touched.

## 9. Report

Write `docs/tasks/2104-report.md` (600 tokens at most) and set `Status: review`. The report has:

1. The files changed (`git diff --stat`).
2. Each command, with the last 5 lines of its output.
3. §7 ticked.
4. Deviations.
5. Questions.
6. Owner steps left.

## Risk list (for the reviewer)

- `go/internal/obs/pgx_tracer.go` (PII safety)
- `go/internal/obs/metrics.go` (concurrency and Prometheus text format)

## Owner steps

None (library package only; wired in brief 2105).
