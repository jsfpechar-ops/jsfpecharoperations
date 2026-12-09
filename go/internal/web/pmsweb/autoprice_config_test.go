package pmsweb

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
)

func TestValidateAutopriceConfig(t *testing.T) {
	tests := []struct {
		name string
		cfg  AutopriceConfig
		want error
	}{
		{"ordered bounds with balanced preset pass", AutopriceConfig{FloorCZK: 800, BaseCZK: 1200, CeilingCZK: 2500, Preset: AutopricePresetBalanced}, nil},
		{"equal bounds pass", AutopriceConfig{FloorCZK: 1000, BaseCZK: 1000, CeilingCZK: 1000, Preset: AutopricePresetMaxOccupancy}, nil},
		{"zero floor is rejected", AutopriceConfig{FloorCZK: 0, BaseCZK: 500, CeilingCZK: 900, Preset: AutopricePresetBalanced}, ErrAutopriceFloorNotPositive},
		{"negative floor is rejected", AutopriceConfig{FloorCZK: -1, BaseCZK: 500, CeilingCZK: 900, Preset: AutopricePresetBalanced}, ErrAutopriceFloorNotPositive},
		{"floor above base is rejected", AutopriceConfig{FloorCZK: 600, BaseCZK: 500, CeilingCZK: 900, Preset: AutopricePresetBalanced}, ErrAutopriceOrder},
		{"base above ceiling is rejected", AutopriceConfig{FloorCZK: 400, BaseCZK: 950, CeilingCZK: 900, Preset: AutopricePresetBalanced}, ErrAutopriceOrder},
		{"unknown preset is rejected", AutopriceConfig{FloorCZK: 400, BaseCZK: 500, CeilingCZK: 900, Preset: "aggressive"}, ErrAutopricePreset},
		{"empty preset is rejected", AutopriceConfig{FloorCZK: 400, BaseCZK: 500, CeilingCZK: 900}, ErrAutopricePreset},
		{"max_rate preset passes", AutopriceConfig{FloorCZK: 400, BaseCZK: 500, CeilingCZK: 900, Preset: AutopricePresetMaxRate}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateAutopriceConfig(tt.cfg)
			if !errors.Is(err, tt.want) {
				t.Fatalf("ValidateAutopriceConfig() = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestParseAutopriceForm(t *testing.T) {
	valid := url.Values{
		"enabled":     {"1"},
		"floor_czk":   {" 800 "},
		"base_czk":    {"1200"},
		"ceiling_czk": {"2500"},
		"preset":      {"max_occupancy"},
	}
	cfg, err := ParseAutopriceForm(valid)
	if err != nil {
		t.Fatalf("ParseAutopriceForm(valid) error = %v", err)
	}
	want := AutopriceConfig{Enabled: true, FloorCZK: 800, BaseCZK: 1200, CeilingCZK: 2500, Preset: AutopricePresetMaxOccupancy}
	if cfg != want {
		t.Fatalf("ParseAutopriceForm(valid) = %+v, want %+v", cfg, want)
	}

	off := url.Values{"floor_czk": {"800"}, "base_czk": {"1200"}, "ceiling_czk": {"2500"}, "preset": {"balanced"}}
	if cfg, err := ParseAutopriceForm(off); err != nil || cfg.Enabled {
		t.Fatalf("unchecked toggle should parse as disabled, got %+v, %v", cfg, err)
	}

	cases := []struct {
		name string
		form url.Values
		want error
	}{
		{"decimal price is not an integer", url.Values{"floor_czk": {"800.5"}, "base_czk": {"1200"}, "ceiling_czk": {"2500"}, "preset": {"balanced"}}, ErrAutopriceNotInteger},
		{"missing price is not an integer", url.Values{"base_czk": {"1200"}, "ceiling_czk": {"2500"}, "preset": {"balanced"}}, ErrAutopriceNotInteger},
		{"out of order prices are rejected", url.Values{"floor_czk": {"1300"}, "base_czk": {"1200"}, "ceiling_czk": {"2500"}, "preset": {"balanced"}}, ErrAutopriceOrder},
		{"unknown preset is rejected", url.Values{"floor_czk": {"800"}, "base_czk": {"1200"}, "ceiling_czk": {"2500"}, "preset": {"x"}}, ErrAutopricePreset},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ParseAutopriceForm(tt.form); !errors.Is(err, tt.want) {
				t.Fatalf("ParseAutopriceForm() error = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestAutopriceI18NParity(t *testing.T) {
	var catalog map[string]map[string]string
	if err := json.Unmarshal(channelsI18nJSON, &catalog); err != nil {
		t.Fatalf("i18n.json: %v", err)
	}
	keys := []string{
		"autoprice.summary", "autoprice.hint", "autoprice.enabled", "autoprice.floor", "autoprice.base",
		"autoprice.ceiling", "autoprice.preset", "autoprice.preset.max_occupancy", "autoprice.preset.balanced",
		"autoprice.preset.max_rate", "autoprice.submit", "autoprice.err.not_integer",
		"autoprice.err.floor_positive", "autoprice.err.order", "autoprice.err.preset",
	}
	for _, lang := range []string{"cs", "en"} {
		for _, key := range keys {
			val, ok := catalog[lang][key]
			if !ok || strings.TrimSpace(val) == "" {
				t.Fatalf("%s is missing %s", lang, key)
			}
			if strings.Contains(val, "\u2014") {
				t.Fatalf("%s %s contains an em dash", lang, key)
			}
		}
	}
}
