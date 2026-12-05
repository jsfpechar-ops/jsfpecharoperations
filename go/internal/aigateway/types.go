// Package aigateway is UbyHost's in-process AI gateway.
//
// It routes every AI feature through one security, budget, DLP, and logging
// boundary while supporting any model provider and API key:
//   - Anthropic Messages API (protocol "anthropic")
//   - OpenAI-compatible Chat Completions (protocol "openai": OpenAI, Mistral,
//     Groq, OpenRouter, DeepSeek, xAI, Together, Fireworks, Perplexity,
//     Ollama, Azure/vLLM, or any custom endpoint)
//   - Google Gemini GenerateContent API (protocol "gemini")
//
// No prompt text, reply text, or API key is ever written to logs or errors.
package aigateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// Protocol selects the wire format spoken to an upstream model endpoint.
type Protocol string

const (
	ProtocolAnthropic Protocol = "anthropic"
	ProtocolOpenAI    Protocol = "openai"
	ProtocolGemini    Protocol = "gemini"
)

// Error classifies gateway refusals and upstream failures without leaking body text.
type Error struct {
	Reason    string
	Provider  string
	Status    int
	Disabled  bool
	Budget    bool
	Retryable bool
}

func (e *Error) Error() string {
	if e.Provider != "" && e.Status > 0 {
		return fmt.Sprintf("ai gateway %s: %s (status %d)", e.Provider, e.Reason, e.Status)
	}
	if e.Provider != "" {
		return fmt.Sprintf("ai gateway %s: %s", e.Provider, e.Reason)
	}
	return "ai gateway: " + e.Reason
}

// AsError extracts *Error from err if present.
func AsError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return nil
}

// ToolDef describes one callable tool offered to the model.
type ToolDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"` // JSON Schema object
}

// ToolCall is one tool invocation requested by the model.
type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// ToolResult is the serialized result of executing one ToolCall.
type ToolResult struct {
	ToolCallID string `json:"tool_call_id"`
	Name       string `json:"name"`
	Content    string `json:"content"`
	IsError    bool   `json:"is_error,omitempty"`
}

// Message is one provider-agnostic conversation turn.
// Role is "user", "assistant", or "tool".
type Message struct {
	Role        string       `json:"role"`
	Content     string       `json:"content,omitempty"`
	ToolCalls   []ToolCall   `json:"tool_calls,omitempty"`
	ToolResults []ToolResult `json:"tool_results,omitempty"`
}

// Usage records token counts returned by an upstream model call.
type Usage struct {
	InputTokens              int64
	CacheCreationInputTokens int64
	CacheReadInputTokens     int64
	OutputTokens             int64
}

// TurnRequest is one model turn sent through the gateway.
type TurnRequest struct {
	Feature         string
	Key             *string // optional per-key budget bucket (e.g. apartment id)
	System          []string
	Messages        []Message
	Tools           []ToolDef
	ResponseSchema  json.RawMessage // optional strict JSON schema (non-tool structured mode)
	MaxTokens       int
	Temperature     *float64
	ReasoningEffort string // optional override ("low", "medium", "high"); falls back to ProviderConfig.ReasoningEffort
	Stream          bool
}

// TurnResponse is one normalized model response.
type TurnResponse struct {
	Text       string
	ToolCalls  []ToolCall
	StopReason string
	Usage      Usage
	Provider   string
	Model      string
	RequestID  string
}

// StreamEvent is emitted incrementally while streaming a model turn.
type StreamEvent struct {
	Type     string    // "delta", "tool_call", "done"
	Delta    string    // text chunk for Type == "delta"
	ToolCall *ToolCall // populated for Type == "tool_call"
}

// StreamCallback receives incremental stream events. Returning an error cancels processing.
type StreamCallback func(StreamEvent) error

// Adapter talks one wire protocol to an upstream provider.
type Adapter interface {
	Send(ctx context.Context, target ProviderConfig, req TurnRequest, onEvent StreamCallback) (TurnResponse, error)
}
