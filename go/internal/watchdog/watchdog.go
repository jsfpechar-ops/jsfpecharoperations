// Package watchdog implements the in-process deadline and queue-stall monitor
// (plan T4 in docs/plans/autopilot-agentic.md).
//
// It runs on its own timer inside ubyhost-web — never scheduled through the
// Postgres job queue — so a stalled job worker or email_outbox backlog cannot
// suppress statutory police-deadline alarms. It queries PostgreSQL directly,
// exposes Prometheus gauges for Grafana alerting, and escalates via direct SES
// (bypassing email_outbox) plus the dead-man /fail ping when the queue stalls
// while reportable stays are at risk.
package watchdog

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/calendar"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/jobs"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mail"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ubyport"
)

const (
	DefaultInterval       = 5 * time.Minute
	DefaultStallThreshold = 20 * time.Minute
	DefaultAlertCooldown  = 60 * time.Minute
	defaultPassTimeout    = 30 * time.Second
)

// Config controls the in-process watchdog cadence and escalation thresholds.
type Config struct {
	Enabled        bool
	Interval       time.Duration
	StallThreshold time.Duration
	AlertCooldown  time.Duration
	OperatorEmail  string
	HeartbeatURL   string
	Deployment     string
}

// ConfigFromEnv builds Config from environment variables. Enabled defaults to
// true so every production Go server monitors its own queue health unless
// explicitly switched off via UBYHOST_WATCHDOG_ENABLED=0.
func ConfigFromEnv(getenv func(string) string) Config {
	enabled := true
	switch strings.ToLower(strings.TrimSpace(getenv("UBYHOST_WATCHDOG_ENABLED"))) {
	case "0", "false", "no", "off":
		enabled = false
	}
	interval := parseSeconds(getenv("UBYHOST_WATCHDOG_INTERVAL_SECONDS"), DefaultInterval, 15*time.Second, time.Hour)
	stall := parseSeconds(getenv("UBYHOST_WATCHDOG_STALL_SECONDS"), DefaultStallThreshold, time.Minute, 6*time.Hour)
	cooldown := parseSeconds(getenv("UBYHOST_WATCHDOG_COOLDOWN_SECONDS"), DefaultAlertCooldown, 5*time.Minute, 24*time.Hour)

	opEmail := strings.TrimSpace(getenv("UBYHOST_OPERATOR_ALERT_EMAIL"))
	if opEmail == "" {
		opEmail = strings.TrimSpace(getenv("UBYHOST_OPERATOR_EMAIL"))
	}
	dep := strings.TrimSpace(getenv("UBYHOST_DEPLOYMENT"))
	if dep == "" {
		dep = "local"
	}
	return Config{
		Enabled:        enabled,
		Interval:       interval,
		StallThreshold: stall,
		AlertCooldown:  cooldown,
		OperatorEmail:  opEmail,
		HeartbeatURL:   strings.TrimSpace(getenv("UBYHOST_HEARTBEAT_URL")),
		Deployment:     dep,
	}
}

func parseSeconds(raw string, def, minVal, maxVal time.Duration) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	d := time.Duration(n) * time.Second
	if d < minVal {
		return minVal
	}
	if d > maxVal {
		return maxVal
	}
	return d
}

// ProbeResult is the point-in-time DB state read by one watchdog pass.
type ProbeResult struct {
	OldestDueJobAgeSeconds float64
	AtRiskStays            int
	StalledProperties      int
}

// Snapshot holds thread-safe Prometheus gauge and counter values.
type Snapshot struct {
	LastOKUnix             int64
	LastRunUnix            int64
	OldestDueJobAgeSeconds float64
	AtRiskStays            int
	StalledProperties      int
	QueueStalled           bool
	ErrorsTotal            int64
	DirectAlertsTotal      int64
}

// Monitor executes periodic direct-DB checks and serves Prometheus metrics.
type Monitor struct {
	Pool      *pgxpool.Pool
	Cfg       Config
	LookupEnv func(string) (string, bool)
	Getenv    func(string) string
	Now       func() time.Time

	// Injectable hooks for tests; nil uses production Postgres / direct SES / heartbeat.
	Probe    func(ctx context.Context, at time.Time) (ProbeResult, error)
	SendMail func(ctx context.Context, to, subject, body string) error
	PingFail func(ctx context.Context, failURL string)

	mu          sync.RWMutex
	snap        Snapshot
	lastAlertAt time.Time
}

func (m *Monitor) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Monitor) lookupEnv(k string) (string, bool) {
	if m.LookupEnv != nil {
		return m.LookupEnv(k)
	}
	if m.Getenv != nil {
		v := m.Getenv(k)
		return v, v != ""
	}
	return "", false
}

// Snapshot returns the most recent metrics snapshot safely.
func (m *Monitor) Snapshot() Snapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.snap
}

// RunOnce performs one direct DB pass, updates metrics, and escalates on a
// stalled queue with at-risk or stalled police filings.
func (m *Monitor) RunOnce(ctx context.Context) error {
	passCtx, cancel := context.WithTimeout(ctx, defaultPassTimeout)
	defer cancel()

	at := m.now().UTC()
	var res ProbeResult
	var err error
	if m.Probe != nil {
		res, err = m.Probe(passCtx, at)
	} else {
		res, err = m.probePostgres(passCtx, at)
	}

	m.mu.Lock()
	m.snap.LastRunUnix = at.Unix()
	if err != nil {
		m.snap.ErrorsTotal++
		m.mu.Unlock()
		slog.Error("deadline watchdog probe failed", "err", err)
		return err
	}
	stalled := res.OldestDueJobAgeSeconds >= m.Cfg.StallThreshold.Seconds()
	m.snap.LastOKUnix = at.Unix()
	m.snap.OldestDueJobAgeSeconds = res.OldestDueJobAgeSeconds
	m.snap.AtRiskStays = res.AtRiskStays
	m.snap.StalledProperties = res.StalledProperties
	m.snap.QueueStalled = stalled
	needEscalate := stalled && (res.AtRiskStays > 0 || res.StalledProperties > 0)
	cooldownOK := m.lastAlertAt.IsZero() || at.Sub(m.lastAlertAt) >= m.Cfg.AlertCooldown
	m.mu.Unlock()

	if !needEscalate {
		return nil
	}

	slog.Error("deadline watchdog detected stalled queue with at-risk filings",
		"oldest_due_job_age_s", int(res.OldestDueJobAgeSeconds),
		"at_risk_stays", res.AtRiskStays,
		"stalled_properties", res.StalledProperties,
	)

	if m.Cfg.HeartbeatURL != "" {
		failURL := strings.TrimRight(m.Cfg.HeartbeatURL, "/") + "/fail"
		if m.PingFail != nil {
			m.PingFail(passCtx, failURL)
		} else {
			jobs.Ping(passCtx, failURL, "deadline_watchdog")
		}
	}

	if m.Cfg.OperatorEmail == "" || !cooldownOK {
		return nil
	}

	subj := fmt.Sprintf("[UbyHost %s] Queue stalled (%dm) with %d at-risk stays",
		m.Cfg.Deployment, int(res.OldestDueJobAgeSeconds/60), res.AtRiskStays)
	body := fmt.Sprintf(
		"UbyHost in-process deadline watchdog detected a stalled background queue.\n\n"+
			"Deployment: %s\n"+
			"Oldest due job age: %d seconds (threshold: %d seconds)\n"+
			"At-risk stays (<24h to statutory UbyPort deadline): %d\n"+
			"Stalled properties: %d\n"+
			"Checked at (UTC): %s\n\n"+
			"This alert bypassed email_outbox via direct SES. Check ubyhost-go logs and Postgres job table immediately.\n",
		m.Cfg.Deployment,
		int(res.OldestDueJobAgeSeconds),
		int(m.Cfg.StallThreshold.Seconds()),
		res.AtRiskStays,
		res.StalledProperties,
		at.Format(time.RFC3339),
	)

	sendErr := m.deliverDirect(passCtx, m.Cfg.OperatorEmail, subj, body)
	if sendErr != nil {
		slog.Error("deadline watchdog direct SES escalation failed", "err", sendErr)
		return sendErr
	}
	m.mu.Lock()
	m.lastAlertAt = at
	m.snap.DirectAlertsTotal++
	m.mu.Unlock()
	return nil
}

func (m *Monitor) deliverDirect(ctx context.Context, to, subject, body string) error {
	if m.SendMail != nil {
		return m.SendMail(ctx, to, subject, body)
	}
	if m.Getenv == nil {
		return errors.New("watchdog: Getenv not configured for direct mail")
	}
	cfg, err := mail.ConfigFromEnv(m.Getenv)
	if err != nil {
		return err
	}
	_, err = cfg.SendDirect(ctx, to, subject, body)
	return err
}

func (m *Monitor) probePostgres(ctx context.Context, at time.Time) (ProbeResult, error) {
	if m.Pool == nil {
		return ProbeResult{}, errors.New("watchdog: database pool is nil")
	}
	var out ProbeResult
	nowISO := at.UTC().Truncate(time.Second).Format("2006-01-02T15:04:05") + "+00:00"
	var oldestRunAt *string
	err := m.Pool.QueryRow(ctx,
		`SELECT MIN(run_at) FROM job WHERE done_at IS NULL AND dead_at IS NULL AND run_at <= $1`,
		nowISO,
	).Scan(&oldestRunAt)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return ProbeResult{}, fmt.Errorf("watchdog oldest job query: %w", err)
	}
	if oldestRunAt != nil && *oldestRunAt != "" {
		if t, ok := ubyport.ParseStoredUTC(*oldestRunAt); ok && at.After(t) {
			out.OldestDueJobAgeSeconds = at.Sub(t).Seconds()
		}
	}

	atRisk, err := calendar.AtRiskStays(ctx, m.Pool, m.lookupEnv, at, false)
	if err != nil {
		return ProbeResult{}, fmt.Errorf("watchdog at-risk stays: %w", err)
	}
	out.AtRiskStays = len(atRisk)

	stalled, err := calendar.StalledProperties(ctx, m.Pool, at)
	if err != nil {
		return ProbeResult{}, fmt.Errorf("watchdog stalled properties: %w", err)
	}
	for _, p := range stalled {
		if p.Stalled > 0 {
			out.StalledProperties++
		}
	}
	return out, nil
}

// Run executes the watchdog loop on its own ticker until ctx is cancelled.
func (m *Monitor) Run(ctx context.Context) {
	interval := m.Cfg.Interval
	if interval <= 0 {
		interval = DefaultInterval
	}
	_ = m.RunOnce(ctx)
	tk := time.NewTicker(interval)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			_ = m.RunOnce(ctx)
		}
	}
}

// PrometheusText formats the current watchdog snapshot in Prometheus 0.0.4 text format.
func (m *Monitor) PrometheusText() string {
	s := m.Snapshot()
	stalledVal := 0
	if s.QueueStalled {
		stalledVal = 1
	}
	var b strings.Builder
	b.WriteString("# TYPE ubyhost_watchdog_last_ok_timestamp_seconds gauge\n")
	fmt.Fprintf(&b, "ubyhost_watchdog_last_ok_timestamp_seconds %d\n", s.LastOKUnix)
	b.WriteString("# TYPE ubyhost_watchdog_last_run_timestamp_seconds gauge\n")
	fmt.Fprintf(&b, "ubyhost_watchdog_last_run_timestamp_seconds %d\n", s.LastRunUnix)
	b.WriteString("# TYPE ubyhost_watchdog_oldest_due_job_age_seconds gauge\n")
	fmt.Fprintf(&b, "ubyhost_watchdog_oldest_due_job_age_seconds %.0f\n", s.OldestDueJobAgeSeconds)
	b.WriteString("# TYPE ubyhost_watchdog_at_risk_stays gauge\n")
	fmt.Fprintf(&b, "ubyhost_watchdog_at_risk_stays %d\n", s.AtRiskStays)
	b.WriteString("# TYPE ubyhost_watchdog_stalled_properties gauge\n")
	fmt.Fprintf(&b, "ubyhost_watchdog_stalled_properties %d\n", s.StalledProperties)
	b.WriteString("# TYPE ubyhost_watchdog_queue_stalled gauge\n")
	fmt.Fprintf(&b, "ubyhost_watchdog_queue_stalled %d\n", stalledVal)
	b.WriteString("# TYPE ubyhost_watchdog_errors_total counter\n")
	fmt.Fprintf(&b, "ubyhost_watchdog_errors_total %d\n", s.ErrorsTotal)
	b.WriteString("# TYPE ubyhost_watchdog_direct_alerts_total counter\n")
	fmt.Fprintf(&b, "ubyhost_watchdog_direct_alerts_total %d\n", s.DirectAlertsTotal)
	return b.String()
}

// ServeMetrics writes the watchdog Prometheus metrics.
func (m *Monitor) ServeMetrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = w.Write([]byte(m.PrometheusText()))
}
