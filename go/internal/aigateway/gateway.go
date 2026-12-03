package aigateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/obs"
)

// Gateway is the single in-process security, budget, routing, failover, and
// protocol-translation boundary for all AI features in UbyHost.
type Gateway struct {
	Pool     *pgxpool.Pool
	Cfg      Config
	Adapters map[Protocol]Adapter
	Now      func() time.Time

	sumTokens func(ctx context.Context, feature, fromDay, toDay string, key *string) (Tokens, error)
	recUsage  func(ctx context.Context, feature, key string, u Usage) error
}

// New creates a Gateway wired with hardened HTTP clients for all three protocols.
func New(pool *pgxpool.Pool, cfg Config) *Gateway {
	factory := func(target ProviderConfig) *http.Client {
		return NewSecureHTTPClient(target.Timeout, cfg.AllowedHosts, target.AllowInsecure || cfg.AllowLocal)
	}
	return &Gateway{
		Pool: pool,
		Cfg:  cfg,
		Adapters: map[Protocol]Adapter{
			ProtocolAnthropic: &AnthropicAdapter{ClientFactory: factory},
			ProtocolOpenAI:    &OpenAIAdapter{ClientFactory: factory},
			ProtocolGemini:    &GeminiAdapter{ClientFactory: factory},
		},
	}
}

// Enabled reports whether feature is enabled and has at least one configured provider.
func (g *Gateway) Enabled(feature string) bool {
	return g != nil && g.Cfg.Enabled(feature)
}

func (g *Gateway) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

func (g *Gateway) loc() *time.Location {
	l, err := time.LoadLocation(g.Cfg.TimeZone)
	if err != nil {
		return time.UTC
	}
	return l
}

// Today returns midnight today in the configured workspace timezone.
func (g *Gateway) Today() time.Time {
	n := g.now().In(g.loc())
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, n.Location())
}

func isoDay(d time.Time) string { return d.Format("2006-01-02") }

func (g *Gateway) tokens(ctx context.Context, feature, from, to string, key *string) (Tokens, error) {
	if g.sumTokens != nil {
		return g.sumTokens(ctx, feature, from, to, key)
	}
	if g.Pool == nil {
		return Tokens{}, nil
	}
	q := `SELECT COALESCE(SUM(input_tokens), 0)::bigint, COALESCE(SUM(cache_write_tokens), 0)::bigint,
		COALESCE(SUM(cache_read_tokens), 0)::bigint, COALESCE(SUM(output_tokens), 0)::bigint
		FROM ai_usage WHERE feature = $1 AND day >= $2 AND day <= $3`
	args := []any{feature, from, to}
	if key != nil {
		q += " AND key = $4"
		args = append(args, *key)
	}
	var t Tokens
	err := g.Pool.QueryRow(ctx, q, args...).Scan(&t.In, &t.CacheWrite, &t.CacheRead, &t.Out)
	return t, err
}

func (g *Gateway) recordUsage(ctx context.Context, feature, key string, u Usage) error {
	if g.recUsage != nil {
		return g.recUsage(ctx, feature, key, u)
	}
	if g.Pool == nil {
		return nil
	}
	_, err := g.Pool.Exec(ctx,
		`INSERT INTO ai_usage (day, feature, key, requests, input_tokens, cache_write_tokens, cache_read_tokens, output_tokens)
		 VALUES ($1, $2, $3, 1, $4, $5, $6, $7)
		 ON CONFLICT (day, feature, key) DO UPDATE SET
		 requests = ai_usage.requests + 1,
		 input_tokens = ai_usage.input_tokens + excluded.input_tokens,
		 cache_write_tokens = ai_usage.cache_write_tokens + excluded.cache_write_tokens,
		 cache_read_tokens = ai_usage.cache_read_tokens + excluded.cache_read_tokens,
		 output_tokens = ai_usage.output_tokens + excluded.output_tokens`,
		isoDay(g.Today()), feature, key, u.InputTokens, u.CacheCreationInputTokens, u.CacheReadInputTokens, u.OutputTokens)
	return err
}

// BudgetState returns "ok", "month", "day", or "key" for the given feature and pricing.
func (g *Gateway) BudgetState(ctx context.Context, feature string, key *string, prices Prices, day time.Time) (string, error) {
	first := time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, day.Location())
	mTok, err := g.tokens(ctx, feature, isoDay(first), isoDay(day), nil)
	if err != nil {
		return "", err
	}
	monthUSD := prices.USD(mTok)
	capUSD := g.Cfg.MonthlyUSD(feature)
	if capUSD > 0 && monthUSD >= capUSD {
		return "month", nil
	}
	dTok, err := g.tokens(ctx, feature, isoDay(day), isoDay(day), nil)
	if err != nil {
		return "", err
	}
	todayUSD := prices.USD(dTok)
	daysLeft := time.Date(day.Year(), day.Month()+1, 0, 0, 0, 0, 0, day.Location()).Day() - day.Day() + 1
	allowance := math.Max(0, (capUSD-(monthUSD-todayUSD))/float64(daysLeft))
	if capUSD > 0 && todayUSD >= allowance {
		return "day", nil
	}
	keyCap := g.Cfg.KeyDailyUSD(feature)
	if key != nil && keyCap > 0 {
		kTok, err := g.tokens(ctx, feature, isoDay(day), isoDay(day), key)
		if err != nil {
			return "", err
		}
		if prices.USD(kTok) >= keyCap {
			return "key", nil
		}
	}
	return "ok", nil
}

// EstimateInputTokens conservatively estimates input token count (~3 chars/token).
func EstimateInputTokens(system []string, messages []Message) int {
	chars := 0
	for _, s := range system {
		chars += len([]rune(s))
	}
	for _, m := range messages {
		chars += len([]rune(m.Content))
		for _, tc := range m.ToolCalls {
			chars += len(tc.Name) + len(tc.Arguments)
		}
		for _, tr := range m.ToolResults {
			chars += len([]rune(tr.Content))
		}
	}
	return chars/3 + 1
}

// scrubRequest copies req and runs outbound DLP scrubbing across every message
// and tool result before leaving UbyHost.
func (g *Gateway) scrubRequest(req TurnRequest) TurnRequest {
	if g.Cfg.DisableDLP {
		return req
	}
	clean := req
	clean.Messages = make([]Message, len(req.Messages))
	for i, m := range req.Messages {
		cm := Message{Role: m.Role, Content: ScrubOutbound(m.Content), ToolCalls: m.ToolCalls}
		if len(m.ToolResults) > 0 {
			cm.ToolResults = make([]ToolResult, len(m.ToolResults))
			for j, tr := range m.ToolResults {
				cm.ToolResults[j] = ToolResult{
					ToolCallID: tr.ToolCallID,
					Name:       tr.Name,
					Content:    ScrubOutbound(tr.Content),
					IsError:    tr.IsError,
				}
			}
		}
		clean.Messages[i] = cm
	}
	return clean
}

// RunTurn executes one non-streaming turn through the gateway with security,
// DLP scrubbing, budget checks, and automatic provider failover.
func (g *Gateway) RunTurn(ctx context.Context, req TurnRequest) (TurnResponse, error) {
	req.Stream = false
	return g.execute(ctx, req, nil)
}

// StreamTurn executes one streaming turn through the gateway. If the primary
// provider fails before emitting any delta and a fallback is configured, it
// fails over automatically.
func (g *Gateway) StreamTurn(ctx context.Context, req TurnRequest, onEvent StreamCallback) (TurnResponse, error) {
	req.Stream = onEvent != nil
	return g.execute(ctx, req, onEvent)
}

func (g *Gateway) execute(ctx context.Context, req TurnRequest, onEvent StreamCallback) (out TurnResponse, retErr error) {
	start := time.Now()
	ctx, endSpan := obs.StartAISpan(ctx, req.Feature)
	defer func() {
		endSpan(retErr)
		obs.DefaultMetrics.ObserveAI(req.Feature, retErr == nil, time.Since(start))
	}()
	if g == nil || !g.Cfg.Features[strings.ToLower(strings.TrimSpace(req.Feature))] {
		return TurnResponse{}, &Error{Reason: "disabled", Disabled: true}
	}
	chain := g.Cfg.ResolveChain(req.Feature)
	if len(chain) == 0 {
		return TurnResponse{}, &Error{Reason: "disabled", Disabled: true}
	}
	if EstimateInputTokens(req.System, req.Messages) > g.Cfg.MaxInputTokens {
		slog.Warn("ai gateway refused", "feature", req.Feature, "reason", "input_too_large")
		return TurnResponse{}, &Error{Reason: "input_too_large"}
	}
	if req.MaxTokens <= 0 || req.MaxTokens > g.Cfg.MaxTokens {
		req.MaxTokens = g.Cfg.MaxTokens
	}
	cleanReq := g.scrubRequest(req)
	keyText := ""
	if req.Key != nil {
		keyText = *req.Key
	}

	var lastErr error
	for _, target := range chain {
		if _, err := ValidateEndpoint(target.BaseURL, g.Cfg.AllowedHosts, target.AllowInsecure || g.Cfg.AllowLocal); err != nil {
			slog.Warn("ai gateway endpoint blocked", "feature", req.Feature, "provider", target.Name)
			lastErr = err
			continue
		}
		state, err := g.BudgetState(ctx, req.Feature, req.Key, target.Prices, g.Today())
		if err != nil {
			return TurnResponse{}, err
		}
		if state != "ok" {
			return TurnResponse{}, &Error{Reason: state, Provider: target.Name, Budget: true}
		}
		adapter := g.Adapters[target.Protocol]
		if adapter == nil {
			lastErr = &Error{Reason: "unsupported_protocol", Provider: target.Name}
			continue
		}

		emitted := false
		var wrapped StreamCallback
		if onEvent != nil {
			wrapped = func(ev StreamEvent) error {
				if ev.Type == "delta" || ev.Type == "tool_call" {
					emitted = true
				}
				return onEvent(ev)
			}
		}

		started := time.Now()
		resp, err := adapter.Send(ctx, target, cleanReq, wrapped)
		if err != nil {
			slog.Warn("ai gateway call failed", "feature", req.Feature, "provider", target.Name, "protocol", string(target.Protocol), "ms", time.Since(started).Milliseconds())
			lastErr = err
			if emitted {
				return TurnResponse{}, err
			}
			ge := AsError(err)
			if ge != nil && ge.Retryable {
				continue
			}
			return TurnResponse{}, err
		}

		if err := g.recordUsage(ctx, req.Feature, keyText, resp.Usage); err != nil {
			return TurnResponse{}, err
		}
		toolNames := make([]string, 0, len(resp.ToolCalls))
		for _, tc := range resp.ToolCalls {
			toolNames = append(toolNames, tc.Name)
		}
		slog.Info("ai gateway call",
			"feature", req.Feature,
			"provider", target.Name,
			"protocol", string(target.Protocol),
			"model", target.Model,
			"stop", resp.StopReason,
			"tools", strings.Join(toolNames, ","),
			"in", resp.Usage.InputTokens,
			"cache_read", resp.Usage.CacheReadInputTokens,
			"out", resp.Usage.OutputTokens,
			"ms", time.Since(started).Milliseconds(),
		)
		return resp, nil
	}
	if lastErr != nil {
		return TurnResponse{}, lastErr
	}
	return TurnResponse{}, &Error{Reason: "disabled", Disabled: true}
}

// DecodeStrictJSONObject parses a single JSON object string, rejecting trailing data.
func DecodeStrictJSONObject(text string) (map[string]any, bool) {
	trimmed := strings.TrimSpace(text)
	// Strip markdown fences if a provider wrapped JSON despite schema mode.
	if strings.HasPrefix(trimmed, "```") {
		trimmed = strings.TrimPrefix(trimmed, "```json")
		trimmed = strings.TrimPrefix(trimmed, "```")
		trimmed = strings.TrimSuffix(trimmed, "```")
		trimmed = strings.TrimSpace(trimmed)
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, false
	}
	m, ok := v.(map[string]any)
	return m, ok
}
