package mcp

import (
	"encoding/json"
	"net/http"
	"strings"
)

const defaultPublicBase = "https://ubyhost.com"

const llmsTxtTemplate = `# UbyHost

UbyHost is a Czech compliance and operations platform for short-term rental hosts. It covers online guest registration, UbyPort reporting to the Czech Foreign Police, domovní kniha (house book), municipal stay fees, invoices, cleaning schedules, iCal sync, TTLock door codes, the Leon guest guide, and the Havel AI copilot.

## Czech reporting rule

- Foreign nationals, including EU and Slovak citizens, must be reported to the Czech Foreign Police (UbyPort) within 3 working days of arrival (§ 102 zák. č. 326/1999 Sb.).
- Czech citizens are recorded in the municipal stay-fee book only.

## Privacy

- The site uses no tracking cookies.
- EU hosting.
- Document numbers are encrypted.
- Zero guest personal data in AI prompts or MCP responses.

## Links

- Home: {{base}}/
- Guest guide: {{base}}/guide
- Privacy: {{base}}/privacy
- Legal: {{base}}/legal
- MCP discovery: {{base}}/.well-known/ubyhost-mcp.json
- MCP endpoint: {{base}}/mcp
`

type wellKnownMCP struct {
	Name            string   `json:"name"`
	Version         string   `json:"version"`
	ProtocolVersion string   `json:"protocol_version"`
	Transport       string   `json:"transport"`
	Endpoint        string   `json:"endpoint"`
	Auth            mcpAuth  `json:"auth"`
	DocsURL         string   `json:"docs_url"`
	PublicTools     []string `json:"public_compliance_tools"`
	Safety          string   `json:"safety"`
}

type mcpAuth struct {
	Type               string `json:"type"`
	TokenManagementURL string `json:"token_management_url"`
}

func normalizePublicBase(raw string) string {
	base := strings.TrimRight(strings.TrimSpace(raw), "/")
	if base == "" {
		return defaultPublicBase
	}
	return base
}

func LLMsTxtHandler(publicBase string) http.HandlerFunc {
	body := strings.ReplaceAll(llmsTxtTemplate, "{{base}}", normalizePublicBase(publicBase))
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
	}
}

func WellKnownMCPHandler(publicBase string) http.HandlerFunc {
	base := normalizePublicBase(publicBase)
	doc := wellKnownMCP{
		Name:            ServerName,
		Version:         ServerVersion,
		ProtocolVersion: ProtocolVersion,
		Transport:       "streamable-http",
		Endpoint:        base + "/mcp",
		Auth: mcpAuth{
			Type:               "bearer",
			TokenManagementURL: base + "/settings/mcp",
		},
		DocsURL:     base + "/llms.txt",
		PublicTools: []string{"calculate_ubyport_deadline", "check_reporting_duty"},
		Safety:      "Read tools run immediately; write actions require explicit host confirmation; UbyPort police filing, account deletion, security changes, and raw passport numbers are hard-blocked.",
	}
	payload, _ := json.Marshal(doc)
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}
}
