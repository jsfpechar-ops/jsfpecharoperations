package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/actions"
)

const (
	ProtocolVersion = "2025-03-26"
	ServerName      = "ubyhost-mcp"
	ServerVersion   = "1.0.0"

	maxBodyBytes = 256 << 10 // 256 KiB
)

// Standard JSON-RPC 2.0 error codes.
const (
	rpcParseError     = -32700
	rpcInvalidRequest = -32600
	rpcMethodNotFound = -32601
	rpcInvalidParams  = -32602
	rpcInternalError  = -32603
)

// ServerDeps configures the MCP HTTP handler.
type ServerDeps struct {
	Pool         *pgxpool.Pool
	Getenv       func(string) string
	Tokens       TokenStore
	OwnerAllowed func(ctx context.Context, ownerID int64) (bool, error)
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// ToolDefinition is one MCP tool descriptor returned by tools/list.
type ToolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// ToolDefinitions returns the JSON Schema definitions for all 6 UbyHost MCP tools.
func ToolDefinitions() []ToolDefinition {
	return []ToolDefinition{
		{
			Name:        "list_arrivals",
			Description: "List upcoming active non-demo reservations over the next 1 to 30 days (default 7), including guest completion counts and UbyPort filing state.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"days_ahead": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"maximum":     30,
						"default":     7,
						"description": "Number of days ahead to include (1 to 30, default 7).",
					},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "get_filing_status",
			Description: "Summarize pending, ready, accepted, failed, and overdue UbyPort police filings across your active properties. Never returns raw document numbers.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{},
				"additionalProperties": false,
			},
		},
		{
			Name:        "get_stay_fee_summary",
			Description: "Calculate monthly nights, guests, and municipal stay fee totals across your active properties.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"year": map[string]any{
						"type":        "integer",
						"minimum":     2000,
						"maximum":     2100,
						"description": "4-digit year (defaults to current UTC year).",
					},
					"month": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"maximum":     12,
						"description": "Month number 1 to 12 (defaults to current UTC month).",
					},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "get_guest_link",
			Description: "Return the permanent guest check-in URL and PIN for one of your active properties.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"apartment_id": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"description": "ID of the property you own.",
					},
				},
				"required":             []string{"apartment_id"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "draft_guest_message",
			Description: "Draft a ready-to-send guest check-in message with the check-in URL and PIN in Czech (cs) or English (en).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"apartment_id": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"description": "ID of the property you own.",
					},
					"lang": map[string]any{
						"type":        "string",
						"enum":        []string{"cs", "en"},
						"default":     "en",
						"description": "Message language: cs or en.",
					},
				},
				"required":             []string{"apartment_id"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "create_stay",
			Description: "Preview or create a manual reservation for one of your properties. Defaults to dry_run=true for safety; set dry_run=false only after host confirmation. Writes an audit row on creation.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"apartment_id": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"description": "ID of the property you own.",
					},
					"date_from": map[string]any{
						"type":        "string",
						"pattern":     "^20[0-9]{2}-[0-9]{2}-[0-9]{2}$",
						"description": "Arrival date in YYYY-MM-DD format.",
					},
					"date_to": map[string]any{
						"type":        "string",
						"pattern":     "^20[0-9]{2}-[0-9]{2}-[0-9]{2}$",
						"description": "Departure date in YYYY-MM-DD format (must be after date_from).",
					},
					"guest_count": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"maximum":     20,
						"default":     1,
						"description": "Expected guest count (1 to 20).",
					},
					"guest_email": map[string]any{
						"type":        "string",
						"description": "Optional guest email address.",
					},
					"note": map[string]any{
						"type":        "string",
						"description": "Optional host note.",
					},
					"idempotency_key": map[string]any{
						"type":        "string",
						"description": "Optional idempotency key to prevent duplicate stays.",
					},
					"dry_run": map[string]any{
						"type":        "boolean",
						"default":     true,
						"description": "When true (default), previews the stay without writing to the database.",
					},
				},
				"required":             []string{"apartment_id", "date_from", "date_to"},
				"additionalProperties": false,
			},
		},
	}
}

func extractBearer(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) < 7 || !strings.EqualFold(auth[:7], "Bearer ") {
		return ""
	}
	return strings.TrimSpace(auth[7:])
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeRPCError(w http.ResponseWriter, id json.RawMessage, code int, msg string, data any) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	writeJSON(w, http.StatusOK, rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &rpcError{Code: code, Message: msg, Data: data},
	})
}

func writeRPCResult(w http.ResponseWriter, id json.RawMessage, result any) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	writeJSON(w, http.StatusOK, rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	})
}

// Handler returns the Streamable HTTP JSON-RPC 2.0 handler for POST /mcp.
func Handler(deps ServerDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !Enabled(deps.Getenv) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
			return
		}

		rawBearer := extractBearer(r)
		if rawBearer == "" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="ubyhost-mcp"`)
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}

		store := deps.Tokens
		if store == nil {
			store = PGTokenStore{Pool: deps.Pool}
		}
		ownerID, prefix, ok, err := AuthenticateBearerWithStore(r.Context(), store, rawBearer)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
			return
		}
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer realm="ubyhost-mcp"`)
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}

		checkAllowed := deps.OwnerAllowed
		if checkAllowed == nil {
			checkAllowed = func(ctx context.Context, id int64) (bool, error) {
				return OwnerAllowed(ctx, deps.Pool, deps.Getenv, id)
			}
		}
		allowed, err := checkAllowed(r.Context(), ownerID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
			return
		}
		if !allowed {
			writeJSON(w, http.StatusForbidden, map[string]string{
				"error":   actions.ErrPlanRequired,
				"message": "UbyHost MCP requires an active Max plan.",
			})
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			writeRPCError(w, nil, rpcParseError, "Parse error", nil)
			return
		}
		var req rpcRequest
		if err := json.Unmarshal(body, &req); err != nil {
			writeRPCError(w, nil, rpcParseError, "Parse error", nil)
			return
		}
		if req.JSONRPC != "2.0" || strings.TrimSpace(req.Method) == "" {
			writeRPCError(w, req.ID, rpcInvalidRequest, "Invalid Request", nil)
			return
		}

		switch req.Method {
		case "initialize":
			writeRPCResult(w, req.ID, map[string]any{
				"protocolVersion": ProtocolVersion,
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]string{
					"name":    ServerName,
					"version": ServerVersion,
				},
			})
			return

		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
			return

		case "tools/list":
			writeRPCResult(w, req.ID, map[string]any{
				"tools": ToolDefinitions(),
			})
			return

		case "tools/call":
			actor := actions.Actor{
				Type:        actions.ActorMCP,
				OwnerUserID: ownerID,
				GrantID:     prefix,
			}
			handleToolCall(w, r.Context(), deps, actor, req.ID, req.Params)
			return

		default:
			writeRPCError(w, req.ID, rpcMethodNotFound, "Method not found", nil)
			return
		}
	}
}

type toolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func mcpTextResult(payload any, isError bool) map[string]any {
	raw, _ := json.MarshalIndent(payload, "", "  ")
	return map[string]any{
		"content": []map[string]string{
			{"type": "text", "text": string(raw)},
		},
		"isError": isError,
	}
}

func handleToolCall(w http.ResponseWriter, ctx context.Context, deps ServerDeps, actor actions.Actor, id json.RawMessage, rawParams json.RawMessage) {
	var params toolCallParams
	if err := json.Unmarshal(rawParams, &params); err != nil || strings.TrimSpace(params.Name) == "" {
		writeRPCError(w, id, rpcInvalidParams, "Invalid params", nil)
		return
	}
	args := params.Arguments
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}

	var (
		res any
		err error
	)
	switch params.Name {
	case "list_arrivals":
		var in struct {
			DaysAhead int `json:"days_ahead"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			writeRPCError(w, id, rpcInvalidParams, "Invalid arguments for list_arrivals", nil)
			return
		}
		res, err = actions.ListArrivals(ctx, deps.Pool, actor, in.DaysAhead)

	case "get_filing_status":
		res, err = actions.GetFilingStatus(ctx, deps.Pool, actor)

	case "get_stay_fee_summary":
		var in struct {
			Year  int `json:"year"`
			Month int `json:"month"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			writeRPCError(w, id, rpcInvalidParams, "Invalid arguments for get_stay_fee_summary", nil)
			return
		}
		res, err = actions.GetStayFeeSummary(ctx, deps.Pool, actor, in.Year, in.Month)

	case "get_guest_link":
		var in struct {
			ApartmentID int64 `json:"apartment_id"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			writeRPCError(w, id, rpcInvalidParams, "Invalid arguments for get_guest_link", nil)
			return
		}
		res, err = actions.GetGuestLink(ctx, deps.Pool, deps.Getenv, actor, in.ApartmentID)

	case "draft_guest_message":
		var in struct {
			ApartmentID int64  `json:"apartment_id"`
			Lang        string `json:"lang"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			writeRPCError(w, id, rpcInvalidParams, "Invalid arguments for draft_guest_message", nil)
			return
		}
		res, err = actions.DraftGuestMessage(ctx, deps.Pool, deps.Getenv, actor, in.ApartmentID, in.Lang)

	case "create_stay":
		var in struct {
			ApartmentID    int64  `json:"apartment_id"`
			DateFrom       string `json:"date_from"`
			DateTo         string `json:"date_to"`
			GuestCount     int    `json:"guest_count"`
			GuestEmail     string `json:"guest_email"`
			Note           string `json:"note"`
			IdempotencyKey string `json:"idempotency_key"`
			DryRun         *bool  `json:"dry_run"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			writeRPCError(w, id, rpcInvalidParams, "Invalid arguments for create_stay", nil)
			return
		}
		// Safety default: dry_run defaults to true unless explicitly set to false.
		dryRun := true
		if in.DryRun != nil {
			dryRun = *in.DryRun
		}
		res, err = actions.CreateStay(ctx, deps.Pool, actor, actions.CreateStayInput{
			ApartmentID:    in.ApartmentID,
			DateFrom:       in.DateFrom,
			DateTo:         in.DateTo,
			GuestCount:     in.GuestCount,
			GuestEmail:     in.GuestEmail,
			Note:           in.Note,
			IdempotencyKey: in.IdempotencyKey,
		}, dryRun)

	default:
		writeRPCError(w, id, rpcInvalidParams, "Unknown tool: "+params.Name, nil)
		return
	}

	if err != nil {
		if ae, ok := actions.AsActionError(err); ok {
			writeRPCResult(w, id, mcpTextResult(ae, true))
			return
		}
		writeRPCError(w, id, rpcInternalError, "Internal error", nil)
		return
	}
	writeRPCResult(w, id, mcpTextResult(res, false))
}
