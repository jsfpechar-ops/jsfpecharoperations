// Package watchdog implements the T4 independent in-process deadline and
// queue-stall watchdog.
//
// It runs on its own ticker independent of the Postgres job queue, checks
// oldest due job age and UbyPort at-risk deadlines, escalates via direct AWS
// SES (bypassing email_outbox) plus heartbeat /fail pings, and exports
// Prometheus gauges for Grafana Cloud alerting. Zero guest PII is ever read or
// sent.
package watchdog

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	DefaultInterval       = 5 * time.Minute
	DefaultStallThreshold = 20 * time.Minute
	DefaultAlertCooldown  = 60 * time.Minute
)

// Config controls the deadline and queue-stall watchdog.
type Config struct {
	Enabled        bool
	Interval       time.Duration
	StallThreshold time.Duration
	AlertCooldown  time.Duration
	OperatorEmail  string
	HeartbeatURL   string
	Deployment     string
}

// ConfigFromEnv builds Config using existing UbyHost environment variables
// (UBYHOST_OPERATOR_EMAIL, UBYHOST_ADMIN_EMAIL, UBYHOST_HEARTBEAT_URL,
// UBYHOST_DEPLOYMENT) plus optional WATCHDOG_* overrides.
func ConfigFromEnv(getenv func(string) string) Config {
	enabled := true
	switch strings.ToLower(strings.TrimSpace(getenv("WATCHDOG_ENABLED"))) {
	case "0", "false", "no", "off":
		enabled = false
	}
	interval := parseSeconds(getenv("WATCHDOG_INTERVAL_SECONDS"), DefaultInterval, 15*time.Second, time.Hour)
	stall := parseSeconds(getenv("WATCHDOG_STALL_SECONDS"), DefaultStallThreshold, time.Minute, 6*time.Hour)
	cooldown := parseSeconds(getenv("WATCHDOG_COOLDOWN_SECONDS"), DefaultAlertCooldown, 5*time.Minute, 24*time.Hour)

	opEmail := strings.TrimSpace(getenv("UBYHOST_OPERATOR_EMAIL"))
	if opEmail == "" {
		opEmail = strings.TrimSpace(getenv("UBYHOST_ADMIN_EMAIL"))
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

// ProbeResult is the zero-PII operational snapshot produced by one check pass.
type ProbeResult struct {
	OldestDueJobAgeSeconds      float64
	AtRiskStays                 int
	StalledProperties           int
	ActionableStalledProperties int
}

// Snapshot is the thread-safe Prometheus view of Monitor state.
type Snapshot struct {
	LastOKUnix                  int64
	LastRunUnix                 int64
	OldestDueJobAgeSeconds      float64
	AtRiskStays                 int
	StalledProperties           int
	ActionableStalledProperties int
	QueueStalled                bool
	ErrorsTotal                 int64
	DirectAlertsTotal           int64
}

// Monitor runs periodic deadline and queue-stall checks.
type Monitor struct {
	Pool      *pgxpool.Pool
	Cfg       Config
	LookupEnv func(string) (string, bool)
	Getenv    func(string) string
	Now       func() time.Time

	Probe    func(ctx context.Context, at time.Time) (ProbeResult, error)
	SendMail func(ctx context.Context, to, subject, body string) error
	PingFail func(ctx context.Context, failURL string)

	mu            sync.Mutex
	snap          Snapshot
	lastAlertSent time.Time
}

func (m *Monitor) now() time.Time {
	if m.Now != nil {
		return m.Now().UTC()
	}
	return time.Now().UTC()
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

// Snapshot returns a copy of the latest watchdog gauges.
func (m *Monitor) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snap
}

// RunOnce executes one watchdog check pass and escalates if stalled.
func (m *Monitor) RunOnce(ctx context.Context) error {
	at := m.now()
	probeFn := m.Probe
	if probeFn == nil {
		probeFn = m.probePostgres
	}
	res, err := probeFn(ctx, at)
	if err != nil {
		m.mu.Lock()
		m.snap.LastRunUnix = at.Unix()
		m.snap.ErrorsTotal++
		m.mu.Unlock()
		slog.Warn("watchdog probe failed", "err", err)
		return err
	}

	stalled := res.OldestDueJobAgeSeconds >= m.Cfg.StallThreshold.Seconds()
	shouldAlert := stalled || res.ActionableStalledProperties > 0

	var sendDirect bool
	m.mu.Lock()
	m.snap.LastRunUnix = at.Unix()
	m.snap.LastOKUnix = at.Unix()
	m.snap.OldestDueJobAgeSeconds = res.OldestDueJobAgeSeconds
	m.snap.AtRiskStays = res.AtRiskStays
	m.snap.StalledProperties = res.StalledProperties
	m.snap.ActionableStalledProperties = res.ActionableStalledProperties
	m.snap.QueueStalled = stalled
	if shouldAlert && m.Cfg.OperatorEmail != "" {
		if m.lastAlertSent.IsZero() || at.Sub(m.lastAlertSent) >= m.Cfg.AlertCooldown {
			sendDirect = true
		}
	}
	m.mu.Unlock()

	if shouldAlert && m.Cfg.HeartbeatURL != "" {
		failURL := strings.TrimRight(m.Cfg.HeartbeatURL, "/") + "/fail"
		if m.PingFail != nil {
			m.PingFail(ctx, failURL)
		} else {
			pingURL(ctx, failURL)
		}
	}

	if sendDirect {
		subj := fmt.Sprintf("[UbyHost %s] Deadline watchdog alert: queue_stalled=%v actionable_stalled=%d at_risk=%d",
			m.Cfg.Deployment, stalled, res.ActionableStalledProperties, res.AtRiskStays)
		body := fmt.Sprintf(
			"UbyHost T4 deadline watchdog detected a potential stall.\n\n"+
				"Deployment: %s\nChecked (UTC): %s\nOldest due job age: %.0fs (threshold %.0fs)\n"+
				"At-risk UbyPort stays (<=24h / overdue): %d\n"+
				"Actionable stalled properties (failed send / auto-send bug): %d (total stalled: %d)\n\n"+
				"This alert was sent directly via SES bypassing email_outbox. Zero guest PII is included.\n",
			m.Cfg.Deployment, at.Format(time.RFC3339),
			res.OldestDueJobAgeSeconds, m.Cfg.StallThreshold.Seconds(),
			res.AtRiskStays, res.ActionableStalledProperties, res.StalledProperties,
		)
		sendFn := m.SendMail
		if sendFn == nil {
			sendFn = m.deliverDirect
		}
		if merr := sendFn(ctx, m.Cfg.OperatorEmail, subj, body); merr != nil {
			slog.Error("watchdog direct SES alert failed", "err", merr)
		} else {
			m.mu.Lock()
			m.lastAlertSent = at
			m.snap.DirectAlertsTotal++
			m.mu.Unlock()
		}
	}
	return nil
}

// Run ticks until ctx is cancelled, executing one immediate check on startup.
func (m *Monitor) Run(ctx context.Context) {
	interval := m.Cfg.Interval
	if interval <= 0 {
		interval = DefaultInterval
	}
	_ = m.RunOnce(ctx)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_ = m.RunOnce(ctx)
		}
	}
}

// PrometheusText renders watchdog metrics in Prometheus exposition format.
func (m *Monitor) PrometheusText() string {
	s := m.Snapshot()
	stalled := 0
	if s.QueueStalled {
		stalled = 1
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# HELP ubyhost_watchdog_last_ok_timestamp_seconds Unix timestamp of last successful watchdog pass.\n# TYPE ubyhost_watchdog_last_ok_timestamp_seconds gauge\nubyhost_watchdog_last_ok_timestamp_seconds %d\n", s.LastOKUnix)
	fmt.Fprintf(&b, "# HELP ubyhost_watchdog_oldest_due_job_age_seconds Age in seconds of oldest due pending job.\n# TYPE ubyhost_watchdog_oldest_due_job_age_seconds gauge\nubyhost_watchdog_oldest_due_job_age_seconds %.0f\n", s.OldestDueJobAgeSeconds)
	fmt.Fprintf(&b, "# HELP ubyhost_watchdog_at_risk_stays Foreign stays with <=24h or overdue UbyPort deadline.\n# TYPE ubyhost_watchdog_at_risk_stays gauge\nubyhost_watchdog_at_risk_stays %d\n", s.AtRiskStays)
	fmt.Fprintf(&b, "# HELP ubyhost_watchdog_stalled_properties Properties with stalled UbyPort filings.\n# TYPE ubyhost_watchdog_stalled_properties gauge\nubyhost_watchdog_stalled_properties %d\n", s.StalledProperties)
	fmt.Fprintf(&b, "# HELP ubyhost_watchdog_actionable_stalled_properties Properties with failed UbyPort sends or unsent complete auto-filing guests.\n# TYPE ubyhost_watchdog_actionable_stalled_properties gauge\nubyhost_watchdog_actionable_stalled_properties %d\n", s.ActionableStalledProperties)
	fmt.Fprintf(&b, "# HELP ubyhost_watchdog_queue_stalled 1 when oldest due job exceeds stall threshold.\n# TYPE ubyhost_watchdog_queue_stalled gauge\nubyhost_watchdog_queue_stalled %d\n", stalled)
	fmt.Fprintf(&b, "# HELP ubyhost_watchdog_errors_total Count of failed watchdog probe passes.\n# TYPE ubyhost_watchdog_errors_total counter\nubyhost_watchdog_errors_total %d\n", s.ErrorsTotal)
	fmt.Fprintf(&b, "# HELP ubyhost_watchdog_direct_alerts_total Count of direct SES escalation alerts sent.\n# TYPE ubyhost_watchdog_direct_alerts_total counter\nubyhost_watchdog_direct_alerts_total %d\n", s.DirectAlertsTotal)
	return b.String()
}

// ServeMetrics writes Prometheus text for GET /watchdog/metrics.
func (m *Monitor) ServeMetrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(m.PrometheusText()))
}
