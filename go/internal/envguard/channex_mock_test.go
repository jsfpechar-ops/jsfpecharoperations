package envguard

import "testing"

func envMap(kv map[string]string) func(string) string {
	return func(k string) string { return kv[k] }
}

func TestValidateChannexMockRefusesProductionAndLiveUbyPort(t *testing.T) {
	cases := map[string]map[string]string{
		"production deployment": {"UBYHOST_CHANNEX_MODE": "mock", "UBYHOST_DEPLOYMENT": "production"},
		"production casing":     {"UBYHOST_CHANNEX_MODE": "MOCK", "UBYHOST_DEPLOYMENT": " Production "},
		"live ubyport prod":     {"UBYHOST_CHANNEX_MODE": "mock", "UBYHOST_DEPLOYMENT": "staging", "UBYHOST_UBYPORT_ENV": "prod"},
		"legacy ubyport prod":   {"UBYHOST_CHANNEX_MODE": "mock", "UBYHOST_DEPLOYMENT": "staging", "UBYPORT_ENV": "PROD"},
		"unknown deployment":    {"UBYHOST_CHANNEX_MODE": "mock", "UBYHOST_DEPLOYMENT": "dev"},
	}
	for name, env := range cases {
		t.Run(name, func(t *testing.T) {
			if err := ValidateChannexMock(envMap(env)); err == nil {
				t.Fatal("expected refusal, got nil")
			}
			if ChannexMockActive(envMap(env)) {
				t.Fatal("mock must not activate when refused")
			}
		})
	}
}

func TestValidateChannexMockAllowsStagingAndLocal(t *testing.T) {
	cases := map[string]map[string]string{
		"staging":     {"UBYHOST_CHANNEX_MODE": "mock", "UBYHOST_DEPLOYMENT": "staging", "UBYHOST_UBYPORT_ENV": "mock"},
		"local unset": {"UBYHOST_CHANNEX_MODE": "mock"},
	}
	for name, env := range cases {
		t.Run(name, func(t *testing.T) {
			if err := ValidateChannexMock(envMap(env)); err != nil {
				t.Fatalf("unexpected refusal: %v", err)
			}
			if !ChannexMockActive(envMap(env)) {
				t.Fatal("mock should be active on staging or local")
			}
		})
	}
}

func TestChannexMockOffWhenModeUnset(t *testing.T) {
	env := envMap(map[string]string{"UBYHOST_DEPLOYMENT": "production", "UBYHOST_UBYPORT_ENV": "prod"})
	if err := ValidateChannexMock(env); err != nil {
		t.Fatalf("no mode set must never refuse startup: %v", err)
	}
	if ChannexMockActive(env) {
		t.Fatal("mock active without UBYHOST_CHANNEX_MODE")
	}
}
