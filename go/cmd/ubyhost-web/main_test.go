package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/jobs"
)

type healthTestPool struct{ err error }

func (p healthTestPool) QueryRow(context.Context, string, ...any) pgx.Row {
	return healthTestRow{err: p.err}
}

type healthTestRow struct{ err error }

func (r healthTestRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	if len(dest) != 1 {
		return errors.New("unexpected health query result")
	}
	value, ok := dest[0].(*int)
	if !ok {
		return errors.New("unexpected health query destination")
	}
	*value = 1
	return nil
}

func TestHealthzDataDirectory(t *testing.T) {
	cases := []struct {
		name       string
		dirOK      bool
		dbOK       bool
		wantStatus int
	}{
		{name: "directory and database healthy", dirOK: true, dbOK: true, wantStatus: http.StatusOK},
		{name: "directory invalid", dirOK: false, dbOK: true, wantStatus: http.StatusServiceUnavailable},
		{name: "database unavailable", dirOK: true, dbOK: false, wantStatus: http.StatusServiceUnavailable},
		{name: "both unavailable", dirOK: false, dbOK: false, wantStatus: http.StatusServiceUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dataDir := filepath.Join(root, "volume")
			if tc.dirOK {
				if err := os.Mkdir(dataDir, 0o700); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(dataDir, []byte("fixture"), 0o600); err != nil {
				t.Fatal(err)
			}

			var queryErr error
			if !tc.dbOK {
				queryErr = errors.New("database unavailable")
			}
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
			healthzAt(healthTestPool{err: queryErr}, dataDir).ServeHTTP(recorder, request)
			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", recorder.Code, tc.wantStatus)
			}
			var got health
			if err := json.NewDecoder(recorder.Body).Decode(&got); err != nil {
				t.Fatal(err)
			}
			if got.DataDirWritable != tc.dirOK || got.DatabaseOK != tc.dbOK {
				t.Fatalf("health flags = directory:%t database:%t, want directory:%t database:%t", got.DataDirWritable, got.DatabaseOK, tc.dirOK, tc.dbOK)
			}
			wantStatus := "ok"
			if !tc.dirOK || !tc.dbOK {
				wantStatus = "degraded"
			}
			if got.Status != wantStatus {
				t.Fatalf("health status = %q, want %q", got.Status, wantStatus)
			}
			if strings.Contains(recorder.Body.String(), dataDir) {
				t.Fatal("health response exposed the local data directory")
			}
			if tc.dirOK {
				entries, err := os.ReadDir(dataDir)
				if err != nil {
					t.Fatal(err)
				}
				if len(entries) != 0 {
					t.Fatalf("health probe left %d files in the data directory", len(entries))
				}
			}
		})
	}
}

func TestParseGoKindsPush(t *testing.T) {
	kinds, err := parseGoKinds("push")
	if err != nil || len(kinds) != 1 || kinds[0] != "push" {
		t.Fatalf("parseGoKinds(push) = %v, %v", kinds, err)
	}
	if goIntervals["push"] != 1 {
		t.Fatalf("push interval %d, want 1 minute", goIntervals["push"])
	}
}

func TestParseGoKindsDeadlines(t *testing.T) {
	kinds, err := parseGoKinds("submit, deadlines")
	if err != nil || len(kinds) != 2 || kinds[1] != "deadlines" {
		t.Fatalf("parseGoKinds(submit, deadlines) = %v, %v", kinds, err)
	}
	if goIntervals["deadlines"] != 30 {
		t.Fatalf("deadlines interval %d, want 30 minutes", goIntervals["deadlines"])
	}
}

func TestWrapSetsHardenHeaders(t *testing.T) {
	m := &metrics{counts: map[key]int64{}}
	h := m.wrap("/test", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("ok"))
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))
	for _, hv := range hardenHeaders {
		if got := rec.Header().Get(hv[0]); got != hv[1] {
			t.Errorf("%s = %q, want %q", hv[0], got, hv[1])
		}
	}
}

func TestWrapRouteHeaderWins(t *testing.T) {
	m := &metrics{counts: map[key]int64{}}
	h := m.wrap("/test", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Write([]byte("ok"))
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
}

func TestCSPMatchesPython(t *testing.T) {
	src, err := os.ReadFile("../../../App/app/main.py")
	if err != nil {
		t.Fatalf("read main.py: %v", err)
	}
	const want = "default-src 'self'; base-uri 'self'; object-src 'none'; frame-ancestors 'none'; "
	if !strings.Contains(string(src), want) {
		t.Fatalf("App/app/main.py no longer contains the CSP prefix %q; update hardenHeaders too", want)
	}
}

func TestLaneKindsDisjoint(t *testing.T) {
	filing := filingHandlers(nil)
	for k := range jobHandlers(nil) {
		if _, ok := filing[k]; ok {
			t.Errorf("kind %q is in both register_jobs.go and register_filing.go", k)
		}
	}
}

func TestEveryHandlerHasInterval(t *testing.T) {
	handlers := goHandlers(nil)
	for k := range handlers {
		if goIntervals[k] <= 0 {
			t.Errorf("handler %q has no interval > 0", k)
		}
	}
	for k := range goIntervals {
		if _, ok := handlers[k]; !ok {
			t.Errorf("interval %q has no handler", k)
		}
	}
}

func TestRoutesRegisterOnce(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("a route pattern is registered twice: %v", r)
		}
	}()
	newMux(&metrics{counts: map[key]int64{}}, nil)
}

func TestDuplicateRouteFails(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("registering a pattern twice must panic")
		}
	}()
	mux := http.NewServeMux()
	mux.Handle("GET /twice", http.NotFoundHandler())
	mux.Handle("GET /twice", http.NotFoundHandler())
}

func TestDuplicateJobKindFails(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("registerJob with an existing kind must panic")
		}
	}()
	registerJob("push", 1, func(*pgxpool.Pool) jobs.Handler { return nil })
}

// TestCatchAllBrandedErrors runs the real mux with a nil pool, so any database
// lookup on an error page would panic. Guest and host paths, 404 and 405, HTML
// and non-HTML clients, and two guest languages.
func TestCatchAllBrandedErrors(t *testing.T) {
	full := newMux(&metrics{counts: map[key]int64{}}, nil)
	// The full mux sends every /l/ subtree to the guest picker, so the guest
	// branch of notFound runs on a mux with no guest routes and one dummy GET
	// route, which gives Allow.
	guestOnly := http.NewServeMux()
	guestOnly.Handle("GET /l/{token}/{rest...}", http.NotFoundHandler())
	guestOnly.Handle("/", notFound(guestOnly))
	cases := []struct {
		name, method, path, accept, acceptLang string
		status                                 int
		wantBody, wantAllow                    string
	}{
		{"guest 404 html cs", http.MethodGet, "/l", "text/html", "cs", http.StatusNotFound, `lang="cs"`, ""},
		{"guest 404 html en", http.MethodGet, "/l", "text/html", "en", http.StatusNotFound, `lang="en"`, ""},
		{"guest 404 plain", http.MethodGet, "/l", "", "", http.StatusNotFound, "404 page not found", ""},
		{"guest 405 html", http.MethodDelete, "/l/synthetic-token/7", "text/html", "cs", http.StatusMethodNotAllowed, `lang="cs"`, "GET"},
		{"guest 405 plain", http.MethodDelete, "/l/synthetic-token/7", "", "", http.StatusMethodNotAllowed, "", "GET"},
		{"host 404 html", http.MethodGet, "/nope/synthetic", "text/html", "", http.StatusNotFound, "Page not found", ""},
		{"host 405 html", http.MethodPost, "/payments", "text/html", "", http.StatusMethodNotAllowed, "Page not found", "GET"},
		{"host 405 plain", http.MethodPost, "/payments", "", "", http.StatusMethodNotAllowed, "", "GET"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(c.method, c.path, nil)
			if c.accept != "" {
				req.Header.Set("Accept", c.accept)
			}
			if c.acceptLang != "" {
				req.Header.Set("Accept-Language", c.acceptLang)
			}
			mux := full
			if strings.HasPrefix(c.path, "/l") {
				mux = guestOnly
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != c.status {
				t.Fatalf("status %d, want %d", rec.Code, c.status)
			}
			if c.wantAllow != "" && !strings.Contains(rec.Header().Get("Allow"), c.wantAllow) {
				t.Fatalf("Allow %q, want %s", rec.Header().Get("Allow"), c.wantAllow)
			}
			if c.accept == "" && rec.Header().Get("Content-Type") == "text/html; charset=utf-8" {
				t.Fatal("non-HTML client got an HTML error page")
			}
			if c.wantBody != "" && !strings.Contains(rec.Body.String(), c.wantBody) {
				t.Fatalf("body missing %q: %q", c.wantBody, rec.Body.String())
			}
		})
	}
}

func TestWrapSetsServerTimingHeader(t *testing.T) {
	m := &metrics{counts: map[key]int64{}}

	t.Run("with body and phase timings", func(t *testing.T) {
		h := m.wrap("/reservations", func(w http.ResponseWriter, r *http.Request) {
			rt := hostweb.TimingFromContext(r.Context())
			rt.AddShell(3500 * time.Microsecond)
			rt.AddRender(1200 * time.Microsecond)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/reservations?email=host@example.com&token=secret", nil)
		h.ServeHTTP(rec, req)

		st := rec.Header().Get("Server-Timing")
		if !strings.Contains(st, "app;dur=") {
			t.Fatalf("Server-Timing = %q, want app;dur=", st)
		}
		if !strings.Contains(st, "shell;dur=3.5") || !strings.Contains(st, "render;dur=1.2") {
			t.Fatalf("Server-Timing = %q, want shell and render durations", st)
		}
		if strings.Contains(st, "host@example.com") || strings.Contains(st, "secret") {
			t.Fatalf("Server-Timing leaked PII/query: %q", st)
		}
	})

	t.Run("empty response without explicit WriteHeader", func(t *testing.T) {
		h := m.wrap("/empty", func(http.ResponseWriter, *http.Request) {})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/empty", nil))
		if st := rec.Header().Get("Server-Timing"); !strings.HasPrefix(st, "app;dur=") {
			t.Fatalf("Server-Timing = %q, want app;dur=", st)
		}
	})
}

func TestWrapSlowRequestLogsSafeFields(t *testing.T) {
	m := &metrics{counts: map[key]int64{}}
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))

	fast := m.wrapWith("/fast", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}, logger)
	fast.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/fast?secret=123", nil))
	fastLog := buf.String()
	if strings.Contains(fastLog, `"msg":"slow_request"`) {
		t.Fatalf("fast request logged slow_request unexpectedly: %s", fastLog)
	}
	if strings.Contains(fastLog, "secret=123") {
		t.Fatalf("fast request log leaked query string: %s", fastLog)
	}
	buf.Reset()

	slow := m.wrapWith("/reservations/{id}", func(w http.ResponseWriter, r *http.Request) {
		hostweb.TimingFromContext(r.Context()).AddShell(5 * time.Millisecond)
		time.Sleep(slowRequestThreshold + 10*time.Millisecond)
		w.WriteHeader(http.StatusCreated)
	}, logger)
	req := httptest.NewRequest(http.MethodPost, "/reservations/42?email=guest@example.com&token=abc", nil)
	req.AddCookie(&http.Cookie{Name: "ubyhost_session", Value: "supersecretcookie"})
	slow.ServeHTTP(httptest.NewRecorder(), req)

	logLine := buf.String()
	if !strings.Contains(logLine, `"msg":"slow_request"`) {
		t.Fatalf("expected slow_request log, got: %s", logLine)
	}
	for _, want := range []string{`"method":"POST"`, `"route":"/reservations/{id}"`, `"status":201`, `"dur_ms":`, `"shell_ms":`} {
		if !strings.Contains(logLine, want) {
			t.Errorf("slow_request log missing %s: %s", want, logLine)
		}
	}
	for _, forbidden := range []string{"guest@example.com", "token=abc", "supersecretcookie", "/reservations/42"} {
		if strings.Contains(logLine, forbidden) {
			t.Errorf("slow_request log leaked %q: %s", forbidden, logLine)
		}
	}
}

func TestPoolSizingDefaultsAndOverrides(t *testing.T) {
	emptyEnv := func(string) string { return "" }
	ws := webPoolSizing(emptyEnv)
	bs := bgPoolSizing(emptyEnv)
	if ws.maxConns != 14 || ws.minConns != 2 {
		t.Fatalf("default web sizing = %+v, want max=14 min=2", ws)
	}
	if bs.maxConns != 4 || bs.minConns != 0 {
		t.Fatalf("default bg sizing = %+v, want max=4 min=0", bs)
	}
	if ws.maxConns+bs.maxConns != 18 {
		t.Fatalf("total default max conns = %d, want 18", ws.maxConns+bs.maxConns)
	}

	cfg, err := newPoolConfig("postgres://user:pass@localhost:5432/ubyhost", ws)
	if err != nil {
		t.Fatalf("newPoolConfig failed: %v", err)
	}
	if cfg.MaxConns != 14 || cfg.MinConns != 2 {
		t.Fatalf("cfg = max %d min %d, want 14/2", cfg.MaxConns, cfg.MinConns)
	}
	if cfg.MaxConnIdleTime != 15*time.Minute || cfg.MaxConnLifetime != time.Hour {
		t.Fatalf("cfg lifetimes = idle %v life %v", cfg.MaxConnIdleTime, cfg.MaxConnLifetime)
	}

	// Clamp MinConns <= MaxConns when GO_DB_MAX_CONNS=1, and clamp upper bounds.
	envLow := func(k string) string {
		if k == "GO_DB_MAX_CONNS" {
			return "1"
		}
		if k == "GO_BG_DB_MAX_CONNS" {
			return "999"
		}
		return ""
	}
	wsLow := webPoolSizing(envLow)
	bsHigh := bgPoolSizing(envLow)
	if wsLow.maxConns != 1 || wsLow.minConns != 1 {
		t.Fatalf("clamped web sizing = %+v, want max=1 min=1", wsLow)
	}
	if bsHigh.maxConns != 20 {
		t.Fatalf("clamped bg sizing = %+v, want max=20", bsHigh)
	}

	// Invalid values fall back to safe defaults.
	envBad := func(string) string { return "not-a-number" }
	if got := webPoolSizing(envBad); got.maxConns != 14 || got.minConns != 2 {
		t.Fatalf("invalid env web sizing = %+v, want defaults", got)
	}
}
