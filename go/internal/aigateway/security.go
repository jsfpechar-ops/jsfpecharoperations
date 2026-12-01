package aigateway

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// ValidateEndpoint checks that rawURL is safe for outbound AI API traffic:
//   - HTTPS required unless allowLocal is true and host is loopback
//   - No embedded userinfo (user:pass@host)
//   - Blocks cloud metadata / private IP literals unless explicitly allowlisted
func ValidateEndpoint(rawURL string, allowedHosts map[string]bool, allowLocal bool) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return nil, &Error{Reason: "invalid_endpoint"}
	}
	if u.User != nil {
		return nil, &Error{Reason: "invalid_endpoint"}
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return nil, &Error{Reason: "invalid_endpoint"}
	}
	isLoopback := host == "localhost" || host == "127.0.0.1" || host == "::1"
	switch strings.ToLower(u.Scheme) {
	case "https":
		// OK
	case "http":
		if !(allowLocal && isLoopback) && !allowedHosts[host] {
			return nil, &Error{Reason: "insecure_endpoint"}
		}
	default:
		return nil, &Error{Reason: "invalid_endpoint"}
	}
	if len(allowedHosts) > 0 && !allowedHosts[host] && !(allowLocal && isLoopback) {
		return nil, &Error{Reason: "host_not_allowed"}
	}
	if ip := net.ParseIP(host); ip != nil {
		if isBlockedIP(ip, allowLocal || allowedHosts[host]) {
			return nil, &Error{Reason: "blocked_ip"}
		}
	}
	return u, nil
}

func isBlockedIP(ip net.IP, allowLoopback bool) bool {
	if ip == nil {
		return true
	}
	if ip.IsLoopback() {
		return !allowLoopback
	}
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if ip.IsPrivate() {
		return true
	}
	// Cloud metadata IPv4 169.254.169.254 is already covered by IsLinkLocalUnicast,
	// and carrier-grade NAT 100.64.0.0/10 should also be blocked.
	if ip4 := ip.To4(); ip4 != nil && ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
		return true
	}
	return false
}

// NewSecureHTTPClient returns an http.Client that:
//   - never follows redirects (so Authorization / API keys cannot leak)
//   - validates resolved IPs on dial (blocks DNS rebinding to metadata/private IPs)
func NewSecureHTTPClient(timeout time.Duration, allowedHosts map[string]bool, allowLocal bool) *http.Client {
	if timeout <= 0 {
		timeout = 45 * time.Second
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          32,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			lowHost := strings.ToLower(host)
			explicitAllow := allowedHosts[lowHost]
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			var lastErr error
			for _, ipa := range ips {
				if !explicitAllow && isBlockedIP(ipa.IP, allowLocal) {
					return nil, errors.New("ai gateway blocked destination IP")
				}
				conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(ipa.IP.String(), port))
				if derr == nil {
					return conn, nil
				}
				lastErr = derr
			}
			if lastErr != nil {
				return nil, lastErr
			}
			return nil, errors.New("ai gateway dial failed")
		},
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// --- Outbound DLP / Secret & Sensitive PII Scrubber -------------------------
//
// Strips credentials, payment card numbers, IBANs, and Czech personal ID
// numbers (rodné číslo) before any user or tool text leaves UbyHost.

var (
	dlpAPIKeyRE = regexp.MustCompile(`(?i)\b(?:sk-ant-[a-z0-9_-]{16,}|sk-proj-[a-z0-9_-]{16,}|sk-or-v1-[a-z0-9_-]{16,}|sk-[a-z0-9]{20,}|AIza[0-9A-Za-z_-]{30,}|gsk_[0-9A-Za-z]{20,}|xai-[0-9A-Za-z]{20,}|ghp_[0-9A-Za-z]{20,}|AKIA[0-9A-Z]{16})\b`)
	dlpBearerRE = regexp.MustCompile(`(?i)\b(Bearer\s+)[A-Za-z0-9._~+/=-]{20,}`)
	dlpSecretRE = regexp.MustCompile(`(?i)\b(password|heslo|passphrase|api[_-]?key|secret[_-]?key|totp|recovery[_-]?code|uby_ws_password)\s*[:=]\s*["']?([^\s"']{4,})["']?`)
	dlpRodneRE  = regexp.MustCompile(`\b\d{6}/\d{3,4}\b`)
	dlpIBANRE   = regexp.MustCompile(`\b[A-Z]{2}\d{2}(?:[\s-]?[A-Z0-9]){11,30}\b`)
	dlpCardRE   = regexp.MustCompile(`\b(?:\d[ -]?){13,19}\b`)
)

// ScrubOutbound redacts secrets and sensitive PII before transmission to any
// external model provider. It preserves normal dates, prices, IDs, and Czech
// ICO/DIC numbers.
func ScrubOutbound(text string) string {
	if text == "" {
		return ""
	}
	out := dlpAPIKeyRE.ReplaceAllString(text, "[REDACTED_KEY]")
	out = dlpBearerRE.ReplaceAllString(out, "${1}[REDACTED_TOKEN]")
	out = dlpSecretRE.ReplaceAllString(out, "${1}: [REDACTED_SECRET]")
	out = dlpRodneRE.ReplaceAllString(out, "[REDACTED_BIRTH_NO]")
	out = dlpIBANRE.ReplaceAllStringFunc(out, func(m string) string {
		compact := strings.NewReplacer(" ", "", "-", "").Replace(m)
		if len(compact) >= 15 && len(compact) <= 34 && validIBANMod97(compact) {
			return "[REDACTED_IBAN]"
		}
		return m
	})
	out = dlpCardRE.ReplaceAllStringFunc(out, func(m string) string {
		digits := onlyDigits(m)
		if len(digits) >= 13 && len(digits) <= 19 && validLuhn(digits) {
			return "[REDACTED_CARD]"
		}
		return m
	})
	return out
}

func onlyDigits(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func validLuhn(digits string) bool {
	sum := 0
	alt := false
	for i := len(digits) - 1; i >= 0; i-- {
		d := int(digits[i] - '0')
		if alt {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		alt = !alt
	}
	return sum%10 == 0
}

func validIBANMod97(iban string) bool {
	if len(iban) < 15 {
		return false
	}
	moved := iban[4:] + iban[:4]
	mod := 0
	for i := 0; i < len(moved); i++ {
		c := moved[i]
		switch {
		case c >= 'A' && c <= 'Z':
			mod = (mod*100 + int(c-'A') + 10) % 97
		case c >= '0' && c <= '9':
			mod = (mod*10 + int(c-'0')) % 97
		default:
			return false
		}
	}
	return mod == 1
}
