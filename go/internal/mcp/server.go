package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/aigateway"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

// Server executes MCP JSON-RPC calls strictly scoped to one authenticated ownerID.
type Server struct {
	Pool       *pgxpool.Pool
	PublicBase string
	Now        func() time.Time
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Server) pragueToday(at time.Time) time.Time {
	loc, err := time.LoadLocation("Europe/Prague")
	if err != nil {
		loc = time.UTC
	}
	p := at.In(loc)
	return time.Date(p.Year(), p.Month(), p.Day(), 0, 0, 0, 0, loc)
}

// HandleRPC processes one JSON-RPC 2.0 request for ownerID.
// Returns (nil, false) for JSON-RPC notifications that expect no reply.
func (s *Server) HandleRPC(ctx context.Context, ownerID int64, raw []byte) ([]byte, bool) {
	var req RPCRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return marshalResp(RPCResponse{JSONRPC: "2.0", Error: &RPCError{Code: ErrCodeParse, Message: "parse error"}}), true
	}
	if req.JSONRPC != "2.0" || strings.TrimSpace(req.Method) == "" {
		return marshalResp(RPCResponse{JSONRPC: "2.0", ID: req.ID, Error: &RPCError{Code: ErrCodeInvalidRequest, Message: "invalid request"}}), true
	}
	// Notifications have no id and require no response.
	if strings.HasPrefix(req.Method, "notifications/") && len(req.ID) == 0 {
		return nil, false
	}

	var result any
	var rpcErr *RPCError

	switch req.Method {
	case "initialize":
		result = map[string]any{
			"protocolVersion": ProtocolVersion,
			"capabilities": map[string]any{
				"tools":     map[string]any{"listChanged": false},
				"resources": map[string]any{"subscribe": false, "listChanged": false},
				"prompts":   map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    ServerName,
				"version": ServerVersion,
			},
			"instructions": "UbyHost MCP server for Czech short-term rental operations. Read tools run immediately. MCP can propose_action_plan, check get_action_plan_status, and cancel_action_plan; executing an action plan requires explicit human approval in the authenticated UbyHost web session and is not available over MCP. Invoices and stay-fee reports always open as drafts. UbyPort police filing, account deletion, security changes, and raw guest passport numbers are hard-blocked.",
		}
	case "ping":
		result = map[string]any{}
	case "tools/list":
		result = map[string]any{"tools": s.listTools()}
	case "tools/call":
		result, rpcErr = s.callTool(ctx, ownerID, req.Params)
	case "resources/list":
		result = map[string]any{"resources": s.listResources()}
	case "resources/read":
		result, rpcErr = s.readResource(ctx, ownerID, req.Params)
	case "prompts/list":
		result = map[string]any{"prompts": s.listPrompts()}
	case "prompts/get":
		result, rpcErr = s.getPrompt(req.Params)
	default:
		rpcErr = &RPCError{Code: ErrCodeMethodNotFound, Message: "method not found: " + req.Method}
	}

	resp := RPCResponse{JSONRPC: "2.0", ID: req.ID, Result: result, Error: rpcErr}
	return marshalResp(resp), true
}

func marshalResp(r RPCResponse) []byte {
	b, _ := json.Marshal(r)
	return b
}

func (s *Server) listTools() []Tool {
	base := append(ai.HavelCopilotTools(), ai.AgenticCopilotTools()...)
	out := make([]Tool, 0, len(base)+4)
	for _, td := range base {
		out = append(out, Tool{
			Name:        td.Name,
			Description: td.Description,
			InputSchema: td.Parameters,
		})
	}
	out = append(out,
		Tool{
			Name:        "calculate_ubyport_deadline",
			Description: "Deterministically calculate the statutory Czech Foreign Police (UbyPort) 3-working-day reporting deadline and hard -6h auto-send cap for an arrival date (YYYY-MM-DD).",
			InputSchema: json.RawMessage(`{"type":"object","required":["arrival_date"],"properties":{"arrival_date":{"type":"string","description":"Arrival date in YYYY-MM-DD format."}}}`),
		},
		Tool{
			Name:        "check_reporting_duty",
			Description: "Determine Czech Foreign Police (UbyPort), house-book (domovni kniha), and municipal stay-fee reporting duties for an ISO-3 nationality code (e.g. DEU, SVK, USA, CZE).",
			InputSchema: json.RawMessage(`{"type":"object","required":["nationality_iso3"],"properties":{"nationality_iso3":{"type":"string","description":"3-letter ISO-3166-1 alpha-3 nationality code."}}}`),
		},
		Tool{
			Name:        "get_action_plan_status",
			Description: "Return the status of one of your UbyHost Action Plan proposals. Execution happens only in the host's web session.",
			InputSchema: json.RawMessage(`{"type":"object","required":["proposal_id"],"additionalProperties":false,"properties":{"proposal_id":{"type":"string"}}}`),
		},
		Tool{
			Name:        "cancel_action_plan",
			Description: "Cancel a pending UbyHost Action Plan proposal.",
			InputSchema: json.RawMessage(`{"type":"object","required":["proposal_id"],"properties":{"proposal_id":{"type":"string"}}}`),
		},
	)
	return out
}

func (s *Server) callTool(ctx context.Context, ownerID int64, rawParams json.RawMessage) (any, *RPCError) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(rawParams, &p); err != nil || strings.TrimSpace(p.Name) == "" {
		return nil, &RPCError{Code: ErrCodeInvalidParams, Message: "tool name is required"}
	}
	if len(p.Arguments) == 0 {
		p.Arguments = json.RawMessage(`{}`)
	}

	at := s.now()
	store := ai.CopilotStore{Pool: s.Pool}

	switch p.Name {
	case "calculate_ubyport_deadline":
		var args struct {
			ArrivalDate string `json:"arrival_date"`
		}
		_ = json.Unmarshal(p.Arguments, &args)
		res, err := CalculateUbyPortDeadline(args.ArrivalDate, at)
		if err != nil {
			return ToolCallResult{IsError: true, Content: []TextContent{{Type: "text", Text: fmt.Sprintf(`{"error":%q}`, err.Error())}}}, nil
		}
		payload, _ := json.Marshal(res)
		return ToolCallResult{Content: []TextContent{{Type: "text", Text: string(payload)}}}, nil

	case "check_reporting_duty":
		var args struct {
			NationalityISO3 string `json:"nationality_iso3"`
		}
		_ = json.Unmarshal(p.Arguments, &args)
		payload, _ := json.Marshal(CheckReportingDuty(args.NationalityISO3))
		return ToolCallResult{Content: []TextContent{{Type: "text", Text: string(payload)}}}, nil

	case "confirm_action_plan":
		return ToolCallResult{IsError: true, Content: []TextContent{{Type: "text", Text: `{"error":"mcp_confirm_disabled","message":"Action plans must be approved by the host in the UbyHost web UI"}`}}}, nil

	case "get_action_plan_status":
		var args struct {
			ProposalID string `json:"proposal_id"`
		}
		if err := decodeStrictArgs(p.Arguments, &args); err != nil || strings.TrimSpace(args.ProposalID) == "" {
			return ToolCallResult{IsError: true, Content: []TextContent{{Type: "text", Text: `{"error":"proposal_id is required"}`}}}, nil
		}
		proposal, err := store.GetProposal(ctx, ownerID, strings.TrimSpace(args.ProposalID))
		if err != nil || proposal == nil {
			return ToolCallResult{IsError: true, Content: []TextContent{{Type: "text", Text: `{"error":"proposal not found"}`}}}, nil
		}
		payload, _ := json.Marshal(map[string]any{
			"id": proposal.ID, "status": proposal.Status, "revision": proposal.Revision,
			"expires_at": proposal.ExpiresAt, "approved_at": proposal.ApprovedAt, "executed_at": proposal.ExecutedAt,
			"summary": proposal.Summary, "results": proposal.Results, "navigate_to": proposal.NavigateTo,
		})
		return ToolCallResult{Content: []TextContent{{Type: "text", Text: string(payload)}}}, nil

	case "cancel_action_plan":
		var args struct {
			ProposalID string `json:"proposal_id"`
		}
		if err := decodeStrictArgs(p.Arguments, &args); err != nil || strings.TrimSpace(args.ProposalID) == "" {
			return ToolCallResult{IsError: true, Content: []TextContent{{Type: "text", Text: `{"error":"proposal_id is required"}`}}}, nil
		}
		cancelled, err := store.CancelProposal(ctx, ownerID, strings.TrimSpace(args.ProposalID))
		if err != nil {
			return ToolCallResult{IsError: true, Content: []TextContent{{Type: "text", Text: `{"error":"cancel failed"}`}}}, nil
		}
		payload, _ := json.Marshal(map[string]any{"cancelled": cancelled})
		return ToolCallResult{Content: []TextContent{{Type: "text", Text: string(payload)}}}, nil
	}

	tc := &ai.CopilotToolContext{
		Pool:       s.Pool,
		OwnerID:    ownerID,
		Lang:       "en",
		Today:      s.pragueToday(at),
		Now:        at,
		PublicBase: s.PublicBase,
		Store:      store,
	}
	res := ai.ExecuteCopilotTool(ctx, tc, aigateway.ToolCall{
		ID:        "mcp_call",
		Name:      p.Name,
		Arguments: p.Arguments,
	})
	return ToolCallResult{
		IsError: res.IsError,
		Content: []TextContent{{Type: "text", Text: res.Content}},
	}, nil
}

// decodeStrictArgs rejects unknown fields and any trailing bytes after the object.
func decodeStrictArgs(raw json.RawMessage, v any) error {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if strings.TrimSpace(string(raw[dec.InputOffset():])) != "" {
		return fmt.Errorf("trailing data after arguments")
	}
	return nil
}

func (s *Server) listResources() []Resource {
	return []Resource{
		{URI: "ubyhost://workspace/overview", Name: "Workspace overview", Description: "Live summary of properties, open alerts, upcoming stays, and unanswered Leon guest questions.", MimeType: "application/json"},
		{URI: "ubyhost://workspace/properties", Name: "Properties", Description: "Active short-term rental properties, calendar sync, smart lock, and stay-fee configuration.", MimeType: "application/json"},
		{URI: "ubyhost://workspace/alerts", Name: "Open alerts", Description: "Unresolved operational alerts across the workspace.", MimeType: "application/json"},
		{URI: "ubyhost://workspace/stay-fees", Name: "Stay fees", Description: "Recent municipal stay-fee filings and totals.", MimeType: "application/json"},
		{URI: "ubyhost://workspace/guest-questions", Name: "Leon guest questions", Description: "Open questions escalated by guests through Leon.", MimeType: "application/json"},
		{URI: "ubyhost://workspace/exceptions", Name: "Canonical exceptions", Description: "Unified 12-code operational exceptions across filings, locks, calendars, and Leon.", MimeType: "application/json"},
		{URI: "ubyhost://workspace/zero-touch", Name: "Zero-touch autopilot metrics", Description: "Live 30-day Zero-Touch Rate and stay funnel telemetry.", MimeType: "application/json"},
	}
}

func (s *Server) readResource(ctx context.Context, ownerID int64, rawParams json.RawMessage) (any, *RPCError) {
	var p struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(rawParams, &p); err != nil || p.URI == "" {
		return nil, &RPCError{Code: ErrCodeInvalidParams, Message: "uri is required"}
	}
	at := s.now()
	tc := &ai.CopilotToolContext{Pool: s.Pool, OwnerID: ownerID, Lang: "en", Today: s.pragueToday(at), Now: at, PublicBase: s.PublicBase, Store: ai.CopilotStore{Pool: s.Pool}}
	run := func(tool string, args string) any {
		r := ai.ExecuteCopilotTool(ctx, tc, aigateway.ToolCall{ID: "res", Name: tool, Arguments: json.RawMessage(args)})
		var v any
		_ = json.Unmarshal([]byte(r.Content), &v)
		return v
	}

	var data any
	switch p.URI {
	case "ubyhost://workspace/overview":
		data = map[string]any{
			"today":           tc.Today.Format("2006-01-02"),
			"properties":      run("list_properties", `{}`),
			"alerts":          run("list_alerts", `{"limit":10}`),
			"upcoming_stays":  run("search_stays", fmt.Sprintf(`{"date_from":%q,"limit":10}`, tc.Today.Format("2006-01-02"))),
			"guest_questions": run("list_guest_questions", `{"status":"open","limit":10}`),
		}
	case "ubyhost://workspace/properties":
		data = run("list_properties", `{}`)
	case "ubyhost://workspace/alerts":
		data = run("list_alerts", `{"limit":25}`)
	case "ubyhost://workspace/stay-fees":
		data = run("get_stay_fees_summary", `{}`)
	case "ubyhost://workspace/guest-questions":
		data = run("list_guest_questions", `{"status":"open","limit":25}`)
	case "ubyhost://workspace/exceptions":
		data = run("list_exceptions", `{"limit":25}`)
	case "ubyhost://workspace/zero-touch":
		data = run("get_zero_touch_summary", `{"window_days":30}`)
	default:
		return nil, &RPCError{Code: ErrCodeInvalidParams, Message: "unknown resource uri: " + p.URI}
	}
	raw, _ := json.MarshalIndent(data, "", "  ")
	return map[string]any{
		"contents": []ResourceContent{{URI: p.URI, MimeType: "application/json", Text: string(raw)}},
	}, nil
}

func (s *Server) listPrompts() []Prompt {
	return []Prompt{
		{
			Name:        "daily_host_briefing",
			Description: "Inspect today's arrivals, pending police registrations, open alerts, upcoming cleanings, and unanswered Leon guest questions.",
		},
		{
			Name:        "draft_stay_invoice",
			Description: "Check invoice readiness for a stay and prepare a pre-filled draft invoice for host review.",
			Arguments: []PromptArgument{
				{Name: "stay_query", Description: "Stay ID, guest summary, property name, or dates.", Required: true},
				{Name: "price_czk", Description: "Optional accommodation total in CZK.", Required: false},
			},
		},
		{
			Name:        "audit_leon_guest_qa",
			Description: "Review open questions guests asked Leon and compare them against the property's published guide cards to suggest improvements.",
			Arguments: []PromptArgument{
				{Name: "property_id", Description: "Optional property ID to focus on.", Required: false},
			},
		},
		{
			Name:        "triage_exceptions",
			Description: "Triage all open canonical operational exceptions, check UbyPort filing readiness on affected stays, and propose prioritized recovery actions.",
		},
		{
			Name:        "close_leon_loop",
			Description: "Close the Havel <-> Leon self-learning loop by reviewing unanswered guest questions and drafting property guide cards for host approval.",
			Arguments: []PromptArgument{
				{Name: "property_id", Description: "Optional property ID to focus on.", Required: false},
			},
		},
	}
}

func (s *Server) getPrompt(rawParams json.RawMessage) (any, *RPCError) {
	var p struct {
		Name      string            `json:"name"`
		Arguments map[string]string `json:"arguments"`
	}
	if err := json.Unmarshal(rawParams, &p); err != nil || p.Name == "" {
		return nil, &RPCError{Code: ErrCodeInvalidParams, Message: "prompt name is required"}
	}
	var text string
	switch p.Name {
	case "daily_host_briefing":
		text = "Use list_alerts, search_stays (for the next 7 days), list_cleaning, and list_guest_questions to produce a concise, calm daily host briefing highlighting only items that need action."
	case "draft_stay_invoice":
		q := strings.TrimSpace(p.Arguments["stay_query"])
		price := strings.TrimSpace(p.Arguments["price_czk"])
		text = fmt.Sprintf("Find the stay matching %q using search_stays, call get_invoice_readiness, and then call propose_action_plan with prepare_invoice_draft (price hint: %q). Never issue directly; stop at the draft for host review.", q, price)
	case "audit_leon_guest_qa":
		pid := strings.TrimSpace(p.Arguments["property_id"])
		text = fmt.Sprintf("Call list_guest_questions (property_id: %q) and list_property_guide_cards to identify recurring guest questions Leon could not answer and propose clear new guide card topics.", pid)
	case "triage_exceptions":
		text = "Call list_exceptions and get_zero_touch_summary. For any exception tied to a stay, call check_filing_readiness. Present critical issues first, specify who needs to fix each one (guest, host, or system), and propose reversible fixes via propose_action_plan."
	case "close_leon_loop":
		pid := strings.TrimSpace(p.Arguments["property_id"])
		text = fmt.Sprintf("Call list_guest_questions (property_id: %q) and list_property_guide_cards to find unanswered or repeated guest questions, then call draft_guide_card_from_question for each clear gap so the host can review and publish the new guide cards.", pid)
	default:
		return nil, &RPCError{Code: ErrCodeInvalidParams, Message: "unknown prompt: " + p.Name}
	}
	return map[string]any{
		"description": p.Name,
		"messages": []PromptMessage{
			{Role: "user", Content: TextContent{Type: "text", Text: text}},
		},
	}, nil
}
