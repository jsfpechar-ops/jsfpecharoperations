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
