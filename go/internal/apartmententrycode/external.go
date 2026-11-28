package apartmententrycode

import (
	"net"
	"net/url"
	"strings"
)

// ExternalGuideHost validates guide_external_url for guests: https only, no port or userinfo.
func ExternalGuideHost(raw string) (cleanURL, host string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", ""
	}
	if strings.ToLower(u.Scheme) != "https" || u.User != nil {
		return "", ""
	}
	if u.Port() != "" || u.Hostname() == "" {
		return "", ""
	}
	if net.ParseIP(u.Hostname()) != nil {
		return "", ""
	}
	if !strings.Contains(u.Hostname(), ".") {
		return "", ""
	}
	return u.String(), strings.ToLower(u.Hostname())
}
