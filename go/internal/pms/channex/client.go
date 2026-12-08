package channex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

const (
	defaultMaxRetries = 3
	baseBackoff       = 500 * time.Millisecond
	maxBackoff        = 10 * time.Second
	maxRetryAfter     = 60 * time.Second
	maxResponseBytes  = 4 << 20
	maxErrorField     = 120
)

var defaultHTTPClient = &http.Client{Timeout: 30 * time.Second}

// Client talks to the Channex WhiteLabel API v1.
type Client struct {
	BaseURL    string
	APIKey     string
	HTTPClient *http.Client
	// MaxRetries: 0 selects the default (3); a negative value disables retries.
	MaxRetries int
	// Sleep waits d or returns early with ctx.Err(); nil uses a timer.
	Sleep func(ctx context.Context, d time.Duration) error
}

var _ pms.Provider = (*Client)(nil)

// APIError carries only the HTTP status and Channex errors.code/title. The
// request body, details and API key are never included.
type APIError struct {
	Status   int
	Code     string
	Title    string
	sentinel error
}

func (e *APIError) Error() string {
	return fmt.Sprintf("channex: HTTP %d (code %q, title %q)", e.Status, e.Code, e.Title)
}

func (e *APIError) Unwrap() error { return e.sentinel }

type resource struct {
	ID            string          `json:"id"`
	Type          string          `json:"type"`
	Attributes    json.RawMessage `json:"attributes"`
	Relationships json.RawMessage `json:"relationships"`
}

type pageMeta struct {
	Total int `json:"total"`
	Limit int `json:"limit"`
	Page  int `json:"page"`
}

type envelope struct {
	Data resource `json:"data"`
}

type listEnvelope struct {
	Data []resource `json:"data"`
	Meta pageMeta   `json:"meta"`
}

func decodeOne[T any](r resource, setID func(*T, string)) (T, error) {
	var v T
	if len(r.Attributes) > 0 {
		if err := json.Unmarshal(r.Attributes, &v); err != nil {
			return v, fmt.Errorf("channex: decode %s attributes", r.Type)
		}
	}
	setID(&v, r.ID)
	return v, nil
}

func decodeAll[T any](rs []resource, setID func(*T, string)) ([]T, error) {
	out := make([]T, 0, len(rs))
	for _, r := range rs {
		v, err := decodeOne(r, setID)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, in, out any) error {
	return c.doWithRetries(ctx, method, path, query, in, out, c.retries())
}

// doNoRetry executes a single HTTP attempt with zero retries for non-idempotent
// outbound operations (guest messages, review replies).
func (c *Client) doNoRetry(ctx context.Context, method, path string, query url.Values, in, out any) error {
	return c.doWithRetries(ctx, method, path, query, in, out, 0)
}

func (c *Client) doWithRetries(ctx context.Context, method, path string, query url.Values, in, out any, maxRetries int) error {
	var payload []byte
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("channex: encode %s %s: %w", method, path, err)
		}
		payload = b
	}
	target, err := c.endpoint(path, query)
	if err != nil {
		return err
	}

	var retryAfter time.Duration
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			if err := c.sleep(ctx, backoff(attempt, retryAfter)); err != nil {
				return err
			}
		}
		status, header, body, err := c.send(ctx, method, target, payload)
		retryAfter = 0
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			lastErr = fmt.Errorf("channex: %s %s: transport error", method, path)
			continue
		}
		if status >= 200 && status < 300 {
			if out != nil && json.Unmarshal(body, out) != nil {
				return fmt.Errorf("channex: decode %s %s response", method, path)
			}
			return nil
		}
		apiErr := c.newAPIError(status, body)
		if !retryableStatus(status) {
			return apiErr
		}
		lastErr = apiErr
		retryAfter = parseRetryAfter(header.Get("Retry-After"))
	}
	return lastErr
}

func (c *Client) send(ctx context.Context, method, target string, payload []byte) (int, http.Header, []byte, error) {
	var reader io.Reader
	if payload != nil {
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("user-api-key", c.APIKey)
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return 0, nil, nil, err
	}
	return resp.StatusCode, resp.Header, body, nil
}

func (c *Client) endpoint(path string, query url.Values) (string, error) {
	u, err := url.Parse(strings.TrimRight(c.BaseURL, "/") + path)
	if err != nil {
		return "", errors.New("channex: invalid base URL")
	}
	u.RawQuery = query.Encode()
	return u.String(), nil
}

func (c *Client) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return defaultHTTPClient
}

func (c *Client) retries() int {
	switch {
	case c.MaxRetries < 0:
		return 0
	case c.MaxRetries == 0:
		return defaultMaxRetries
	}
	return c.MaxRetries
}

func (c *Client) sleep(ctx context.Context, d time.Duration) error {
	if c.Sleep != nil {
		return c.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (c *Client) newAPIError(status int, body []byte) *APIError {
	var env struct {
		Errors struct {
			Code  any `json:"code"`
			Title any `json:"title"`
		} `json:"errors"`
	}
	_ = json.Unmarshal(body, &env)
	return &APIError{
		Status:   status,
		Code:     c.scrub(env.Errors.Code),
		Title:    c.scrub(env.Errors.Title),
		sentinel: sentinelFor(status),
	}
}

// scrub keeps only scalar error fields and removes the API key from them.
func (c *Client) scrub(v any) string {
	var s string
	switch t := v.(type) {
	case string:
		s = t
	case float64:
		s = strconv.FormatFloat(t, 'f', -1, 64)
	default:
		return ""
	}
	if c.APIKey != "" {
		s = strings.ReplaceAll(s, c.APIKey, "[redacted]")
	}
	if len(s) > maxErrorField {
		s = s[:maxErrorField]
	}
	return s
}

func sentinelFor(status int) error {
	switch {
	case status == http.StatusTooManyRequests:
		return pms.ErrRateLimited
	case status == http.StatusNotFound:
		return pms.ErrNotFound
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return pms.ErrForbidden
	case status >= 500:
		return pms.ErrUpstream
	}
	return nil
}

func retryableStatus(status int) bool {
	return status == http.StatusTooManyRequests || status >= 500
}

func backoff(attempt int, retryAfter time.Duration) time.Duration {
	if retryAfter > 0 {
		return min(retryAfter, maxRetryAfter)
	}
	return min(baseBackoff<<(attempt-1), maxBackoff)
}

// parseRetryAfter accepts integer seconds only; HTTP-date values fall back to exponential backoff.
func parseRetryAfter(v string) time.Duration {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 0 {
		return 0
	}
	return time.Duration(n) * time.Second
}
