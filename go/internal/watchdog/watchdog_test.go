package watchdog

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/jobs"
)

func TestMonitorHealthyAndStallEscalationWithCooldown(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	var probeRes ProbeResult
	var probeErr error
	var mails []string
	var failPings []string

	mon := &Monitor{
		Cfg: Config{
			Enabled:        true,
			Interval:       5 * time.Minute,
			StallThreshold: 20 * time.Minute,
			AlertCooldown:  60 * time.Minute,
			OperatorEmail:  "ops@ubyhost.cz",
			HeartbeatURL:   "https://hc.example.test/abc",
			Deployment:     "production",
		},
		Now: func() time.Time { return now },
		Probe: func(_ context.Context, _ time.Time) (ProbeResult, error) {
			return probeRes, probeErr
		},
		SendMail: func(_ context.Context, to, subject, body string) error {
			mails = append(mails, to+"|"+subject)
			if strings.Contains(body, "passport") {
				t.Errorf("watchdog alert body must never contain guest PII")
			}
			return nil
		},
		PingFail: func(_ context.Context, url string) {
			failPings = append(failPings, url)
		},
	}

	// 1. Healthy queue (even with non-actionable stalled properties): no mail, no fail ping.
	probeRes = ProbeResult{OldestDueJobAgeSeconds: 30, AtRiskStays: 2, StalledProperties: 2, ActionableStalledProperties: 0}
	if err := mon.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(mails) != 0 || len(failPings) != 0 {
		t.Fatalf("healthy pass with non-actionable stalls must not escalate: mails=%v pings=%v", mails, failPings)
	}
	if snap := mon.Snapshot(); snap.QueueStalled || snap.StalledProperties != 2 || snap.ActionableStalledProperties != 0 || snap.LastOKUnix != now.Unix() {
		t.Fatalf("unexpected healthy snapshot: %+v", snap)
	}

	// 2. Stalled queue with at-risk stays: sends direct SES + pings /fail.
	now = now.Add(5 * time.Minute)
	probeRes = ProbeResult{OldestDueJobAgeSeconds: 1800, AtRiskStays: 3, StalledProperties: 2, ActionableStalledProperties: 1}
	if err := mon.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(mails) != 1 {
		t.Fatalf("expected 1 direct SES alert, got %d", len(mails))
	}
	if len(failPings) != 1 || failPings[0] != "https://hc.example.test/abc/fail" {
		t.Fatalf("expected /fail ping, got %v", failPings)
	}

	// 3. Second stalled pass inside cooldown: pings /fail, does NOT spam SES.
	now = now.Add(10 * time.Minute)
	if err := mon.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(mails) != 1 {
		t.Fatalf("cooldown must suppress duplicate SES alert, got %d", len(mails))
	}

	// 4. After cooldown elapses: sends second alert.
	now = now.Add(65 * time.Minute)
	if err := mon.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(mails) != 2 {
		t.Fatalf("expected second alert after cooldown, got %d", len(mails))
	}

	// 5. DB probe error increments error counter without clearing LastOKUnix.
	probeErr = errors.New("connection refused")
	if err := mon.RunOnce(context.Background()); err == nil {
		t.Fatal("expected probe error")
	}
	snap := mon.Snapshot()
	if snap.ErrorsTotal != 1 || snap.DirectAlertsTotal != 2 {
		t.Fatalf("unexpected counters: %+v", snap)
	}

	// 6. Prometheus metrics endpoint renders expected gauges.
	rec := httptest.NewRecorder()
	mon.ServeMetrics(rec, httptest.NewRequest(http.MethodGet, "/watchdog/metrics", nil))
	body := rec.Body.String()
	for _, want := range []string{
		"ubyhost_watchdog_last_ok_timestamp_seconds ",
		"ubyhost_watchdog_oldest_due_job_age_seconds 1800",
		"ubyhost_watchdog_at_risk_stays 3",
		"ubyhost_watchdog_stalled_properties 2",
		"ubyhost_watchdog_actionable_stalled_properties 1",
		"ubyhost_watchdog_queue_stalled 1",
		"ubyhost_watchdog_errors_total 1",
		"ubyhost_watchdog_direct_alerts_total 2",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing metric %q in:\n%s", want, body)
		}
	}
}

func TestConfigFromEnvDefaultsAndOverrides(t *testing.T) {
	cfg := ConfigFromEnv(func(string) string { return "" })
	if !cfg.Enabled || cfg.Interval != DefaultInterval || cfg.StallThreshold != DefaultStallThreshold {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	env := map[string]string{
		"WATCHDOG_ENABLED":          "0",
		"WATCHDOG_INTERVAL_SECONDS": "60",
		"WATCHDOG_STALL_SECONDS":    "900",
		"UBYHOST_OPERATOR_EMAIL":    "ops@example.com",
	}
	cfg = ConfigFromEnv(func(k string) string { return env[k] })
	if cfg.Enabled || cfg.Interval != 60*time.Second || cfg.StallThreshold != 900*time.Second || cfg.OperatorEmail != "ops@example.com" {
		t.Fatalf("unexpected overrides: %+v", cfg)
	}
	// Falls back to UBYHOST_ADMIN_EMAIL if UBYHOST_OPERATOR_EMAIL is unset.
	cfg2 := ConfigFromEnv(func(k string) string {
		if k == "UBYHOST_ADMIN_EMAIL" {
			return "admin@example.com"
		}
		return ""
	})
	if cfg2.OperatorEmail != "admin@example.com" {
		t.Fatalf("expected UBYHOST_ADMIN_EMAIL fallback, got %q", cfg2.OperatorEmail)
	}
}

func TestOldestDueJobSQLMatchesJobTable(t *testing.T) {
	// 00003_job.sql: run_at, done_at, dead_at, locked_at. No run_after, no state.
	if strings.Contains(oldestDueJobSQL, "run_after") || strings.Contains(oldestDueJobSQL, "state") {
		t.Fatal("watchdog job probe still queries non-existent job.run_after / job.state")
	}
	for _, col := range []string{"run_at", "done_at", "dead_at", "locked_at"} {
		if !strings.Contains(oldestDueJobSQL, col) {
			t.Errorf("oldestDueJobSQL missing column %s", col)
		}
	}
}

func TestParseTimestampAcceptsJobNowFormat(t *testing.T) {
	raw := jobs.Now(0)
	got, err := parseTimestamp(raw)
	if err != nil {
		t.Fatalf("parseTimestamp(%q): %v", raw, err)
	}
	if got.Location() != time.UTC {
		t.Fatalf("want UTC, got %v", got.Location())
	}
}

func TestJobStampMatchesJobsNowLayout(t *testing.T) {
	at := time.Date(2026, 12, 2, 11, 3, 29, 123, time.UTC)
	got := jobStamp(at)
	want := "2026-12-02T11:03:29+00:00"
	if got != want {
		t.Fatalf("jobStamp = %q, want %q", got, want)
	}
	if _, err := parseTimestamp(got); err != nil {
		t.Fatalf("parseTimestamp(jobStamp): %v", err)
	}
}

func TestMonitorEscalatesOnActionableStalledPropertyEvenWithHealthyQueue(t *testing.T) {
	now := time.Date(2026, 12, 11, 22, 0, 0, 0, time.UTC)
	var mails []string
	var failPings []string

	mon := &Monitor{
		Cfg: Config{
			Enabled:        true,
			Interval:       5 * time.Minute,
			StallThreshold: 20 * time.Minute,
			AlertCooldown:  60 * time.Minute,
			OperatorEmail:  "ops@ubyhost.cz",
			HeartbeatURL:   "https://hc.example.test/abc",
			Deployment:     "production",
		},
		Now: func() time.Time { return now },
		Probe: func(_ context.Context, _ time.Time) (ProbeResult, error) {
			return ProbeResult{
				OldestDueJobAgeSeconds:      0,
				AtRiskStays:                 1,
				StalledProperties:           2,
				ActionableStalledProperties: 1,
			}, nil
		},
		SendMail: func(_ context.Context, to, subject, body string) error {
			mails = append(mails, to+"|"+subject+"|"+body)
			return nil
		},
		PingFail: func(_ context.Context, url string) {
			failPings = append(failPings, url)
		},
	}

	if err := mon.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(mails) != 1 || len(failPings) != 1 {
		t.Fatalf("actionable stall must escalate: mails=%d pings=%d", len(mails), len(failPings))
	}
	if !strings.Contains(mails[0], "actionable_stalled=1") {
		t.Fatalf("expected actionable_stalled=1 in alert, got %q", mails[0])
	}
}
