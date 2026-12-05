package aigateway

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"time"
)

// Prices are USD per million tokens.
type Prices struct {
	Input      float64
	Output     float64
	CacheRead  float64
	CacheWrite float64
}

// Tokens is a summed usage row from ai_usage.
type Tokens struct {
	In         int64
	CacheWrite int64
	CacheRead  int64
	Out        int64
}

// USD calculates cost for a token count.
func (p Prices) USD(t Tokens) float64 {
	return (float64(t.In)*p.Input +
		float64(t.CacheWrite)*p.CacheWrite +
		float64(t.CacheRead)*p.CacheRead +
		float64(t.Out)*p.Output) / 1_000_000
}

// ProviderConfig is one resolved upstream target (primary or fallback).
type ProviderConfig struct {
	Name            string
	Protocol        Protocol
	BaseURL         string
	APIKey          string
	Model           string
	AuthHeader      string            // optional override; default depends on protocol
	AuthPrefix      string            // optional override; default "Bearer " for openai
	ExtraHeaders    map[string]string // optional static headers (e.g. OpenRouter HTTP-Referer)
	AllowNoKey      bool              // true for local ollama or explicit custom endpoints
	Prices          Prices
	Timeout         time.Duration
	AllowInsecure   bool   // true for explicit localhost/ollama endpoints
	ReasoningEffort string // optional OpenAI/Mistral reasoning_effort ("low", "medium", "high")
}

type providerPreset struct {
	Protocol   Protocol
	BaseURL    string
	KeyEnv     string
	ModelEnv   string
	DefModel   string
	AllowNoKey bool
	Prices     Prices
}

var providerPresets = map[string]providerPreset{
	"anthropic": {
		Protocol: ProtocolAnthropic,
		BaseURL:  "https://api.anthropic.com",
		KeyEnv:   "UBYHOST_ANTHROPIC_API_KEY",
		ModelEnv: "UBYHOST_AI_MODEL",
		DefModel: "claude-sonnet-4-5",
		Prices:   Prices{Input: 3.00, Output: 15.00, CacheRead: 0.30, CacheWrite: 3.75},
	},
	"openai": {
		Protocol: ProtocolOpenAI,
		BaseURL:  "https://api.openai.com/v1",
		KeyEnv:   "UBYHOST_OPENAI_API_KEY",
		ModelEnv: "UBYHOST_OPENAI_MODEL",
		DefModel: "gpt-4.1-mini",
		Prices:   Prices{Input: 0.40, Output: 1.60, CacheRead: 0.10, CacheWrite: 0.40},
	},
	"mistral": {
		Protocol: ProtocolMistralProtocol(),
		BaseURL:  "https://api.mistral.ai/v1",
		KeyEnv:   "UBYHOST_MISTRAL_API_KEY",
		ModelEnv: "UBYHOST_MISTRAL_MODEL",
		DefModel: "mistral-small-latest",
		Prices:   Prices{Input: 0.10, Output: 0.30, CacheRead: 0.01, CacheWrite: 0.10},
	},
	"gemini": {
		Protocol: ProtocolGemini,
		BaseURL:  "https://generativelanguage.googleapis.com/v1beta",
		KeyEnv:   "UBYHOST_GEMINI_API_KEY",
		ModelEnv: "UBYHOST_GEMINI_MODEL",
		DefModel: "gemini-2.5-flash",
		Prices:   Prices{Input: 0.15, Output: 0.60, CacheRead: 0.04, CacheWrite: 0.15},
	},
	"groq": {
		Protocol: ProtocolOpenAI,
		BaseURL:  "https://api.groq.com/openai/v1",
		KeyEnv:   "UBYHOST_GROQ_API_KEY",
		ModelEnv: "UBYHOST_GROQ_MODEL",
		DefModel: "llama-3.3-70b-versatile",
		Prices:   Prices{Input: 0.59, Output: 0.79, CacheRead: 0.59, CacheWrite: 0.59},
	},
	"openrouter": {
		Protocol: ProtocolOpenAI,
		BaseURL:  "https://openrouter.ai/api/v1",
		KeyEnv:   "UBYHOST_OPENROUTER_API_KEY",
		ModelEnv: "UBYHOST_OPENROUTER_MODEL",
		DefModel: "anthropic/claude-sonnet-4.5",
		Prices:   Prices{Input: 3.00, Output: 15.00, CacheRead: 0.30, CacheWrite: 3.75},
	},
	"deepseek": {
		Protocol: ProtocolOpenAI,
		BaseURL:  "https://api.deepseek.com/v1",
		KeyEnv:   "UBYHOST_DEEPSEEK_API_KEY",
		ModelEnv: "UBYHOST_DEEPSEEK_MODEL",
		DefModel: "deepseek-chat",
		Prices:   Prices{Input: 0.27, Output: 1.10, CacheRead: 0.07, CacheWrite: 0.27},
	},
	"xai": {
		Protocol: ProtocolOpenAI,
		BaseURL:  "https://api.x.ai/v1",
		KeyEnv:   "UBYHOST_XAI_API_KEY",
		ModelEnv: "UBYHOST_XAI_MODEL",
		DefModel: "grok-3-mini",
		Prices:   Prices{Input: 0.30, Output: 0.50, CacheRead: 0.08, CacheWrite: 0.30},
	},
	"together": {
		Protocol: ProtocolOpenAI,
		BaseURL:  "https://api.together.xyz/v1",
		KeyEnv:   "UBYHOST_TOGETHER_API_KEY",
		ModelEnv: "UBYHOST_TOGETHER_MODEL",
		DefModel: "meta-llama/Llama-3.3-70B-Instruct-Turbo",
		Prices:   Prices{Input: 0.88, Output: 0.88, CacheRead: 0.88, CacheWrite: 0.88},
	},
	"fireworks": {
		Protocol: ProtocolOpenAI,
		BaseURL:  "https://api.fireworks.ai/inference/v1",
		KeyEnv:   "UBYHOST_FIREWORKS_API_KEY",
		ModelEnv: "UBYHOST_FIREWORKS_MODEL",
		DefModel: "accounts/fireworks/models/llama-v3p3-70b-instruct",
		Prices:   Prices{Input: 0.90, Output: 0.90, CacheRead: 0.90, CacheWrite: 0.90},
	},
	"perplexity": {
		Protocol: ProtocolOpenAI,
		BaseURL:  "https://api.perplexity.ai",
		KeyEnv:   "UBYHOST_PERPLEXITY_API_KEY",
		ModelEnv: "UBYHOST_PERPLEXITY_MODEL",
		DefModel: "sonar",
		Prices:   Prices{Input: 1.00, Output: 1.00, CacheRead: 1.00, CacheWrite: 1.00},
	},
	"ollama": {
		Protocol:   ProtocolOpenAI,
		BaseURL:    "http://127.0.0.1:11434/v1",
		KeyEnv:     "UBYHOST_OLLAMA_API_KEY",
		ModelEnv:   "UBYHOST_OLLAMA_MODEL",
		DefModel:   "qwen2.5:14b",
		AllowNoKey: true,
		Prices:     Prices{},
	},
	"custom": {
		Protocol: ProtocolOpenAI,
		KeyEnv:   "UBYHOST_AI_API_KEY",
		ModelEnv: "UBYHOST_AI_MODEL",
		DefModel: "gpt-4.1-mini",
		Prices:   Prices{Input: 1.00, Output: 3.00, CacheRead: 0.25, CacheWrite: 1.00},
	},
}

// ProtocolMistralProtocol returns the OpenAI-compatible protocol Mistral speaks.
func ProtocolMistralProtocol() Protocol { return ProtocolOpenAI }

// Config holds gateway-level configuration parsed from environment variables.
type Config struct {
	Features       map[string]bool
	DefaultProv    string
	MaxTokens      int
	MaxInputTokens int
	TimeZone       string
	AllowedHosts   map[string]bool
	AllowLocal     bool
	DisableDLP     bool
	lookup         func(string) (string, bool)
}

// ConfigFromEnv builds Config from an env lookup function (such as os.LookupEnv).
func ConfigFromEnv(lookup func(string) (string, bool)) Config {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	get := func(name, def string) string {
		if v, ok := lookup(name); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		return def
	}
	getInt := func(name string, def int) int {
		n, err := strconv.Atoi(get(name, strconv.Itoa(def)))
		if err != nil || n <= 0 {
			return def
		}
		return n
	}
	features := map[string]bool{}
	for _, f := range strings.Split(get("UBYHOST_AI_FEATURES", ""), ",") {
		if k := strings.ToLower(strings.TrimSpace(f)); k != "" {
			features[k] = true
		}
	}
	allowed := map[string]bool{}
	for _, h := range strings.Split(get("UBYHOST_AI_ALLOW_HOSTS", ""), ",") {
		if k := strings.ToLower(strings.TrimSpace(h)); k != "" {
			allowed[k] = true
		}
	}
	defProv := strings.ToLower(get("UBYHOST_AI_PROVIDER", ""))
	if defProv == "" {
		defProv = inferDefaultProvider(lookup)
	}
	return Config{
		Features:       features,
		DefaultProv:    defProv,
		MaxTokens:      getInt("UBYHOST_AI_MAX_TOKENS", 4096),
		MaxInputTokens: getInt("UBYHOST_AI_MAX_INPUT_TOKENS", 48000),
		TimeZone:       get("UBYHOST_TIMEZONE", "Europe/Prague"),
		AllowedHosts:   allowed,
		AllowLocal:     truthyEnv(get("UBYHOST_AI_ALLOW_LOCAL", "")),
		lookup:         lookup,
	}
}

func truthyEnv(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// inferDefaultProvider picks a sensible default provider when UBYHOST_AI_PROVIDER
// is unset: anthropic first (backwards-compatible), then whichever provider key
// is present, or custom when UBYHOST_AI_BASE_URL + UBYHOST_AI_API_KEY are set.
func inferDefaultProvider(lookup func(string) (string, bool)) string {
	has := func(k string) bool {
		v, ok := lookup(k)
		return ok && strings.TrimSpace(v) != ""
	}
	if has("UBYHOST_ANTHROPIC_API_KEY") {
		return "anthropic"
	}
	if has("UBYHOST_AI_BASE_URL") && (has("UBYHOST_AI_API_KEY") || has("UBYHOST_AI_PROTOCOL")) {
		return "custom"
	}
	for _, name := range []string{"openai", "gemini", "mistral", "openrouter", "groq", "deepseek", "xai", "together", "fireworks", "perplexity"} {
		if has(providerPresets[name].KeyEnv) {
			return name
		}
	}
	if has("UBYHOST_AI_API_KEY") {
		// Infer from well-known API key prefixes if only UBYHOST_AI_API_KEY is injected.
		v, _ := lookup("UBYHOST_AI_API_KEY")
		return inferProviderFromKey(strings.TrimSpace(v))
	}
	return "anthropic"
}

func inferProviderFromKey(key string) string {
	switch {
	case strings.HasPrefix(key, "sk-ant-"):
		return "anthropic"
	case strings.HasPrefix(key, "AIza"):
		return "gemini"
	case strings.HasPrefix(key, "sk-or-"):
		return "openrouter"
	case strings.HasPrefix(key, "gsk_"):
		return "groq"
	case strings.HasPrefix(key, "xai-"):
		return "xai"
	case strings.HasPrefix(key, "sk-"):
		return "openai"
	default:
		return "custom"
	}
}

func (c Config) env(name string) string {
	if c.lookup == nil {
		return ""
	}
	v, _ := c.lookup(name)
	return strings.TrimSpace(v)
}

func (c Config) featureEnv(base, feature string) string {
	if feature != "" {
		if v := c.env(base + "_" + strings.ToUpper(feature)); v != "" {
			return v
		}
	}
	return c.env(base)
}

// ResolveChain returns the ordered list of usable upstream providers for a feature
// (primary first, followed by any configured fallbacks that have valid credentials).
func (c Config) ResolveChain(feature string) []ProviderConfig {
	primary := strings.ToLower(c.featureEnv("UBYHOST_AI_PROVIDER", feature))
	if primary == "" {
		primary = c.DefaultProv
	}
	names := []string{primary}
	fbRaw := c.featureEnv("UBYHOST_AI_FALLBACK", feature)
	if fbRaw == "" {
		fbRaw = c.env("UBYHOST_AI_FALLBACK_PROVIDERS")
	}
	seen := map[string]bool{primary: true}
	for _, part := range strings.Split(fbRaw, ",") {
		p := strings.ToLower(strings.TrimSpace(part))
		if p != "" && !seen[p] {
			seen[p] = true
			names = append(names, p)
		}
	}
	var out []ProviderConfig
	for i, name := range names {
		if target, ok := c.resolveOne(name, feature, i == 0); ok {
			out = append(out, target)
		}
	}
	return out
}

func (c Config) resolveOne(name, feature string, isPrimary bool) (ProviderConfig, bool) {
	preset, known := providerPresets[name]
	if !known {
		// Treat any unknown provider name as an OpenAI-compatible custom provider
		// looking up UBYHOST_<NAME>_API_KEY / UBYHOST_<NAME>_BASE_URL / UBYHOST_<NAME>_MODEL.
		upper := strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
		preset = providerPreset{
			Protocol: ProtocolOpenAI,
			KeyEnv:   "UBYHOST_" + upper + "_API_KEY",
			ModelEnv: "UBYHOST_" + upper + "_MODEL",
			DefModel: "gpt-4.1-mini",
			Prices:   Prices{Input: 1.00, Output: 3.00, CacheRead: 0.25, CacheWrite: 1.00},
		}
	}

	upperName := strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
	apiKey := ""
	if isPrimary && feature != "" {
		apiKey = c.env("UBYHOST_AI_API_KEY_" + strings.ToUpper(feature))
	}
	if apiKey == "" && preset.KeyEnv != "" {
		apiKey = c.env(preset.KeyEnv)
	}
	if apiKey == "" && isPrimary {
		apiKey = c.env("UBYHOST_AI_API_KEY")
	}

	baseURL := ""
	if isPrimary && feature != "" {
		baseURL = c.env("UBYHOST_AI_BASE_URL_" + strings.ToUpper(feature))
	}
	if baseURL == "" {
		baseURL = c.env("UBYHOST_" + upperName + "_BASE_URL")
	}
	if baseURL == "" && isPrimary {
		baseURL = c.env("UBYHOST_AI_BASE_URL")
	}
	if baseURL == "" {
		baseURL = preset.BaseURL
	}

	// Custom/unknown providers require a base URL; non-local providers require an API key.
	if strings.TrimSpace(baseURL) == "" {
		return ProviderConfig{}, false
	}
	allowNoKey := preset.AllowNoKey || (isPrimary && truthyEnv(c.env("UBYHOST_AI_ALLOW_NO_KEY")))
	if apiKey == "" && !allowNoKey {
		return ProviderConfig{}, false
	}

	proto := preset.Protocol
	protoRaw := ""
	if isPrimary && feature != "" {
		protoRaw = c.env("UBYHOST_AI_PROTOCOL_" + strings.ToUpper(feature))
	}
	if protoRaw == "" {
		protoRaw = c.env("UBYHOST_" + upperName + "_PROTOCOL")
	}
	if protoRaw == "" && isPrimary {
		protoRaw = c.env("UBYHOST_AI_PROTOCOL")
	}
	switch strings.ToLower(protoRaw) {
	case "anthropic":
		proto = ProtocolAnthropic
	case "openai", "openai_compat", "openai-compatible":
		proto = ProtocolOpenAI
	case "gemini", "google":
		proto = ProtocolGemini
	}

	model := ""
	if isPrimary && feature != "" {
		model = c.env("UBYHOST_AI_MODEL_" + strings.ToUpper(feature))
	}
	if model == "" && preset.ModelEnv != "" {
		model = c.env(preset.ModelEnv)
	}
	if model == "" && isPrimary {
		model = c.env("UBYHOST_AI_MODEL")
	}
	if model == "" {
		if name == "mistral" && strings.EqualFold(feature, "havel") {
			model = "mistral-large-4"
		} else {
			model = preset.DefModel
		}
	}

	reasoningEffort := ""
	if isPrimary {
		reasoningEffort = c.featureEnv("UBYHOST_AI_REASONING_EFFORT", feature)
	}
	if reasoningEffort == "" {
		reasoningEffort = c.env("UBYHOST_" + upperName + "_REASONING_EFFORT")
	}
	reasoningEffort = strings.ToLower(strings.TrimSpace(reasoningEffort))
	if reasoningEffort == "" && strings.EqualFold(feature, "havel") && strings.Contains(strings.ToLower(model), "mistral-large-4") {
		reasoningEffort = "medium"
	}

	authHeader := ""
	authPrefix := ""
	if isPrimary {
		authHeader = c.featureEnv("UBYHOST_AI_AUTH_HEADER", feature)
		authPrefix = c.featureEnv("UBYHOST_AI_AUTH_PREFIX", feature)
	}
	if authHeader == "" {
		authHeader = c.env("UBYHOST_" + upperName + "_AUTH_HEADER")
	}
	if authPrefix == "" {
		authPrefix = c.env("UBYHOST_" + upperName + "_AUTH_PREFIX")
	}

	var extra map[string]string
	rawExtra := c.env("UBYHOST_" + upperName + "_HEADERS")
	if rawExtra == "" && isPrimary {
		rawExtra = c.featureEnv("UBYHOST_AI_EXTRA_HEADERS", feature)
	}
	if rawExtra != "" {
		_ = json.Unmarshal([]byte(rawExtra), &extra)
	}

	prices := preset.Prices
	if v, ok := c.parsePrice("UBYHOST_AI_PRICE_INPUT"); ok {
		prices.Input = v
	}
	if v, ok := c.parsePrice("UBYHOST_AI_PRICE_OUTPUT"); ok {
		prices.Output = v
	}
	if v, ok := c.parsePrice("UBYHOST_AI_PRICE_CACHE_READ"); ok {
		prices.CacheRead = v
	}
	if v, ok := c.parsePrice("UBYHOST_AI_PRICE_CACHE_WRITE"); ok {
		prices.CacheWrite = v
	}

	timeout := 45 * time.Second
	if secs, err := strconv.Atoi(c.env("UBYHOST_AI_TIMEOUT_SECONDS")); err == nil && secs >= 5 && secs <= 180 {
		timeout = time.Duration(secs) * time.Second
	}

	return ProviderConfig{
		Name:            name,
		Protocol:        proto,
		BaseURL:         strings.TrimRight(baseURL, "/"),
		APIKey:          apiKey,
		Model:           model,
		AuthHeader:      authHeader,
		AuthPrefix:      authPrefix,
		ExtraHeaders:    extra,
		AllowNoKey:      allowNoKey,
		Prices:          prices,
		Timeout:         timeout,
		AllowInsecure:   c.AllowLocal || name == "ollama",
		ReasoningEffort: reasoningEffort,
	}, true
}

func (c Config) parsePrice(envKey string) (float64, bool) {
	raw := c.env(envKey)
	if raw == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || v < 0 {
		return 0, false
	}
	return v, true
}

// Enabled reports whether feature is listed in UBYHOST_AI_FEATURES and has at
// least one resolved provider target with credentials.
func (c Config) Enabled(feature string) bool {
	if !c.Features[strings.ToLower(strings.TrimSpace(feature))] {
		return false
	}
	return len(c.ResolveChain(feature)) > 0
}

// FeatureEnabled is a convenience helper for shell/layout gates that only have
// a getenv function.
func FeatureEnabled(getenv func(string) string, feature string) bool {
	if getenv == nil {
		return false
	}
	lookup := func(k string) (string, bool) {
		v := getenv(k)
		return v, v != ""
	}
	return ConfigFromEnv(lookup).Enabled(feature)
}

func (c Config) capEnv(prefix, feature, def string) float64 {
	raw := c.env(prefix + strings.ToUpper(feature))
	if raw == "" {
		raw = def
	}
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		f, _ = strconv.ParseFloat(def, 64)
	}
	return f
}

// MonthlyUSD returns UBYHOST_AI_MONTHLY_USD_<FEATURE> (default 10; guide_translate 2).
func (c Config) MonthlyUSD(feature string) float64 {
	def := "10"
	if feature == "guide_translate" {
		def = "2"
	}
	return c.capEnv("UBYHOST_AI_MONTHLY_USD_", feature, def)
}

// KeyDailyUSD returns UBYHOST_AI_KEY_DAILY_USD_<FEATURE> (default 0; guide_translate 0.05).
func (c Config) KeyDailyUSD(feature string) float64 {
	def := "0"
	if feature == "guide_translate" {
		def = "0.05"
	}
	return c.capEnv("UBYHOST_AI_KEY_DAILY_USD_", feature, def)
}
