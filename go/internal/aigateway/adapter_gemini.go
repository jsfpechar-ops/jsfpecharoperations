package aigateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// GeminiAdapter speaks the Google Gemini GenerateContent API using header-based
// authentication (x-goog-api-key) so keys never appear in URLs or access logs.
type GeminiAdapter struct {
	ClientFactory func(ProviderConfig) *http.Client
	Sleep         func(time.Duration)
}

func (a *GeminiAdapter) httpClient(target ProviderConfig) *http.Client {
	if a.ClientFactory != nil {
		return a.ClientFactory(target)
	}
	return NewSecureHTTPClient(target.Timeout, nil, target.AllowInsecure)
}

func (a *GeminiAdapter) sleep(d time.Duration) {
	if a.Sleep != nil {
		a.Sleep(d)
		return
	}
	time.Sleep(d)
}

func (a *GeminiAdapter) Send(ctx context.Context, target ProviderConfig, req TurnRequest, onEvent StreamCallback) (TurnResponse, error) {
	body, err := marshalGeminiBody(req)
	if err != nil {
		return TurnResponse{}, &Error{Reason: "marshal", Provider: target.Name}
	}
	base := strings.TrimRight(target.BaseURL, "/")
	modelEsc := url.PathEscape(target.Model)
	action := ":generateContent"
	if req.Stream && onEvent != nil {
		action = ":streamGenerateContent?alt=sse"
	}
	endpoint := base + "/models/" + modelEsc + action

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
			headerName = "x-goog-api-key"
		}
		if target.APIKey != "" {
			hr.Header.Set(headerName, target.AuthPrefix+target.APIKey)
		}
		hr.Header.Set("Content-Type", "application/json")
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
		if req.Stream && onEvent != nil {
			out, serr := decodeGeminiStream(res.Body, target, onEvent)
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
		return decodeGeminiJSON(raw, target)
	}
	return TurnResponse{}, lastErr
}

func marshalGeminiBody(req TurnRequest) ([]byte, error) {
	payload := map[string]any{}
	if len(req.System) > 0 {
		payload["systemInstruction"] = map[string]any{
			"parts": []map[string]any{{"text": strings.Join(req.System, "\n\n")}},
		}
	}
	contents := make([]map[string]any, 0, len(req.Messages))
	for _, m := range req.Messages {
		switch m.Role {
		case "tool":
			parts := make([]map[string]any, 0, len(m.ToolResults))
			for _, tr := range m.ToolResults {
				var respObj any
				if err := json.Unmarshal([]byte(tr.Content), &respObj); err != nil {
					respObj = map[string]any{"output": tr.Content}
				}
				if _, ok := respObj.(map[string]any); !ok {
					respObj = map[string]any{"output": respObj}
				}
				parts = append(parts, map[string]any{
					"functionResponse": map[string]any{
						"name":     tr.Name,
						"response": respObj,
					},
				})
			}
			if len(parts) > 0 {
				contents = append(contents, map[string]any{"role": "user", "parts": parts})
			}
		case "assistant":
			var parts []map[string]any
			if strings.TrimSpace(m.Content) != "" {
				parts = append(parts, map[string]any{"text": m.Content})
			}
			for _, tc := range m.ToolCalls {
				var args map[string]any
				if err := json.Unmarshal(tc.Arguments, &args); err != nil || args == nil {
					args = map[string]any{}
				}
				parts = append(parts, map[string]any{
					"functionCall": map[string]any{
						"name": tc.Name,
						"args": args,
					},
				})
			}
			if len(parts) == 0 {
				parts = []map[string]any{{"text": ""}}
			}
			contents = append(contents, map[string]any{"role": "model", "parts": parts})
		default:
			contents = append(contents, map[string]any{
				"role":  "user",
				"parts": []map[string]any{{"text": m.Content}},
			})
		}
	}
	payload["contents"] = contents

	genCfg := map[string]any{"maxOutputTokens": req.MaxTokens}
	if req.Temperature != nil {
		genCfg["temperature"] = *req.Temperature
	}
	if len(req.Tools) > 0 {
		decls := make([]map[string]any, 0, len(req.Tools))
		for _, td := range req.Tools {
			var params any = map[string]any{"type": "object", "properties": map[string]any{}}
			if len(td.Parameters) > 0 {
				_ = json.Unmarshal(td.Parameters, &params)
			}
			decls = append(decls, map[string]any{
				"name":        td.Name,
				"description": td.Description,
				"parameters":  sanitizeGeminiSchema(params),
			})
		}
		payload["tools"] = []map[string]any{{"functionDeclarations": decls}}
	} else if len(req.ResponseSchema) > 0 {
		var schema any
		if err := json.Unmarshal(req.ResponseSchema, &schema); err == nil {
			genCfg["responseMimeType"] = "application/json"
			genCfg["responseSchema"] = sanitizeGeminiSchema(schema)
		}
	}
	payload["generationConfig"] = genCfg

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// sanitizeGeminiSchema strips JSON Schema keywords Gemini rejects (additionalProperties, union type arrays).
func sanitizeGeminiSchema(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if k == "additionalProperties" || k == "$schema" {
				continue
			}
			if k == "type" {
				if arr, ok := val.([]any); ok {
					for _, item := range arr {
						if s, ok := item.(string); ok && s != "null" {
							out["type"] = s
							out["nullable"] = true
							break
						}
					}
					continue
				}
			}
			out[k] = sanitizeGeminiSchema(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = sanitizeGeminiSchema(item)
		}
		return out
	default:
		return v
	}
}

func decodeGeminiJSON(raw []byte, target ProviderConfig) (TurnResponse, error) {
	var w geminiWireResp
	if err := json.Unmarshal(raw, &w); err != nil {
		return TurnResponse{}, &Error{Reason: "bad_json", Provider: target.Name}
	}
	return extractGeminiResp(w, target), nil
}

type geminiWireResp struct {
	Candidates []struct {
		FinishReason string `json:"finishReason"`
		Content      struct {
			Parts []struct {
				Text         string `json:"text"`
				FunctionCall *struct {
					Name string          `json:"name"`
					Args json.RawMessage `json:"args"`
				} `json:"functionCall"`
			} `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
	UsageMetadata struct {
		PromptTokenCount     int64 `json:"promptTokenCount"`
		CandidatesTokenCount int64 `json:"candidatesTokenCount"`
	} `json:"usageMetadata"`
}

func extractGeminiResp(w geminiWireResp, target ProviderConfig) TurnResponse {
	out := TurnResponse{
		Provider: target.Name,
		Model:    target.Model,
		Usage: Usage{
			InputTokens:  w.UsageMetadata.PromptTokenCount,
			OutputTokens: w.UsageMetadata.CandidatesTokenCount,
		},
	}
	var text strings.Builder
	if len(w.Candidates) > 0 {
		c := w.Candidates[0]
		out.StopReason = c.FinishReason
		for i, p := range c.Content.Parts {
			if p.Text != "" {
				text.WriteString(p.Text)
			}
			if p.FunctionCall != nil {
				args := p.FunctionCall.Args
				if len(args) == 0 {
					args = json.RawMessage(`{}`)
				}
				out.ToolCalls = append(out.ToolCalls, ToolCall{
					ID:        fmt.Sprintf("gemini_call_%d", i+1),
					Name:      p.FunctionCall.Name,
					Arguments: args,
				})
			}
		}
	}
	out.Text = text.String()
	return out
}

func decodeGeminiStream(r io.Reader, target ProviderConfig, onEvent StreamCallback) (TurnResponse, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64<<10), 2<<20)

	var text strings.Builder
	var calls []ToolCall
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
		var w geminiWireResp
		if err := json.Unmarshal([]byte(data), &w); err != nil {
			continue
		}
		if w.UsageMetadata.PromptTokenCount > 0 {
			usage.InputTokens = w.UsageMetadata.PromptTokenCount
		}
		if w.UsageMetadata.CandidatesTokenCount > 0 {
			usage.OutputTokens = w.UsageMetadata.CandidatesTokenCount
		}
		if len(w.Candidates) > 0 {
			c := w.Candidates[0]
			if c.FinishReason != "" {
				stopReason = c.FinishReason
			}
			for _, p := range c.Content.Parts {
				if p.Text != "" {
					text.WriteString(p.Text)
					if err := onEvent(StreamEvent{Type: "delta", Delta: p.Text}); err != nil {
						return TurnResponse{}, err
					}
				}
				if p.FunctionCall != nil {
					args := p.FunctionCall.Args
					if len(args) == 0 {
						args = json.RawMessage(`{}`)
					}
					tc := ToolCall{
						ID:        fmt.Sprintf("gemini_call_%d", len(calls)+1),
						Name:      p.FunctionCall.Name,
						Arguments: args,
					}
					calls = append(calls, tc)
					if err := onEvent(StreamEvent{Type: "tool_call", ToolCall: &tc}); err != nil {
						return TurnResponse{}, err
					}
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return TurnResponse{}, &Error{Reason: "stream_read", Provider: target.Name, Retryable: true}
	}
	_ = onEvent(StreamEvent{Type: "done"})
	return TurnResponse{
		Text:       text.String(),
		ToolCalls:  calls,
		StopReason: stopReason,
		Usage:      usage,
		Provider:   target.Name,
		Model:      target.Model,
	}, nil
}
