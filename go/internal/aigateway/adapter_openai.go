package aigateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// OpenAIAdapter speaks the OpenAI Chat Completions wire protocol, which works
// across OpenAI, Mistral, Groq, OpenRouter, DeepSeek, xAI, Together, Fireworks,
// Perplexity, Ollama, Azure OpenAI, vLLM, and any custom OpenAI-compatible API.
type OpenAIAdapter struct {
	ClientFactory func(ProviderConfig) *http.Client
	Sleep         func(time.Duration)
}

func (a *OpenAIAdapter) httpClient(target ProviderConfig) *http.Client {
	if a.ClientFactory != nil {
		return a.ClientFactory(target)
	}
	return NewSecureHTTPClient(target.Timeout, nil, target.AllowInsecure)
}

func (a *OpenAIAdapter) sleep(d time.Duration) {
	if a.Sleep != nil {
		a.Sleep(d)
		return
	}
	time.Sleep(d)
}

func (a *OpenAIAdapter) Send(ctx context.Context, target ProviderConfig, req TurnRequest, onEvent StreamCallback) (TurnResponse, error) {
	body, err := marshalOpenAIBody(target, req)
	if err != nil {
		return TurnResponse{}, &Error{Reason: "marshal", Provider: target.Name}
	}
	endpoint := strings.TrimRight(target.BaseURL, "/")
	if !strings.HasSuffix(endpoint, "/chat/completions") {
		endpoint += "/chat/completions"
	}
	client := a.httpClient(target)
	maxAttempts := 2
	if req.Stream && onEvent != nil {
		maxAttempts = 1
	}
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		hr, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return TurnResponse{}, &Error{Reason: "invalid_endpoint", Provider: target.Name}
		}
		headerName := target.AuthHeader
		if headerName == "" {
			headerName = "Authorization"
		}
		prefix := target.AuthPrefix
		if target.AuthHeader == "" && prefix == "" {
			prefix = "Bearer "
		}
		if target.APIKey != "" {
			hr.Header.Set(headerName, prefix+target.APIKey)
		}
		hr.Header.Set("Content-Type", "application/json")
		if req.Stream && onEvent != nil {
			hr.Header.Set("Accept", "text/event-stream")
		}
		for k, v := range target.ExtraHeaders {
			hr.Header.Set(k, v)
		}
		res, err := client.Do(hr)
		if err != nil {
			if ctx.Err() != nil {
				return TurnResponse{}, &Error{Reason: "timeout", Provider: target.Name, Retryable: true}
			}
			lastErr = &Error{Reason: "network", Provider: target.Name, Retryable: true}
			if attempt < maxAttempts {
				a.sleep(500 * time.Millisecond)
				continue
			}
			return TurnResponse{}, lastErr
		}
		if res.StatusCode >= 300 {
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
			res.Body.Close()
			retry := isRetryableStatus(res.StatusCode)
			lastErr = &Error{Reason: "status", Provider: target.Name, Status: res.StatusCode, Retryable: retry}
			if attempt < maxAttempts && retry {
				a.sleep(retryAfterDelay(res.Header))
				continue
			}
			return TurnResponse{}, lastErr
		}
		reqID := res.Header.Get("x-request-id")
		if req.Stream && onEvent != nil {
			out, serr := decodeOpenAIStream(res.Body, target, reqID, onEvent)
			res.Body.Close()
			return out, serr
		}
		raw, rerr := io.ReadAll(io.LimitReader(res.Body, 8<<20))
		res.Body.Close()
		if rerr != nil {
			lastErr = &Error{Reason: "read", Provider: target.Name, Retryable: true}
			if attempt < maxAttempts {
				a.sleep(500 * time.Millisecond)
				continue
			}
			return TurnResponse{}, lastErr
		}
		return decodeOpenAIJSON(raw, target, reqID)
	}
	return TurnResponse{}, lastErr
}

func marshalOpenAIBody(target ProviderConfig, req TurnRequest) ([]byte, error) {
	payload := map[string]any{
		"model":      target.Model,
		"max_tokens": req.MaxTokens,
	}
	if req.Temperature != nil {
		payload["temperature"] = *req.Temperature
	} else {
		payload["temperature"] = 0.2
	}
	effort := strings.ToLower(strings.TrimSpace(req.ReasoningEffort))
	if effort == "" {
		effort = strings.ToLower(strings.TrimSpace(target.ReasoningEffort))
	}
	if effort != "" {
		payload["reasoning_effort"] = effort
	}
	if req.Stream {
		payload["stream"] = true
		if target.Name == "openai" || target.Name == "openrouter" || target.Name == "groq" {
			payload["stream_options"] = map[string]any{"include_usage": true}
		}
	}

	msgs := make([]map[string]any, 0, len(req.Messages)+1)
	if len(req.System) > 0 {
		msgs = append(msgs, map[string]any{
			"role":    "system",
			"content": strings.Join(req.System, "\n\n"),
		})
	}
	for _, m := range req.Messages {
		switch m.Role {
		case "tool":
			for _, tr := range m.ToolResults {
				msgs = append(msgs, map[string]any{
					"role":         "tool",
					"tool_call_id": tr.ToolCallID,
					"name":         tr.Name,
					"content":      tr.Content,
				})
			}
		case "assistant":
			entry := map[string]any{"role": "assistant"}
			if m.Content != "" {
				entry["content"] = m.Content
			} else if len(m.ToolCalls) > 0 {
				entry["content"] = nil
			} else {
				entry["content"] = ""
			}
			if len(m.ToolCalls) > 0 {
				tcs := make([]map[string]any, 0, len(m.ToolCalls))
				for _, tc := range m.ToolCalls {
					args := string(tc.Arguments)
					if strings.TrimSpace(args) == "" {
						args = "{}"
					}
					tcs = append(tcs, map[string]any{
						"id":   tc.ID,
						"type": "function",
						"function": map[string]any{
							"name":      tc.Name,
							"arguments": args,
						},
					})
				}
				entry["tool_calls"] = tcs
			}
			msgs = append(msgs, entry)
		default:
			msgs = append(msgs, map[string]any{"role": "user", "content": m.Content})
		}
	}
	payload["messages"] = msgs

	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, td := range req.Tools {
			var params any = map[string]any{"type": "object", "properties": map[string]any{}}
			if len(td.Parameters) > 0 {
				_ = json.Unmarshal(td.Parameters, &params)
			}
			tools = append(tools, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        td.Name,
					"description": td.Description,
					"parameters":  params,
				},
			})
		}
		payload["tools"] = tools
		payload["tool_choice"] = "auto"
	} else if len(req.ResponseSchema) > 0 {
		payload["response_format"] = map[string]any{
			"type": "json_schema",
			"json_schema": map[string]any{
				"name":   "reply",
				"schema": json.RawMessage(req.ResponseSchema),
				"strict": true,
			},
		}
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func decodeOpenAIJSON(raw []byte, target ProviderConfig, reqID string) (TurnResponse, error) {
	var w struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content   any `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		return TurnResponse{}, &Error{Reason: "bad_json", Provider: target.Name}
	}
	out := TurnResponse{
		Provider:  target.Name,
		Model:     target.Model,
		RequestID: reqID,
		Usage: Usage{
			InputTokens:  w.Usage.PromptTokens,
			OutputTokens: w.Usage.CompletionTokens,
		},
	}
	if len(w.Choices) > 0 {
		ch := w.Choices[0]
		out.StopReason = ch.FinishReason
		out.Text = extractOpenAIText(ch.Message.Content)
		for i, tc := range ch.Message.ToolCalls {
			id := tc.ID
			if id == "" {
				id = fmt.Sprintf("call_%d", i+1)
			}
			args := strings.TrimSpace(tc.Function.Arguments)
			if args == "" {
				args = "{}"
			}
			out.ToolCalls = append(out.ToolCalls, ToolCall{
				ID:        id,
				Name:      tc.Function.Name,
				Arguments: json.RawMessage(args),
			})
		}
	}
	return out, nil
}

func decodeOpenAIStream(r io.Reader, target ProviderConfig, reqID string, onEvent StreamCallback) (TurnResponse, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64<<10), 2<<20)

	var text strings.Builder
	type accTool struct {
		id   string
		name string
		args strings.Builder
	}
	tools := map[int]*accTool{}
	var usage Usage
	stopReason := ""

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var chunk struct {
			Choices []struct {
				FinishReason string `json:"finish_reason"`
				Delta        struct {
					Content   any `json:"content"`
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int64 `json:"prompt_tokens"`
				CompletionTokens int64 `json:"completion_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if chunk.Usage != nil {
			usage.InputTokens = chunk.Usage.PromptTokens
			usage.OutputTokens = chunk.Usage.CompletionTokens
		}
		for _, ch := range chunk.Choices {
			if ch.FinishReason != "" {
				stopReason = ch.FinishReason
			}
			if deltaText := extractOpenAIText(ch.Delta.Content); deltaText != "" {
				text.WriteString(deltaText)
				if err := onEvent(StreamEvent{Type: "delta", Delta: deltaText}); err != nil {
					return TurnResponse{}, err
				}
			}
			for _, tc := range ch.Delta.ToolCalls {
				at := tools[tc.Index]
				if at == nil {
					at = &accTool{}
					tools[tc.Index] = at
				}
				if tc.ID != "" {
					at.id = tc.ID
				}
				if tc.Function.Name != "" {
					at.name = tc.Function.Name
				}
				if tc.Function.Arguments != "" {
					at.args.WriteString(tc.Function.Arguments)
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return TurnResponse{}, &Error{Reason: "stream_read", Provider: target.Name, Retryable: true}
	}
	var idxs []int
	for idx := range tools {
		idxs = append(idxs, idx)
	}
	sort.Ints(idxs)
	var calls []ToolCall
	for i, idx := range idxs {
		at := tools[idx]
		id := at.id
		if id == "" {
			id = fmt.Sprintf("call_%d", i+1)
		}
		args := strings.TrimSpace(at.args.String())
		if args == "" {
			args = "{}"
		}
		tc := ToolCall{ID: id, Name: at.name, Arguments: json.RawMessage(args)}
		calls = append(calls, tc)
		if err := onEvent(StreamEvent{Type: "tool_call", ToolCall: &tc}); err != nil {
			return TurnResponse{}, err
		}
	}
	_ = onEvent(StreamEvent{Type: "done"})
	return TurnResponse{
		Text:       text.String(),
		ToolCalls:  calls,
		StopReason: stopReason,
		Usage:      usage,
		Provider:   target.Name,
		Model:      target.Model,
		RequestID:  reqID,
	}, nil
}

// extractOpenAIText extracts plain reply text from either a string content value
// or a structured content chunk array (such as Mistral Large 4 reasoning models,
// which return {"type":"thinking",...} alongside {"type":"text","text":"..."}).
func extractOpenAIText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		var b strings.Builder
		for _, item := range x {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			typ, _ := m["type"].(string)
			if typ != "" && typ != "text" && typ != "output_text" {
				continue
			}
			if s, ok := m["text"].(string); ok {
				b.WriteString(s)
			}
		}
		return b.String()
	default:
		return ""
	}
}
