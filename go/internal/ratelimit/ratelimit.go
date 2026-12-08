// Package ratelimit provides an in-memory, stdlib-only per-IP token-bucket
// middleware to protect against general request floods without hitting Postgres.
package ratelimit

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/clientip"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
)

const (
	DefaultRPS       = 20.0
	DefaultBurst     = 60
	defaultIdleTTL   = 5 * time.Minute
	defaultSweepStep = 1 * time.Minute
	defaultMaxKeys   = 10000
)

// Config controls the global per-IP token bucket.
type Config struct {
	RPS       float64
	Burst     int
	IdleTTL   time.Duration
	SweepStep time.Duration
	MaxKeys   int
}

// ConfigFromEnv reads UBYHOST_GLOBAL_RATE_LIMIT_RPS and
// UBYHOST_GLOBAL_RATE_LIMIT_BURST. Setting RPS <= 0 disables the limiter.
func ConfigFromEnv(getenv func(string) string) Config {
	cfg := Config{
		RPS:       DefaultRPS,
		Burst:     DefaultBurst,
		IdleTTL:   defaultIdleTTL,
		SweepStep: defaultSweepStep,
		MaxKeys:   defaultMaxKeys,
	}
	if getenv == nil {
		return cfg
	}
	if raw := strings.TrimSpace(getenv("UBYHOST_GLOBAL_RATE_LIMIT_RPS")); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			cfg.RPS = v
		}
	}
	if raw := strings.TrimSpace(getenv("UBYHOST_GLOBAL_RATE_LIMIT_BURST")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			cfg.Burst = v
		}
	}
	return cfg
}

type bucket struct {
	tokens   float64
	lastSeen time.Time
}

// Limiter enforces a per-IP token bucket in memory with bounded map size.
type Limiter struct {
	cfg    Config
	getenv func(string) string
	now    func() time.Time

	mu        sync.Mutex
	buckets   map[string]*bucket
	lastSweep time.Time
}

// New allocates a Limiter. If cfg.RPS <= 0, Middleware is a pass-through.
func New(cfg Config, getenv func(string) string) *Limiter {
	if cfg.Burst <= 0 {
		cfg.Burst = DefaultBurst
	}
	if cfg.IdleTTL <= 0 {
		cfg.IdleTTL = defaultIdleTTL
	}
	if cfg.SweepStep <= 0 {
		cfg.SweepStep = defaultSweepStep
	}
	if cfg.MaxKeys <= 0 {
		cfg.MaxKeys = defaultMaxKeys
	}
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	return &Limiter{
		cfg:     cfg,
		getenv:  getenv,
		now:     time.Now,
		buckets: make(map[string]*bucket),
	}
}

// Allow reports whether one request for key is permitted at the current time.
func (l *Limiter) Allow(key string) bool {
	if l == nil || l.cfg.RPS <= 0 {
		return true
	}
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.lastSweep.IsZero() {
		l.lastSweep = now
	} else if now.Sub(l.lastSweep) >= l.cfg.SweepStep {
		l.sweepLocked(now)
	}

	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= l.cfg.MaxKeys {
			l.sweepLocked(now)
			if len(l.buckets) >= l.cfg.MaxKeys {
				l.evictOldestLocked()
			}
		}
		l.buckets[key] = &bucket{
			tokens:   float64(l.cfg.Burst) - 1,
			lastSeen: now,
		}
		return true
	}

	elapsed := now.Sub(b.lastSeen).Seconds()
	if elapsed > 0 {
		b.tokens += elapsed * l.cfg.RPS
		if max := float64(l.cfg.Burst); b.tokens > max {
			b.tokens = max
		}
	}
	b.lastSeen = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

func (l *Limiter) sweepLocked(now time.Time) {
	cutoff := now.Add(-l.cfg.IdleTTL)
	for k, b := range l.buckets {
		if b.lastSeen.Before(cutoff) {
			delete(l.buckets, k)
		}
	}
	l.lastSweep = now
}

func (l *Limiter) evictOldestLocked() {
	var oldestKey string
	var oldestTime time.Time
	for k, b := range l.buckets {
		if oldestKey == "" || b.lastSeen.Before(oldestTime) {
			oldestKey = k
			oldestTime = b.lastSeen
		}
	}
	if oldestKey != "" {
		delete(l.buckets, oldestKey)
	}
}

func exemptPath(path string) bool {
	return path == "/healthz" ||
		path == "/metrics" ||
		path == "/watchdog/metrics" ||
		strings.HasPrefix(path, "/static/")
}

// Middleware rate-limits incoming requests per client IP, skipping health,
// metrics, and static assets.
func (l *Limiter) Middleware(next http.Handler) http.Handler {
	if l == nil || l.cfg.RPS <= 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if exemptPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		key := clientip.Host(r, l.getenv)
		if key == "" {
			key = clientip.Unidentified
		}
		if !l.Allow(key) {
			slog.WarnContext(r.Context(), "global_rate_limit", "method", r.Method)
			w.Header().Set("Retry-After", "1")
			if hostweb.WantsHTML(r) {
				hostweb.ErrorHTML(w, r, http.StatusTooManyRequests)
				return
			}
			http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}
