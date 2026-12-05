package webhooks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type EventPayload struct {
	DeliveryID  string         `json:"delivery_id"`
	EventType   string         `json:"event_type"`
	OwnerUserID int64          `json:"owner_user_id"`
	OccurredAt  string         `json:"occurred_at"`
	Data        map[string]any `json:"data"`
}

var forbiddenKeyParts = []string{"passport", "doc_number", "document", "birth", "surname", "first_name", "password", "secret", "token", "email", "phone", "iban", "card"}

const (
	defaultSkew    = 5 * time.Minute
	minRetryDelay  = 30 * time.Second
	maxRetryDelay  = 4 * time.Hour
	defaultTimeout = 10 * time.Second
)

func ValidateTargetURL(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("webhooks: invalid url: %w", err)
	}
	if u.Scheme != "https" {
		return errors.New("webhooks: target must use https")
	}
	if u.User != nil {
		return errors.New("webhooks: target must not contain userinfo")
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" {
		return errors.New("webhooks: target host is empty")
	}
	if host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return errors.New("webhooks: target host is not allowed")
	}
	if ip := net.ParseIP(host); ip != nil && isBlockedIP(ip) {
		return errors.New("webhooks: target address is not allowed")
	}
	return nil
}

func isBlockedIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil && ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
		return true // RFC 6598 CGNAT / internal cloud VPCs
	}
	return false
}

// newSafeTransport checks every address DNS returns at dial time, so a hostname
// that passed ValidateTargetURL cannot rebind to a private or loopback address.
func newSafeTransport() *http.Transport {
	dialer := &net.Dialer{Timeout: defaultTimeout}
	return &http.Transport{
		TLSHandshakeTimeout: defaultTimeout,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			if len(ips) == 0 {
				return nil, errors.New("webhooks: target host resolved to no addresses")
			}
			for _, ip := range ips {
				if isBlockedIP(ip.IP) {
					return nil, errors.New("webhooks: target address is not allowed")
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
	}
}

func ValidatePayload(data map[string]any) error {
	return checkKeys(data)
}

func checkKeys(v any) error {
	switch t := v.(type) {
	case map[string]any:
		for k, child := range t {
			lk := strings.ToLower(k)
			for _, part := range forbiddenKeyParts {
				if strings.Contains(lk, part) {
					return fmt.Errorf("webhooks: payload key %q is not allowed", k)
				}
			}
			if err := checkKeys(child); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range t {
			if err := checkKeys(child); err != nil {
				return err
			}
		}
	case []map[string]any:
		for _, child := range t {
			if err := checkKeys(child); err != nil {
				return err
			}
		}
	}
	return nil
}

func sigHex(secret string, timestampUnix int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%d.", timestampUnix)
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func SignPayload(secret string, timestampUnix int64, body []byte) string {
	return fmt.Sprintf("t=%d,v1=%s", timestampUnix, sigHex(secret, timestampUnix, body))
}

func VerifySignature(secret string, header string, body []byte, now time.Time, maxSkew time.Duration) bool {
	if maxSkew <= 0 {
		maxSkew = defaultSkew
	}
	var tsPart, sigPart string
	for _, p := range strings.Split(header, ",") {
		kv := strings.SplitN(p, "=", 2)
		if len(kv) != 2 {
			return false
		}
		switch kv[0] {
		case "t":
			tsPart = kv[1]
		case "v1":
			sigPart = kv[1]
		}
	}
	ts, err := strconv.ParseInt(tsPart, 10, 64)
	if err != nil || sigPart == "" {
		return false
	}
	skew := now.Unix() - ts
	if skew < 0 {
		skew = -skew
	}
	if skew > int64(maxSkew/time.Second) {
		return false
	}
	return hmac.Equal([]byte(sigHex(secret, ts, body)), []byte(sigPart))
}

func NextRetryDelay(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	d := minRetryDelay
	for i := 1; i < attempt && d < maxRetryDelay; i++ {
		d *= 2
	}
	if d > maxRetryDelay {
		d = maxRetryDelay
	}
	return d
}

func Deliver(ctx context.Context, client *http.Client, targetURL, secret string, ev EventPayload, now time.Time) (int, error) {
	if secret == "" {
		return 0, errors.New("webhooks: secret is required")
	}
	if err := ValidatePayload(ev.Data); err != nil {
		return 0, err
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if client == nil {
		if err := ValidateTargetURL(targetURL); err != nil {
			return 0, err
		}
		client = &http.Client{Timeout: defaultTimeout, Transport: newSafeTransport()}
	}
	body, err := json.Marshal(ev)
	if err != nil {
		return 0, fmt.Errorf("webhooks: marshal: %w", err)
	}
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error {
		return errors.New("webhooks: redirects are not followed")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "UbyHost-Webhooks/1.0")
	req.Header.Set("X-UbyHost-Event", ev.EventType)
	req.Header.Set("X-UbyHost-Delivery", ev.DeliveryID)
	req.Header.Set("X-UbyHost-Signature-256", SignPayload(secret, now.Unix(), body))
	resp, err := c.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode, fmt.Errorf("webhooks: target responded %d", resp.StatusCode)
	}
	return resp.StatusCode, nil
}
