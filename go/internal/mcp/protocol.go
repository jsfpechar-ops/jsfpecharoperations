// Package mcp implements UbyHost's Model Context Protocol (MCP) server
// (JSON-RPC 2.0, MCP protocol 2025-03-26) over both Streamable HTTP (/mcp)
// and stdio (cmd/ubyhost-mcp), with zero external dependencies.
package mcp

import "encoding/json"

const (
	// ProtocolVersion is the MCP specification version advertised on initialize.
	ProtocolVersion = "2025-03-26"
	// ServerName is the canonical MCP server identifier.
	ServerName = "ubyhost-mcp"
	// ServerVersion is the MCP server implementation version.
	ServerVersion = "1.0.0"
)

// Standard JSON-RPC 2.0 error codes.
const (
	ErrCodeParse          = -32700
	ErrCodeInvalidRequest = -32600
	ErrCodeMethodNotFound = -32601
	ErrCodeInvalidParams  = -32602
	ErrCodeInternal       = -32603
)

// RPCRequest is one incoming JSON-RPC 2.0 message.
type RPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// RPCError is one JSON-RPC 2.0 error object.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// RPCResponse is one outgoing JSON-RPC 2.0 message.
type RPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// Tool is one MCP tool descriptor returned by tools/list.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

// TextContent is one MCP text content block.
type TextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// ToolCallResult is returned by tools/call.
type ToolCallResult struct {
	Content []TextContent `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

// Resource describes one read-only workspace snapshot exposed by resources/list.
type Resource struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description"`
	MimeType    string `json:"mimeType"`
}

// ResourceContent is returned by resources/read.
type ResourceContent struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType"`
	Text     string `json:"text"`
}

// PromptArgument describes one parameter for an MCP prompt template.
type PromptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required,omitempty"`
}

// Prompt describes one reusable host workflow exposed by prompts/list.
type Prompt struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Arguments   []PromptArgument `json:"arguments,omitempty"`
}

// PromptMessage is one message inside a prompts/get response.
type PromptMessage struct {
	Role    string      `json:"role"`
	Content TextContent `json:"content"`
}
