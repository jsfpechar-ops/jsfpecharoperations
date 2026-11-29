package authpage

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLoginSentTurnstileWidget(t *testing.T) {
	const (
		siteKey = "1x00000000000000000000AA"
		widget  = `<div class="cf-turnstile" data-sitekey="` + siteKey + `"`
		action  = `data-action="host_login"`
		script  = `https://challenges.cloudflare.com/turnstile/v0/api.js`
	)

	cases := []struct {
		name          string
		siteKey       string
		skipTurnstile bool
		wantWidget    bool
	}{
		{"turnstile on, untrusted device", siteKey, false, true},
		{"turnstile on, trusted device skips widget", siteKey, true, false},
		{"turnstile off, no widget", "", false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			extra := map[string]string{}
			if tc.siteKey != "" {
				extra["TURNSTILE_SITE_KEY"] = tc.siteKey
				extra["TURNSTILE_SECRET"] = "1x0000000000000000000000000000000AA"
				extra["TURNSTILE_HOSTNAMES"] = "ubyhost.test"
			}
			env := Env{Getenv: testEnv(extra), Now: time.Now()}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/login", nil)
			err := Render(rec, req, env, nil, "login_sent", LoginSentData{
				Email:         "host@example.test",
				Next:          "/",
				Remember:      true,
				SkipTurnstile: tc.skipTurnstile,
			}, http.StatusOK)
			if err != nil {
				t.Fatalf("Render login_sent: %v", err)
			}
			body := rec.Body.String()
			if got := strings.Contains(body, widget); got != tc.wantWidget {
				t.Errorf("widget present = %v, want %v", got, tc.wantWidget)
			}
			if got := strings.Contains(body, action); got != tc.wantWidget {
				t.Errorf("data-action present = %v, want %v", got, tc.wantWidget)
			}
			if got := strings.Contains(body, script); got != tc.wantWidget {
				t.Errorf("api.js script present = %v, want %v", got, tc.wantWidget)
			}
		})
	}
}
