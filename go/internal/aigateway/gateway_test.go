package aigateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func mapLookup(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func TestConfigSupportsAnyProviderAndKey(t *testing.T) {
	cases := []struct {
		name      string
		env       map[string]string
		feature   string
		wantProv  string
		wantProto Protocol
		wantKey   string
		wantModel string
	}{
		{
			name:      "universal key auto-infers anthropic",
			env:       map[string]string{"UBYHOST_AI_FEATURES": "havel", "UBYHOST_AI_API_KEY": "sk-ant-test1234567890123456"},
			feature:   "havel",
			wantProv:  "anthropic",
			wantProto: ProtocolAnthropic,
			wantKey:   "sk-ant-test1234567890123456",
			wantModel: "claude-sonnet-4-5",
		},
		{
			name:      "universal key auto-infers gemini",
			env:       map[string]string{"UBYHOST_AI_FEATURES": "havel", "UBYHOST_AI_API_KEY": "AIzaSyTestKey12345678901234567890"},
			feature:   "havel",
			wantProv:  "gemini",
			wantProto: ProtocolGemini,
			wantKey:   "AIzaSyTestKey12345678901234567890",
			wantModel: "gemini-2.5-flash",
		},
		{
			name: "per-feature override beats global mistral",
			env: map[string]string{
				"UBYHOST_AI_FEATURES":       "havel,leon",
				"UBYHOST_AI_PROVIDER":       "mistral",
				"UBYHOST_MISTRAL_API_KEY":   "mis-key",
				"UBYHOST_AI_PROVIDER_HAVEL": "openrouter",
				"UBYHOST_AI_API_KEY_HAVEL":  "sk-or-v1-test123456789012345",
				"UBYHOST_AI_MODEL_HAVEL":    "anthropic/claude-sonnet-4.5",
			},
			feature:   "havel",
			wantProv:  "openrouter",
			wantProto: ProtocolOpenAI,
			wantKey:   "sk-or-v1-test123456789012345",
			wantModel: "anthropic/claude-sonnet-4.5",
		},
		{
			name: "arbitrary custom provider with custom base url and auth header",
			env: map[string]string{
				"UBYHOST_AI_FEATURES":     "havel",
				"UBYHOST_AI_PROVIDER":     "mycorp",
				"UBYHOST_MYCORP_API_KEY":  "corp-secret",
				"UBYHOST_MYCORP_BASE_URL": "https://llm.mycorp.example/v1",
				"UBYHOST_MYCORP_MODEL":    "corp-model-v2",
			},
			feature:   "havel",
			wantProv:  "mycorp",
			wantProto: ProtocolOpenAI,
			wantKey:   "corp-secret",
			wantModel: "corp-model-v2",
		},
		{
			name: "local ollama needs no api key",
			env: map[string]string{
				"UBYHOST_AI_FEATURES": "havel",
				"UBYHOST_AI_PROVIDER": "ollama",
			},
			feature:   "havel",
			wantProv:  "ollama",
			wantProto: ProtocolOpenAI,
			wantKey:   "",
			wantModel: "qwen2.5:14b",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := ConfigFromEnv(mapLookup(tc.env))
			if !cfg.Enabled(tc.feature) {
				t.Fatalf("expected %s enabled", tc.feature)
			}
			chain := cfg.ResolveChain(tc.feature)
			if len(chain) == 0 {
				t.Fatalf("empty chain")
			}
			got := chain[0]
			if got.Name != tc.wantProv || got.Protocol != tc.wantProto || got.APIKey != tc.wantKey || got.Model != tc.wantModel {
				t.Fatalf("got %+v, want prov=%s proto=%s key=%s model=%s", got, tc.wantProv, tc.wantProto, tc.wantKey, tc.wantModel)
			}
		})
	}
}

func TestSecurityEndpointValidationAndDLP(t *testing.T) {
	if _, err := ValidateEndpoint("http://api.openai.com/v1", nil, false); err == nil {
		t.Fatal("plain HTTP remote endpoint must be rejected")
	}
	if _, err := ValidateEndpoint("https://169.254.169.254/latest", nil, false); err == nil {
		t.Fatal("cloud metadata IP must be rejected")
	}
	if _, err := ValidateEndpoint("https://10.0.0.5/v1", nil, false); err == nil {
		t.Fatal("private IP must be rejected")
	}
	if _, err := ValidateEndpoint("http://127.0.0.1:11434/v1", nil, true); err != nil {
		t.Fatalf("explicit local loopback must be allowed: %v", err)
	}
	if _, err := ValidateEndpoint("https://api.anthropic.com", map[string]bool{"api.openai.com": true}, false); err == nil {
		t.Fatal("host outside explicit allowlist must be rejected")
	}

	raw := "My key is sk-ant-abcdefghijklmnopqrstuv, rodne cislo 900101/1234, password=supersecret, iban CZ6508000000192000145399, stay price 4500 CZK on 2026-11-30"
	clean := ScrubOutbound(raw)
	for _, secret := range []string{"sk-ant-abcdef", "900101/1234", "supersecret", "CZ6508000000192000145399"} {
		if strings.Contains(clean, secret) {
			t.Errorf("DLP failed to scrub %q: %s", secret, clean)
		}
	}
	for _, keep := range []string{"4500 CZK", "2026-11-30"} {
		if !strings.Contains(clean, keep) {
			t.Errorf("DLP over-scrubbed %q: %s", keep, clean)
		}
	}
}

func TestAllThreeProtocolsToolCallAndStreamAndFailover(t *testing.T) {
	// 1. Anthropic server (tool call + stream)
	anthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "ant-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["stream"] == true {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":12}}}\n\n"))
			_, _ = w.Write([]byte("data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hello \"}}\n\n"))
			_, _ = w.Write([]byte("data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"host\"}}\n\n"))
			_, _ = w.Write([]byte("data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":4}}\n\n"))
			return
		}
		_, _ = w.Write([]byte(`{"content":[{"type":"tool_use","id":"tu_1","name":"list_properties","input":{"active":true}}],"stop_reason":"tool_use","usage":{"input_tokens":10,"output_tokens":5}}`))
	}))
	defer anthSrv.Close()

	// 2. OpenAI-compatible server (tool call + stream)
	oaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer oai-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["stream"] == true {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"Draft \"}}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ready\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":8,\"completion_tokens\":2}}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"tool_calls","message":{"content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"search_stays","arguments":"{\"query\":\"Novak\"}"}}]}}],"usage":{"prompt_tokens":15,"completion_tokens":7}}`))
	}))
	defer oaiSrv.Close()

	// 3. Gemini server (header auth + function call)
	gemSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "gem-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if strings.Contains(r.URL.RawQuery, "gem-key") {
			t.Error("gemini key leaked into URL query")
		}
		_, _ = w.Write([]byte(`{"candidates":[{"finishReason":"STOP","content":{"parts":[{"functionCall":{"name":"list_alerts","args":{}}}]}}],"usageMetadata":{"promptTokenCount":9,"candidatesTokenCount":3}}`))
	}))
	defer gemSrv.Close()

	// 4. Failing primary -> automatic failover to secondary
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer failSrv.Close()

	cfg := ConfigFromEnv(mapLookup(map[string]string{
		"UBYHOST_AI_FEATURES":        "havel",
		"UBYHOST_AI_ALLOW_LOCAL":     "1",
		"UBYHOST_AI_PROVIDER_HAVEL":  "anthropic",
		"UBYHOST_ANTHROPIC_API_KEY":  "ant-key",
		"UBYHOST_ANTHROPIC_BASE_URL": anthSrv.URL,
	}))
	gw := New(nil, cfg)
	gw.Now = func() time.Time { return time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC) }
	// Inject no-op sleep so tests run instantaneously.
	gw.Adapters[ProtocolAnthropic] = &AnthropicAdapter{Sleep: func(time.Duration) {}}
	gw.Adapters[ProtocolOpenAI] = &OpenAIAdapter{Sleep: func(time.Duration) {}}
	gw.Adapters[ProtocolGemini] = &GeminiAdapter{Sleep: func(time.Duration) {}}

	// Test Anthropic tool call
	resp, err := gw.RunTurn(context.Background(), TurnRequest{
		Feature:  "havel",
		System:   []string{"system"},
		Messages: []Message{{Role: "user", Content: "list properties"}},
		Tools:    []ToolDef{{Name: "list_properties", Description: "List", Parameters: json.RawMessage(`{"type":"object"}`)}},
	})
	if err != nil || len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "list_properties" {
		t.Fatalf("anthropic tool call failed: resp=%+v err=%v", resp, err)
	}

	// Test Anthropic streaming
	var streamed strings.Builder
	resp, err = gw.StreamTurn(context.Background(), TurnRequest{
		Feature:  "havel",
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, func(ev StreamEvent) error {
		if ev.Type == "delta" {
			streamed.WriteString(ev.Delta)
		}
		return nil
	})
	if err != nil || streamed.String() != "Hello host" || resp.Text != "Hello host" {
		t.Fatalf("anthropic stream failed: streamed=%q resp=%+v err=%v", streamed.String(), resp, err)
	}

	// Test OpenAI-compatible streaming
	cfgOAI := ConfigFromEnv(mapLookup(map[string]string{
		"UBYHOST_AI_FEATURES":     "havel",
		"UBYHOST_AI_ALLOW_LOCAL":  "1",
		"UBYHOST_AI_PROVIDER":     "openai",
		"UBYHOST_OPENAI_API_KEY":  "oai-key",
		"UBYHOST_OPENAI_BASE_URL": oaiSrv.URL,
	}))
	gwOAI := New(nil, cfgOAI)
	gwOAI.Adapters[ProtocolOpenAI] = &OpenAIAdapter{Sleep: func(time.Duration) {}}
	streamed.Reset()
	resp, err = gwOAI.StreamTurn(context.Background(), TurnRequest{
		Feature:  "havel",
		Messages: []Message{{Role: "user", Content: "draft"}},
	}, func(ev StreamEvent) error {
		if ev.Type == "delta" {
			streamed.WriteString(ev.Delta)
		}
		return nil
	})
	if err != nil || streamed.String() != "Draft ready" {
		t.Fatalf("openai stream failed: streamed=%q err=%v", streamed.String(), err)
	}

	// Test Gemini function call
	cfgGem := ConfigFromEnv(mapLookup(map[string]string{
		"UBYHOST_AI_FEATURES":     "havel",
		"UBYHOST_AI_ALLOW_LOCAL":  "1",
		"UBYHOST_AI_PROVIDER":     "gemini",
		"UBYHOST_GEMINI_API_KEY":  "gem-key",
		"UBYHOST_GEMINI_BASE_URL": gemSrv.URL,
	}))
	gwGem := New(nil, cfgGem)
	gwGem.Adapters[ProtocolGemini] = &GeminiAdapter{Sleep: func(time.Duration) {}}
	resp, err = gwGem.RunTurn(context.Background(), TurnRequest{
		Feature:  "havel",
		Messages: []Message{{Role: "user", Content: "alerts"}},
		Tools:    []ToolDef{{Name: "list_alerts", Description: "Alerts", Parameters: json.RawMessage(`{"type":"object","additionalProperties":false}`)}},
	})
	if err != nil || len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "list_alerts" {
		t.Fatalf("gemini tool call failed: resp=%+v err=%v", resp, err)
	}

	// Test automatic failover (failing anthropic -> working openai)
	cfgFB := ConfigFromEnv(mapLookup(map[string]string{
		"UBYHOST_AI_FEATURES":        "havel",
		"UBYHOST_AI_ALLOW_LOCAL":     "1",
		"UBYHOST_AI_PROVIDER":        "anthropic",
		"UBYHOST_AI_FALLBACK_HAVEL":  "openai",
		"UBYHOST_ANTHROPIC_API_KEY":  "ant-key",
		"UBYHOST_ANTHROPIC_BASE_URL": failSrv.URL,
		"UBYHOST_OPENAI_API_KEY":     "oai-key",
		"UBYHOST_OPENAI_BASE_URL":    oaiSrv.URL,
	}))
	gwFB := New(nil, cfgFB)
	gwFB.Adapters[ProtocolAnthropic] = &AnthropicAdapter{Sleep: func(time.Duration) {}}
	gwFB.Adapters[ProtocolOpenAI] = &OpenAIAdapter{Sleep: func(time.Duration) {}}
	resp, err = gwFB.RunTurn(context.Background(), TurnRequest{
		Feature:  "havel",
		Messages: []Message{{Role: "user", Content: "find Novak"}},
		Tools:    []ToolDef{{Name: "search_stays", Description: "Search", Parameters: json.RawMessage(`{"type":"object"}`)}},
	})
	if err != nil || resp.Provider != "openai" || len(resp.ToolCalls) != 1 {
		t.Fatalf("failover failed: resp=%+v err=%v", resp, err)
	}
}

func TestMistralLarge4HavelDefaultsAndThinkingChunks(t *testing.T) {
	// Havel on Mistral defaults to mistral-large-4 with medium reasoning_effort;
	// other features (like leon) keep mistral-small-latest without reasoning_effort.
	cfg := ConfigFromEnv(mapLookup(map[string]string{
		"UBYHOST_AI_FEATURES":     "havel,leon",
		"UBYHOST_AI_PROVIDER":     "mistral",
		"UBYHOST_MISTRAL_API_KEY": "mis-key",
	}))
	havelChain := cfg.ResolveChain("havel")
	if len(havelChain) != 1 {
		t.Fatalf("expected 1 target for havel, got %d", len(havelChain))
	}
	if havelChain[0].Model != "mistral-large-4" {
		t.Fatalf("havel mistral default model = %q, want mistral-large-4", havelChain[0].Model)
	}
	if havelChain[0].ReasoningEffort != "medium" {
		t.Fatalf("havel mistral default reasoning_effort = %q, want medium", havelChain[0].ReasoningEffort)
	}
	leonChain := cfg.ResolveChain("leon")
	if len(leonChain) != 1 || leonChain[0].Model != "mistral-small-latest" || leonChain[0].ReasoningEffort != "" {
		t.Fatalf("unexpected leon mistral target: %+v", leonChain)
	}

	// Override to low reasoning effort and verify wire payload + thinking chunk filtering (JSON & SSE).
	var gotEffort string
	var gotModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotEffort, _ = body["reasoning_effort"].(string)
		gotModel, _ = body["model"].(string)
		if stream, _ := body["stream"].(bool); stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":[{\"type\":\"thinking\",\"thinking\":[{\"type\":\"text\",\"text\":\"internal thought\"}]}]}}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":[{\"type\":\"text\",\"text\":\"Ahoj \"}]}}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":[{\"type\":\"text\",\"text\":\"hostiteli!\"}]},\"finish_reason\":\"stop\"}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":[{"type":"thinking","thinking":[{"type":"text","text":"secret reasoning"}]},{"type":"text","text":"Dobrý den!"}]}}],"usage":{"prompt_tokens":12,"completion_tokens":8}}`))
	}))
	defer srv.Close()

	cfgLow := ConfigFromEnv(mapLookup(map[string]string{
		"UBYHOST_AI_FEATURES":               "havel",
		"UBYHOST_AI_ALLOW_LOCAL":            "1",
		"UBYHOST_AI_PROVIDER":               "mistral",
		"UBYHOST_MISTRAL_API_KEY":           "mis-key",
		"UBYHOST_MISTRAL_BASE_URL":          srv.URL,
		"UBYHOST_AI_REASONING_EFFORT_HAVEL": "low",
	}))
	gw := New(nil, cfgLow)
	gw.Adapters[ProtocolOpenAI] = &OpenAIAdapter{Sleep: func(time.Duration) {}}

	// Non-streaming JSON response with thinking chunk
	resp, err := gw.RunTurn(context.Background(), TurnRequest{
		Feature:  "havel",
		Messages: []Message{{Role: "user", Content: "Ahoj"}},
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if gotModel != "mistral-large-4" || gotEffort != "low" {
		t.Fatalf("wire payload model=%q effort=%q, want mistral-large-4 / low", gotModel, gotEffort)
	}
	if resp.Text != "Dobrý den!" {
		t.Fatalf("decoded text = %q, want %q (thinking chunk must be excluded)", resp.Text, "Dobrý den!")
	}

	// Streaming SSE response with thinking chunk
	var streamed strings.Builder
	resp, err = gw.StreamTurn(context.Background(), TurnRequest{
		Feature:  "havel",
		Messages: []Message{{Role: "user", Content: "Ahoj"}},
		Stream:   true,
	}, func(ev StreamEvent) error {
		if ev.Type == "delta" {
			streamed.WriteString(ev.Delta)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("StreamTurn failed: %v", err)
	}
	if streamed.String() != "Ahoj hostiteli!" || resp.Text != "Ahoj hostiteli!" {
		t.Fatalf("streamed=%q resp.Text=%q, want %q", streamed.String(), resp.Text, "Ahoj hostiteli!")
	}
}
