package watchdog

import (
	"context"
	"net/http"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/calendar"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/deadlines"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/jobs"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mail"
)

// oldestDueJobSQL is the age of the oldest unfinished due job that is not
// currently leased. The job table (00003_job.sql) uses run_at / done_at /
// dead_at / locked_at; there is no run_after or state column.
const oldestDueJobSQL = `
		SELECT MIN(run_at) FROM job
		WHERE done_at IS NULL AND dead_at IS NULL
		  AND run_at <= $1
		  AND (locked_at IS NULL OR locked_at < $2)`

func (m *Monitor) deliverDirect(ctx context.Context, to, subject, body string) error {
	getenv := m.Getenv
	if getenv == nil {
		getenv = func(k string) string {
			v, _ := m.lookupEnv(k)
			return v
		}
	}
	cfg, err := mail.ConfigFromEnv(getenv)
	if err != nil {
		return err
	}
	_, err = cfg.SendDirect(ctx, to, subject, body)
	return err
}

func jobStamp(at time.Time) string {
	return at.UTC().Truncate(time.Second).Format("2006-01-02T15:04:05") + "+00:00"
}

func (m *Monitor) probePostgres(ctx context.Context, at time.Time) (ProbeResult, error) {
	if m.Pool == nil {
		return ProbeResult{}, nil
	}
	nowStamp := jobStamp(at)
	leaseCutoff := jobStamp(at.Add(-time.Duration(jobs.LeaseMinutes) * time.Minute))
	var oldestDue *string
	err := m.Pool.QueryRow(ctx, oldestDueJobSQL, nowStamp, leaseCutoff).Scan(&oldestDue)
	if err != nil {
		return ProbeResult{}, err
	}
	var res ProbeResult
	if oldestDue != nil && *oldestDue != "" {
		if t, perr := parseTimestamp(*oldestDue); perr == nil {
			if age := at.Sub(t).Seconds(); age > 0 {
				res.OldestDueJobAgeSeconds = age
			}
		}
	}
	localNow := deadlines.LocalNow(at)
	if atRisk, aerr := calendar.AtRiskStays(ctx, m.Pool, m.lookupEnv, localNow, true); aerr == nil {
		res.AtRiskStays = len(atRisk)
	}
	if stalledProps, serr := calendar.StalledProperties(ctx, m.Pool, at); serr == nil {
		res.StalledProperties = len(stalledProps)
		for _, p := range stalledProps {
			if p.OperatorActionable() {
				res.ActionableStalledProperties++
			}
		}
	}
	return res, nil
}

func parseTimestamp(raw string) (time.Time, error) {
	for _, layout := range []string{
		time.RFC3339,
		"2006-01-02T15:04:05+00:00",
		"2006-01-02 15:04:05+00:00",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
	} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, http.ErrNotSupported
}

func pingURL(ctx context.Context, url string) {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, url, nil)
	if err != nil {
		return
	}
	resp, err := http.DefaultClient.Do(req)
	if err == nil && resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
}
