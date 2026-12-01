package aigateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// AnthropicAdapter speaks the Anthropic Messages API (/v1/messages).
type AnthropicAdapter struct {
	ClientFactory func(ProviderConfig) *http.Client
	Sleep         func(time.Duration)
}

func (a *AnthropicAdapter) httpClient(target ProviderConfig) *http.Client {
	if a.ClientFactory != nil {
		return a.ClientFactory(target)
	}
	return NewSecureHTTPClient(target.Timeout, nil, target.AllowInsecure)
}

func (a *AnthropicAdapter) sleep(d time.Duration) {
	if a.Sleep != nil {
		a.Sleep(d)
		return
	}
	time.Sleep(d)
}

func (a *AnthropicAdapter) Send(ctx context.Context, target ProviderConfig, req TurnRequest, onEvent StreamCallback) (TurnResponse, error) {
	body, err := marshalAnthropicBody(target, req)
	if err != nil {
		return TurnResponse{}, &Error{Reason: "marshal", Provider: target.Name}
	}
	endpoint := strings.TrimRight(target.BaseURL, "/")
	if !strings.HasSuffix(endpoint, "/v1/messages") {
		endpoint += "/v1/messages"
	}
	client := a.httpClient(target)
	var lastErr error
	maxAttempts := 2
	if req.Stream && onEvent != nil {
		maxAttempts = 1
	}
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		hr, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return TurnResponse{}, &Error{Reason: "invalid_endpoint", Provider: target.Name}
		}
		headerName := target.AuthHeader
		if headerName == "" {
			headerName = "x-api-key"
		}
		if target.APIKey != "" {
			hr.Header.Set(headerName, target.AuthPrefix+target.APIKey)
		}
		hr.Header.Set("anthropic-version", "2023-06-01")
		hr.Header.Set("content-type", "application/json")
		if req.Stream && onEvent != nil {
			hr.Header.Set("accept", "text/event-stream")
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
		reqID := res.Header.Get("request-id")
		if req.Stream && onEvent != nil {
			out, serr := decodeAnthropicStream(res.Body, target, reqID, onEvent)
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
		return decodeAnthropicJSON(raw, target, reqID)
	}
	return TurnResponse{}, lastErr
}

func marshalAnthropicBody(target ProviderConfig, req TurnRequest) ([]byte, error) {
	payload := map[string]any{
		"model":      target.Model,
		"max_tokens": req.MaxTokens,
	}
	if req.Stream {
		payload["stream"] = true
	}
	if req.Temperature != nil {
		payload["temperature"] = *req.Temperature
	}
	if len(req.System) > 0 {
		blocks := make([]map[string]any, 0, len(req.System))
		for i, s := range req.System {
			b := map[string]any{"type": "text", "text": s}
			if i == len(req.System)-1 {
				b["cache_control"] = map[string]string{"type": "ephemeral"}
			}
			blocks = append(blocks, b)
		}
		payload["system"] = blocks
	}
	msgs := make([]map[string]any, 0, len(req.Messages))
	for _, m := range req.Messages {
		switch m.Role {
		case "tool":
			var blocks []map[string]any
			for _, tr := range m.ToolResults {
				b := map[string]any{
					"type":        "tool_result",
					"tool_use_id": tr.ToolCallID,
					"content":     tr.Content,
				}
				if tr.IsError {
					b["is_error"] = true
				}
				blocks = append(blocks, b)
			}
			if len(blocks) > 0 {
				msgs = append(msgs, map[string]any{"role": "user", "content": blocks})
			}
		case "assistant":
			if len(m.ToolCalls) > 0 {
				var blocks []map[string]any
				if strings.TrimSpace(m.Content) != "" {
					blocks = append(blocks, map[string]any{"type": "text", "text": m.Content})
				}
				for _, tc := range m.ToolCalls {
					var input any = map[string]any{}
					if len(tc.Arguments) > 0 {
						_ = json.Unmarshal(tc.Arguments, &input)
					}
					blocks = append(blocks, map[string]any{
						"type":  "tool_use",
						"id":    tc.ID,
						"name":  tc.Name,
						"input": input,
					})
				}
				msgs = append(msgs, map[string]any{"role": "assistant", "content": blocks})
			} else {
				msgs = append(msgs, map[string]any{"role": "assistant", "content": m.Content})
			}
		default:
			msgs = append(msgs, map[string]any{"role": "user", "content": m.Content})
		}
	}
	payload["messages"] = msgs

	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, td := range req.Tools {
			var schema any = map[string]any{"type": "object", "properties": map[string]any{}}
			if len(td.Parameters) > 0 {
				_ = json.Unmarshal(td.Parameters, &schema)
			}
			tools = append(tools, map[string]any{
				"name":         td.Name,
				"description":  td.Description,
				"input_schema": schema,
			})
		}
		payload["tools"] = tools
	} else if len(req.ResponseSchema) > 0 {
		payload["output_config"] = map[string]any{
			"effort": "low",
			"format": map[string]any{
				"type":   "json_schema",
				"schema": json.RawMessage(req.ResponseSchema),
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

func decodeAnthropicJSON(raw []byte, target ProviderConfig, reqID string) (TurnResponse, error) {
	var w struct {
		Content []struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
		Usage      struct {
			InputTokens              int64 `json:"input_tokens"`
			CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
			CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
			OutputTokens             int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		return TurnResponse{}, &Error{Reason: "bad_json", Provider: target.Name}
	}
	var text strings.Builder
	var calls []ToolCall
	for _, b := range w.Content {
		switch b.Type {
		case "text":
			text.WriteString(b.Text)
		case "tool_use":
			args := b.Input
			if len(args) == 0 {
				args = json.RawMessage(`{}`)
			}
			calls = append(calls, ToolCall{ID: b.ID, Name: b.Name, Arguments: args})
		}
	}
	return TurnResponse{
		Text:       text.String(),
		ToolCalls:  calls,
		StopReason: w.StopReason,
		Provider:   target.Name,
		Model:      target.Model,
		RequestID:  reqID,
		Usage: Usage{
			InputTokens:              w.Usage.InputTokens,
			CacheCreationInputTokens: w.Usage.CacheCreationInputTokens,
			CacheReadInputTokens:     w.Usage.CacheReadInputTokens,
			OutputTokens:             w.Usage.OutputTokens,
		},
	}, nil
}

func decodeAnthropicStream(r io.Reader, target ProviderConfig, reqID string, onEvent StreamCallback) (TurnResponse, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64<<10), 2<<20)

	var text strings.Builder
	type partialTool struct {
		id   string
		name string
		args strings.Builder
	}
	activeTools := map[int]*partialTool{}
	var toolOrder []int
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
		var ev struct {
			Type    string `json:"type"`
			Index   int    `json:"index"`
			Message struct {
				Usage struct {
					InputTokens              int64 `json:"input_tokens"`
					CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
					CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
				} `json:"usage"`
			} `json:"message"`
			ContentBlock struct {
				Type string `json:"type"`
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"content_block"`
			Delta struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				PartialJSON string `json:"partial_json"`
				StopReason  string `json:"stop_reason"`
			} `json:"delta"`
			Usage struct {
				OutputTokens int64 `json:"output_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			continue
		}
		switch ev.Type {
		case "message_start":
			usage.InputTokens = ev.Message.Usage.InputTokens
			usage.CacheCreationInputTokens = ev.Message.Usage.CacheCreationInputTokens
			usage.CacheReadInputTokens = ev.Message.Usage.CacheReadInputTokens
		case "content_block_start":
			if ev.ContentBlock.Type == "tool_use" {
				activeTools[ev.Index] = &partialTool{id: ev.ContentBlock.ID, name: ev.ContentBlock.Name}
				toolOrder = append(toolOrder, ev.Index)
			}
		case "content_block_delta":
			if ev.Delta.Type == "text_delta" && ev.Delta.Text != "" {
				text.WriteString(ev.Delta.Text)
				if err := onEvent(StreamEvent{Type: "delta", Delta: ev.Delta.Text}); err != nil {
					return TurnResponse{}, err
				}
			} else if ev.Delta.Type == "input_json_delta" {
				if pt := activeTools[ev.Index]; pt != nil {
					pt.args.WriteString(ev.Delta.PartialJSON)
				}
			}
		case "message_delta":
			if ev.Delta.StopReason != "" {
				stopReason = ev.Delta.StopReason
			}
			if ev.Usage.OutputTokens > 0 {
				usage.OutputTokens = ev.Usage.OutputTokens
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return TurnResponse{}, &Error{Reason: "stream_read", Provider: target.Name, Retryable: true}
	}
	var calls []ToolCall
	for _, idx := range toolOrder {
		pt := activeTools[idx]
		rawArgs := strings.TrimSpace(pt.args.String())
		if rawArgs == "" {
			rawArgs = "{}"
		}
		tc := ToolCall{ID: pt.id, Name: pt.name, Arguments: json.RawMessage(rawArgs)}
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

func isRetryableStatus(status int) bool {
	return status == 408 || status == 409 || status == 429 || status >= 500
}

func retryAfterDelay(h http.Header) time.Duration {
	if n, err := strconv.Atoi(strings.TrimSpace(h.Get("retry-after"))); err == nil && n >= 0 {
		d := time.Duration(n) * time.Second
		if d > 10*time.Second {
			return 10 * time.Second
		}
		return d
	}
	return 500 * time.Millisecond
}
