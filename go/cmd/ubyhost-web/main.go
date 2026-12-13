// Command ubyhost-web is the Go service skeleton: /healthz, /metrics and a goose check at start.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/appconfig"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/envguard"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/jobs"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mail"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/maildetails"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/obs"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/auth/authpage"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/guest"
)

var version = "dev"

type key struct {
	route string
	code  int
}

// metrics counts requests per route pattern and status code.
type metrics struct {
	mu      sync.Mutex
	counts  map[key]int64
	webPool *pgxpool.Pool
	bgPool  *pgxpool.Pool
}

type statusRecorder struct {
	http.ResponseWriter
	code        int
	wroteHeader bool
	onWrite     func()
}

func (r *statusRecorder) writeHeaderOnce() {
	if r.wroteHeader {
		return
	}
	r.wroteHeader = true
	if r.onWrite != nil {
		r.onWrite()
	}
}

func (r *statusRecorder) WriteHeader(code int) {
	r.writeHeaderOnce()
	r.code = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	r.writeHeaderOnce()
	return r.ResponseWriter.Write(b)
}

func (r *statusRecorder) Flush() {
	r.writeHeaderOnce()
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

const slowRequestThreshold = 200 * time.Millisecond

const (
	defaultWebDBMaxConns int32 = 14
	defaultWebDBMinConns int32 = 2
	defaultBGDBMaxConns  int32 = 4
	defaultBGDBMinConns  int32 = 0
	defaultDBMaxIdle           = 15 * time.Minute
	defaultDBMaxLifetime       = 1 * time.Hour
)

type poolSizing struct {
	maxConns        int32
	minConns        int32
	maxConnIdleTime time.Duration
	maxConnLifetime time.Duration
}

func envInt32(getenv func(string) string, key string, def, minVal, maxVal int32) int32 {
	raw := strings.TrimSpace(getenv(key))
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < int(minVal) {
		return def
	}
	if n > int(maxVal) {
		return maxVal
	}
	return int32(n)
}

func webPoolSizing(getenv func(string) string) poolSizing {
	maxConns := envInt32(getenv, "GO_DB_MAX_CONNS", defaultWebDBMaxConns, 1, 40)
	minConns := min(defaultWebDBMinConns, maxConns)
	return poolSizing{
		maxConns:        maxConns,
		minConns:        minConns,
		maxConnIdleTime: defaultDBMaxIdle,
		maxConnLifetime: defaultDBMaxLifetime,
	}
}

func bgPoolSizing(getenv func(string) string) poolSizing {
	maxConns := envInt32(getenv, "GO_BG_DB_MAX_CONNS", defaultBGDBMaxConns, 1, 20)
	minConns := min(defaultBGDBMinConns, maxConns)
	return poolSizing{
		maxConns:        maxConns,
		minConns:        minConns,
		maxConnIdleTime: defaultDBMaxIdle,
		maxConnLifetime: defaultDBMaxLifetime,
	}
}

func newPoolConfig(dbURL string, s poolSizing) (*pgxpool.Config, error) {
	cfg, err := pgxpool.ParseConfig(dbURL)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = s.maxConns
	cfg.MinConns = s.minConns
	cfg.MaxConnIdleTime = s.maxConnIdleTime
	cfg.MaxConnLifetime = s.maxConnLifetime
	cfg.ConnConfig.Tracer = &obs.SlowQueryTracer{Threshold: 200 * time.Millisecond, StartSpanFn: obs.StartDBSpan}
	return cfg, nil
}

// hardenHeaders are Python's _harden defaults plus the middleware's
// Cache-Control (App/app/main.py 181-218, 293-300). A route's own value wins.
var hardenHeaders = [][2]string{
	{"X-Content-Type-Options", "nosniff"},
	{"X-Frame-Options", "DENY"},
	{"Referrer-Policy", "strict-origin-when-cross-origin"},
	{"Permissions-Policy", "camera=(self), microphone=()"},
	{"Content-Security-Policy", "default-src 'self'; base-uri 'self'; object-src 'none'; frame-ancestors 'none'; form-action 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline' https://challenges.cloudflare.com; frame-src https://challenges.cloudflare.com; connect-src 'self' https://challenges.cloudflare.com"},
	{"Cache-Control", "no-store, private"},
}

func (m *metrics) wrap(route string, h http.HandlerFunc) http.Handler {
	return m.wrapWith(route, h, slog.Default())
}

func (m *metrics) wrapWith(route string, h http.HandlerFunc, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if appconfig.PaymentsHostPathBlocked(r.URL.Path, os.Getenv) {
			hostweb.BlockedPage(w, r)
			return
		}
		start := time.Now()
		ctx, rt := hostweb.WithRequestTiming(r.Context())
		ctx = obs.ExtractHTTPTrace(ctx, r.Header)
		ctx, _ = obs.EnsureTraceID(ctx, r.Header.Get("traceparent"))
		var endSpan func(int)
		if route != "/healthz" && route != "/metrics" && route != "/watchdog/metrics" {
			ctx, endSpan = obs.StartHTTPSpan(ctx, r.Method, route)
		}
		r = r.WithContext(ctx)
		for _, hv := range hardenHeaders {
			w.Header().Set(hv[0], hv[1])
		}
		rec := &statusRecorder{
			ResponseWriter: w,
			code:           http.StatusOK,
			onWrite: func() {
				if err := rt.RefreshSession(w.Header()); err != nil && logger != nil {
					logger.Warn("session_refresh_failed", "route", route, "error", err)
				}
				w.Header().Set("Server-Timing", rt.HeaderValue(time.Since(start)))
			},
		}
		h(rec, r)
		dur := time.Since(start)
		rec.writeHeaderOnce()
		if endSpan != nil {
			endSpan(rec.code)
		}
		m.mu.Lock()
		m.counts[key{route, rec.code}]++
		m.mu.Unlock()
		obs.DefaultMetrics.ObserveHTTP(route, rec.code, dur)
		if logger != nil && route != "/healthz" && route != "/metrics" && route != "/watchdog/metrics" {
			logger.InfoContext(ctx, "http_request",
				"method", r.Method,
				"route", route,
				"status", rec.code,
				"ms", dur.Milliseconds(),
			)
		}
		if dur >= slowRequestThreshold && logger != nil {
			shellMs, renderMs := rt.Breakdown()
			attrs := []any{
				"method", r.Method,
				"route", route,
				"status", rec.code,
				"dur_ms", float64(dur.Microseconds()) / 1000.0,
			}
			if shellMs > 0 {
				attrs = append(attrs, "shell_ms", shellMs)
			}
			if renderMs > 0 {
				attrs = append(attrs, "render_ms", renderMs)
			}
			logger.WarnContext(ctx, "slow_request", attrs...)
		}
	})
}

func (m *metrics) serve(w http.ResponseWriter, _ *http.Request) {
	m.mu.Lock()
	keys := make([]key, 0, len(m.counts))
	for k := range m.counts {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].route != keys[j].route {
			return keys[i].route < keys[j].route
		}
		return keys[i].code < keys[j].code
	})
	var b strings.Builder
	b.WriteString("# TYPE ubyhost_go_up gauge\nubyhost_go_up 1\n")
	b.WriteString("# TYPE ubyhost_go_http_requests_total counter\n")
	for _, k := range keys {
		fmt.Fprintf(&b, "ubyhost_go_http_requests_total{route=\"%s\",code=\"%d\"} %d\n", k.route, k.code, m.counts[k])
	}
	m.mu.Unlock()
	obs.DefaultMetrics.WritePrometheus(&b)
	if m.webPool != nil && strings.TrimSpace(os.Getenv("UBYHOST_PMS_ENABLED")) == "1" {
		pmsCtx, cancelPMS := context.WithTimeout(context.Background(), 2*time.Second)
		snap, err := obs.CollectPMSSnapshot(pmsCtx, m.webPool, time.Now())
		cancelPMS()
		if err == nil {
			obs.WritePMSMetrics(&b, snap)
		}
	}
	webSnap, hasWeb := obs.SnapshotPool(m.webPool)
	bgSnap, hasBg := obs.SnapshotPool(m.bgPool)
	if hasWeb || hasBg {
		obs.WritePoolMetricsHeader(&b)
		if hasWeb {
			obs.WritePoolMetrics(&b, "web", webSnap)
		}
		if hasBg {
			obs.WritePoolMetrics(&b, "bg", bgSnap)
		}
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = w.Write([]byte(b.String()))
}

type health struct {
	Status          string `json:"status"`
	Version         string `json:"version"`
	DataDirWritable bool   `json:"data_dir_writable"`
	DatabaseOK      bool   `json:"database_ok"`
}

type healthQueryer interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func healthz(pool healthQueryer) http.HandlerFunc {
	return healthzAt(pool, getenv("UBYHOST_DATA_DIR", "data"))
}

func dataDirectoryWritable(dataDir string) bool {
	f, err := os.CreateTemp(dataDir, ".ubyhost-health-*")
	if err != nil {
		return false
	}
	name := f.Name()
	closeErr := f.Close()
	removeErr := os.Remove(name)
	return closeErr == nil && removeErr == nil
}

func healthzAt(pool healthQueryer, dataDir string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		var one int
		dbOK := pool.QueryRow(ctx, "SELECT 1").Scan(&one) == nil
		dataWritable := dataDirectoryWritable(dataDir)
		h := health{Status: "ok", Version: version, DataDirWritable: dataWritable, DatabaseOK: dbOK}
		code := http.StatusOK
		if !dataWritable || !dbOK {
			h.Status = "degraded"
			code = http.StatusServiceUnavailable
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(h)
	}
}

// notFound is the catch-all 404: the branded host page, as Python's error.html
// (error_kind=not_found), not net/http's bare text. A guest link keeps the plain
// 404 for non-HTML clients; HTML guest errors use the localized bad_link page.
func notFound(mux *http.ServeMux) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		status := http.StatusNotFound
		if allow := allowedMethods(mux, r); allow != "" {
			w.Header().Set("Allow", allow)
			status = http.StatusMethodNotAllowed
		}
		html := hostweb.WantsHTML(r)
		switch {
		case hostweb.GuestPath(r):
			if html {
				guest.WriteBadLinkPage(w, r, status)
				return
			}
			if status == http.StatusMethodNotAllowed {
				w.WriteHeader(status)
				return
			}
			http.NotFound(w, r)
		case html:
			hostweb.NotFoundHTML(w, r, status)
		default:
			w.WriteHeader(status)
		}
	}
}

// allowedMethods lists GET/HEAD/POST that match a real route on this path when the
// current request fell through to the "/" catch-all (Python 405 parity).
func allowedMethods(mux *http.ServeMux, r *http.Request) string {
	const catchAll = "/"
	_, curPattern := mux.Handler(r)
	if curPattern != catchAll {
		return ""
	}
	seen := make(map[string]bool)
	var methods []string
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost} {
		req := &http.Request{Method: method, URL: r.URL, Host: r.Host}
		_, pattern := mux.Handler(req)
		if pattern == catchAll || pattern == "" {
			continue
		}
		if seen[method] {
			continue
		}
		seen[method] = true
		methods = append(methods, method)
	}
	if len(methods) == 0 {
		return ""
	}
	return strings.Join(methods, ", ")
}

func getenv(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func main() {
	slog.SetDefault(obs.NewLoggerFromEnv(os.Stdout, os.Getenv("UBYHOST_LOG_FORMAT")))
	os.Exit(run())
}

// run returns the process exit code. The database URL is never logged.
func run() int {
	mail.SetDefaultDetails(maildetails.Renderer{})
	dbURL := os.Getenv("UBYHOST_DATABASE_URL")
	if dbURL == "" {
		slog.Error("UBYHOST_DATABASE_URL is required")
		return 1
	}
	redact := func(err error) string {
		return strings.ReplaceAll(err.Error(), dbURL, "<redacted>")
	}
	goKinds, err := parseGoKinds(os.Getenv("UBYHOST_GO_JOB_KINDS"))
	if err != nil {
		slog.Error(err.Error())
		return 1
	}
	if err := validateJobConfig(goKinds, os.Getenv, os.LookupEnv); err != nil {
		slog.Error(err.Error())
		return 1
	}
	addr := getenv("UBYHOST_GO_ADDR", "127.0.0.1:8081")
	migrations := getenv("UBYHOST_MIGRATIONS_DIR", "migrations_pg")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	otelShutdown, otelOn, otelErr := obs.InitTracer(ctx, "1.1.0")
	if otelErr != nil {
		slog.Warn("otel tracer init failed; continuing without tracing", "error", otelErr.Error())
	} else if otelOn {
		defer func() {
			shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = otelShutdown(shutCtx)
		}()
		slog.Info("otel tracing enabled")
	}

	if err := envguard.ValidateStagingNoLogin(os.Getenv); err != nil {
		slog.Error(err.Error())
		return 1
	}
	if err := envguard.ValidateChannexMock(os.Getenv); err != nil {
		slog.Error(err.Error())
		return 1
	}
	if err := checkSchema(ctx, dbURL, migrations, redact); err != nil {
		return 1
	}

	webCfg, err := newPoolConfig(dbURL, webPoolSizing(os.Getenv))
	if err != nil {
		slog.Error("web database pool config failed", "error", redact(err))
		return 1
	}
	webPool, err := pgxpool.NewWithConfig(ctx, webCfg)
	if err != nil {
		slog.Error("web database pool failed", "error", redact(err))
		return 1
	}
	defer webPool.Close()

	bgCfg, err := newPoolConfig(dbURL, bgPoolSizing(os.Getenv))
	if err != nil {
		slog.Error("background database pool config failed", "error", redact(err))
		return 1
	}
	bgPool, err := pgxpool.NewWithConfig(ctx, bgCfg)
	if err != nil {
		slog.Error("background database pool failed", "error", redact(err))
		return 1
	}
	defer bgPool.Close()

	jobCtx, cancelJobs := context.WithCancel(ctx)
	var jobsDone sync.WaitGroup
	defer func() { cancelJobs(); jobsDone.Wait() }()
	runKinds := effectiveJobKinds(goKinds)
	if len(runKinds) > 0 {
		jobsDone.Add(1)
		go func() {
			defer jobsDone.Done()
			jobs.Run(jobCtx, bgPool, runKinds, unifiedJobHandlers(bgPool), unifiedJobIntervals())
		}()
	}
	// Brief 1452: tasks from registerBackground; joined with the jobs above.
	startBackground(jobCtx, bgPool, &jobsDone)

	m := &metrics{counts: map[key]int64{}, webPool: webPool, bgPool: bgPool}
	mux := newMux(m, webPool)

	// Python's exception handler renders error.html for a failed HTML request;
	// this gives every Go route the same page (brief 2012).
	handler := authpage.ErrorPage(os.Getenv, time.Now, func(r *http.Request) *session.Host {
		h, err := session.Load(r.Context(), webPool, hostweb.Cookie(r, session.CookieName), time.Now(), os.Getenv)
		if err != nil {
			return nil
		}
		return h
	}, mux)
	// CanonicalSlash first: the 307 sees the mux's route table, then the error
	// page and the mux answer the request.
	srv := &http.Server{Addr: addr, Handler: hostweb.CanonicalSlash(mux, handler), ReadHeaderTimeout: 5 * time.Second}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	slog.Info("listening", "addr", addr)

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server failed", "error", err.Error())
			return 1
		}
		return 0
	case <-ctx.Done():
	}

	shutCtx, cancelShut := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShut()
	if err := srv.Shutdown(shutCtx); err != nil {
		slog.Error("shutdown failed", "error", err.Error())
		return 1
	}
	slog.Info("stopped")
	return 0
}

// newMux builds every route: health and metrics, the lane files, the
// per-thread files (registerRoutes), then the "/" catch-all.
func newMux(m *metrics, pool *pgxpool.Pool) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("GET /healthz", m.wrap("/healthz", healthz(pool)))
	mux.Handle("GET /metrics", m.wrap("/metrics", m.serve))
	registerWeb(mux, m, pool)
	registerFiling(mux, m, pool)
	for _, fn := range routeFuncs {
		fn(mux, m, pool)
	}
	mux.Handle("/", m.wrap("/", notFound(mux)))
	return mux
}

// goIntervals are the schedule intervals (minutes) that cap a retry backoff.
// Each lane owns its own map (register_jobs.go, register_filing.go); registerJob adds the rest.
var goIntervals = mergeIntervals(jobIntervals, filingIntervals)

// goHandlers maps each Go-owned job kind to its handler, merged from the
// lane files.
func goHandlers(pool *pgxpool.Pool) map[string]jobs.Handler {
	out := map[string]jobs.Handler{}
	for _, part := range []map[string]jobs.Handler{jobHandlers(pool), filingHandlers(pool)} {
		for k, h := range part {
			if _, dup := out[k]; dup {
				panic("duplicate job kind in lane files: " + k)
			}
			out[k] = h
		}
	}
	for k, f := range jobFactories {
		if _, dup := out[k]; dup {
			panic("duplicate job kind in lane files: " + k)
		}
		out[k] = f(pool)
	}
	return out
}

// mergeIntervals joins the lane interval maps; a duplicate kind is a
// programmer error.
func mergeIntervals(parts ...map[string]int) map[string]int {
	out := map[string]int{}
	for _, part := range parts {
		for k, v := range part {
			if _, dup := out[k]; dup {
				panic("duplicate job interval in lane files: " + k)
			}
			out[k] = v
		}
	}
	return out
}

// parseGoKinds reads UBYHOST_GO_JOB_KINDS. Only the kinds in goHandlers are supported.
func parseGoKinds(raw string) ([]string, error) {
	handlers := goHandlers(nil)
	var kinds []string
	for _, k := range strings.Split(raw, ",") {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if _, ok := handlers[k]; !ok {
			supported := make([]string, 0, len(handlers))
			for name := range handlers {
				supported = append(supported, name)
			}
			sort.Strings(supported)
			return nil, fmt.Errorf("UBYHOST_GO_JOB_KINDS has an unsupported kind: %s (supported: %s)", k, strings.Join(supported, ", "))
		}
		kinds = append(kinds, k)
	}
	return kinds, nil
}
