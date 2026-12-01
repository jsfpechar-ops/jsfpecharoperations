package watchdog

import (
	"context"
	"net/http"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/calendar"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/deadlines"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mail"
)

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

func (m *Monitor) probePostgres(ctx context.Context, at time.Time) (ProbeResult, error) {
	if m.Pool == nil {
		return ProbeResult{}, nil
	}
	var oldestDue *string
	err := m.Pool.QueryRow(ctx, `
		SELECT MIN(run_after) FROM job
		WHERE state = 'pending' AND run_after <= $1`,
		at.UTC().Format("2006-01-02T15:04:05+00:00"),
	).Scan(&oldestDue)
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
