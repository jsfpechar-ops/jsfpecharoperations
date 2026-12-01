package aigateway

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/anthropic"
)

// StructuredAdapter wraps *Gateway to satisfy the legacy structured-output
// Call(...) interface used by Leon guest chat, guide import, and legacy Havel
// while unlocking every gateway provider, API key, failover chain, and DLP.
type StructuredAdapter struct {
	GW *Gateway
}

// Structured returns a StructuredAdapter backed by g.
func (g *Gateway) Structured() *StructuredAdapter {
	return &StructuredAdapter{GW: g}
}

// Enabled reports whether feature is enabled in the gateway.
func (a *StructuredAdapter) Enabled(feature string) bool {
	return a != nil && a.GW != nil && a.GW.Enabled(feature)
}

// Call executes one schema-constrained JSON turn via the gateway and maps
// gateway refusals to *anthropic.Error so existing callers preserve exact
// disabled / budget / retry handling.
func (a *StructuredAdapter) Call(
	ctx context.Context,
	feature string,
	system []string,
	messages []anthropic.Message,
	schema json.RawMessage,
	key *string,
	maxTokens int,
) (map[string]any, error) {
	if a == nil || a.GW == nil || !a.GW.Enabled(feature) {
		return nil, &anthropic.Error{Reason: "disabled", Disabled: true}
	}
	gwMsgs := make([]Message, len(messages))
	for i, m := range messages {
		gwMsgs[i] = Message{Role: m.Role, Content: m.Content}
	}
	resp, err := a.GW.RunTurn(ctx, TurnRequest{
		Feature:        feature,
		Key:            key,
		System:         system,
		Messages:       gwMsgs,
		ResponseSchema: schema,
		MaxTokens:      maxTokens,
	})
	if err != nil {
		if ge := AsError(err); ge != nil {
			return nil, &anthropic.Error{
				Reason:   ge.Reason,
				Disabled: ge.Disabled,
				Budget:   ge.Budget,
			}
		}
		return nil, err
	}
	if resp.StopReason == "max_tokens" || resp.StopReason == "length" || resp.StopReason == "model_length" {
		return nil, &anthropic.Error{Reason: "max_tokens"}
	}
	if strings.TrimSpace(resp.Text) == "" {
		return nil, &anthropic.Error{Reason: "empty"}
	}
	obj, ok := DecodeStrictJSONObject(resp.Text)
	if !ok {
		return nil, &anthropic.Error{Reason: "not_json"}
	}
	return obj, nil
}
