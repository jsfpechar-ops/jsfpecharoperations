package mail

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStagingSESAllowlistConfig(t *testing.T) {
	g := obLoadGolden(t)
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	baseSES := func(extra map[string]string) map[string]string {
		m := map[string]string{
			"UBYHOST_DATA_KEYS":             g.FernetKey,
			"UBYHOST_DATA_KEY_LEGACY":       "0",
			"UBYHOST_MAIL_BACKEND":          "ses",
			"UBYHOST_MAIL_FROM":             "noreply@ubyhost.com",
			"UBYHOST_AWS_ACCESS_KEY_ID":     "AKID",
			"UBYHOST_AWS_SECRET_ACCESS_KEY": "SECRET",
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}

	// Staging without allowlist must be rejected.
	if _, err := ConfigFromEnv(env(baseSES(map[string]string{
		"UBYHOST_DEPLOYMENT": "staging",
	}))); err == nil {
		t.Fatal("staging ses without UBYHOST_MAIL_ALLOWLIST must fail")
	}

	// Staging with malformed/empty allowlist must fail closed.
	if _, err := ConfigFromEnv(env(baseSES(map[string]string{
		"UBYHOST_DEPLOYMENT":     "staging",
		"UBYHOST_MAIL_ALLOWLIST": " , @ , notanemail , @.bad ",
	}))); err == nil {
		t.Fatal("staging ses with invalid UBYHOST_MAIL_ALLOWLIST must fail closed")
	}

	// Local/unknown deployment must still be rejected even with an allowlist.
	for _, dep := range []string{"local", "dev", ""} {
		if _, err := ConfigFromEnv(env(baseSES(map[string]string{
			"UBYHOST_DEPLOYMENT":     dep,
			"UBYHOST_MAIL_ALLOWLIST": "owner@example.com",
		}))); err == nil {
			t.Fatalf("deployment %q ses must fail even with allowlist", dep)
		}
	}

	// Staging with valid allowlist is accepted and normalised.
	cfg, err := ConfigFromEnv(env(baseSES(map[string]string{
		"UBYHOST_DEPLOYMENT":     "staging",
		"UBYHOST_MAIL_ALLOWLIST": " Owner@Example.COM , @UbyHost.com ",
	})))
	if err != nil {
		t.Fatalf("staging ses with allowlist failed: %v", err)
	}
	if len(cfg.Allowlist) != 2 || cfg.Allowlist[0] != "owner@example.com" || cfg.Allowlist[1] != "@ubyhost.com" {
		t.Fatalf("unexpected allowlist: %#v", cfg.Allowlist)
	}

	// Production without allowlist remains accepted.
	prodCfg, err := ConfigFromEnv(env(baseSES(map[string]string{
		"UBYHOST_DEPLOYMENT": "production",
	})))
	if err != nil {
		t.Fatalf("production ses without allowlist failed: %v", err)
	}
	if !prodCfg.AllowsRecipient("anyone@guest.example") {
		t.Fatal("production without allowlist must allow any recipient")
	}
}

func TestConfigAllowsRecipient(t *testing.T) {
	staging := Config{
		Deployment: "staging",
		Allowlist:  []string{"owner@example.com", "@ubyhost.com"},
	}
	for _, tc := range []struct {
		addr string
		want bool
	}{
		{"owner@example.com", true},
		{"  OWNER@Example.COM ", true},
		{"Josef <owner@example.com>", true},
		{"qa@ubyhost.com", true},
		{"QA@UBYHOST.COM", true},
		{"guest@example.com", false},
		{"attacker@evilubyhost.com", false},
		{"attacker@sub.ubyhost.com", false},
		{"", false},
		{"not-an-email", false},
	} {
		if got := staging.AllowsRecipient(tc.addr); got != tc.want {
			t.Errorf("staging.AllowsRecipient(%q) = %v, want %v", tc.addr, got, tc.want)
		}
	}

	// Fail closed on non-production when allowlist is empty.
	emptyStaging := Config{Deployment: "staging"}
	if emptyStaging.AllowsRecipient("owner@ubyhost.com") {
		t.Fatal("staging with empty allowlist must fail closed")
	}
	emptyLocal := Config{Deployment: "local"}
	if emptyLocal.AllowsRecipient("owner@ubyhost.com") {
		t.Fatal("local with empty allowlist must fail closed")
	}

	// Production with no allowlist allows everyone.
	prod := Config{Deployment: "production"}
	if !prod.AllowsRecipient("guest@anywhere.example") {
		t.Fatal("production without allowlist must allow everyone")
	}
}

func TestDrainStagingSESAllowlistEnforcement(t *testing.T) {
	g := obLoadGolden(t)
	pool := obTestPool(t)
	cfg := obTestConfig(t, g)
	cfg.Deployment = "staging"
	cfg.Allowlist = []string{"owner@example.com", "@ubyhost.com"}

	var sesCalls int
	var lastBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sesCalls++
		raw, _ := io.ReadAll(r.Body)
		lastBody = nil
		_ = json.Unmarshal(raw, &lastBody)
		_, _ = io.WriteString(w, `{"MessageId":"ses-stg-1"}`)
	}))
	defer srv.Close()
	cfg.SESEndpoint = srv.URL

	// Capture slog output to verify warning text and no PII leak.
	var logBuf bytes.Buffer
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	defer slog.SetDefault(prevLogger)

	// 1. Allowlisted primary recipient with non-allowlisted CC -> SES called, CC stripped.
	var idAllow int64
	err := pool.QueryRow(context.Background(),
		`INSERT INTO email_outbox (idempotency_key, kind, to_email, cc_email, subject, payload, state, attempts, next_attempt_at, created_at, updated_at)
		 VALUES ('stg-allow-strip-cc', 'host_alert', 'owner@example.com', 'realguest@guest.example', 'Subject', $1, 'queued', 0, '2026-11-13T09:00:00+00:00', '2026-11-13T09:00:00+00:00', '2026-11-13T09:00:00+00:00')
		 RETURNING id`, `{"text":"hello"}`).Scan(&idAllow)
	if err != nil {
		t.Fatal(err)
	}

	// 2. Non-allowlisted primary recipient -> SES NOT called, falls back to console delivery.
	blockedAddr := "realguest@guest.example"
	idBlocked := obQueue(t, pool, "stg-blocked", "guest_welcome", blockedAddr, map[string]any{"text": "welcome"}, 0, "2026-11-13T09:00:00+00:00")

	// 3. Allowlisted domain recipient with allowlisted CC -> SES called with CC kept.
	var idBothAllow int64
	err = pool.QueryRow(context.Background(),
		`INSERT INTO email_outbox (idempotency_key, kind, to_email, cc_email, subject, payload, state, attempts, next_attempt_at, created_at, updated_at)
		 VALUES ('stg-both-allow', 'host_alert', 'qa@ubyhost.com', 'owner@example.com', 'Subject', $1, 'queued', 0, '2026-11-13T09:00:00+00:00', '2026-11-13T09:00:00+00:00', '2026-11-13T09:00:00+00:00')
		 RETURNING id`, `{"text":"both"}`).Scan(&idBothAllow)
	if err != nil {
		t.Fatal(err)
	}

	// Drain one row at a time so we can inspect each SES call.
	sum, err := Drain(context.Background(), pool, cfg, 1)
	if err != nil || sum.Sent != 1 {
		t.Fatalf("drain 1: %+v %v", sum, err)
	}
	if sesCalls != 1 {
		t.Fatalf("row 1 should call SES once, got %d", sesCalls)
	}
	dest := lastBody["Destination"].(map[string]any)
	if _, hasCC := dest["CcAddresses"]; hasCC {
		t.Fatalf("non-allowlisted CC should have been stripped, got %v", dest["CcAddresses"])
	}
	if state, _, _, provider, _ := obRowState(t, pool, idAllow); state != "sent" || provider == nil || *provider != "ses-stg-1" {
		t.Fatalf("row 1 state=%s provider=%v", state, provider)
	}

	// Row 2: blocked primary recipient.
	sum, err = Drain(context.Background(), pool, cfg, 1)
	if err != nil || sum.Sent != 1 {
		t.Fatalf("drain 2: %+v %v", sum, err)
	}
	if sesCalls != 1 {
		t.Fatalf("blocked recipient must NOT call SES, calls=%d", sesCalls)
	}
	if state, _, _, provider, _ := obRowState(t, pool, idBlocked); state != "sent" || provider == nil || !strings.HasPrefix(*provider, "console:") {
		t.Fatalf("blocked recipient should fall back to console, state=%s provider=%v", state, provider)
	}
	var consoleCount int
	if err := pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM console_mail_log WHERE outbox_id = $1`, idBlocked).Scan(&consoleCount); err != nil || consoleCount != 1 {
		t.Fatalf("expected console_mail_log row for blocked recipient: count=%d err=%v", consoleCount, err)
	}
	logs := logBuf.String()
	if !strings.Contains(logs, "staging ses blocked non-allowlisted recipient") {
		t.Fatalf("expected warning log, got: %s", logs)
	}
	if strings.Contains(logs, blockedAddr) {
		t.Fatalf("warning log must not contain raw email PII: %s", logs)
	}
	if !strings.Contains(logs, MaskEmail(blockedAddr)) {
		t.Fatalf("warning log should contain masked email %s, got: %s", MaskEmail(blockedAddr), logs)
	}

	// Row 3: both To and CC allowlisted -> CC kept.
	sum, err = Drain(context.Background(), pool, cfg, 1)
	if err != nil || sum.Sent != 1 {
		t.Fatalf("drain 3: %+v %v", sum, err)
	}
	if sesCalls != 2 {
		t.Fatalf("row 3 should call SES, calls=%d", sesCalls)
	}
	dest = lastBody["Destination"].(map[string]any)
	ccs, ok := dest["CcAddresses"].([]any)
	if !ok || len(ccs) != 1 || ccs[0] != "owner@example.com" {
		t.Fatalf("allowlisted CC should be kept, got %#v", dest["CcAddresses"])
	}
	if state, _, _, _, _ := obRowState(t, pool, idBothAllow); state != "sent" {
		t.Fatalf("row 3 state=%s", state)
	}
}

func TestStagingSESRawStripsNonAllowlistedCCAndDefenseInDepth(t *testing.T) {
	cfg := Config{
		Backend:    BackendSES,
		Deployment: "staging",
		From:       "noreply@ubyhost.com",
		Allowlist:  []string{"owner@example.com"},
	}

	// Defense-in-depth: obSendSES refuses non-allowlisted primary recipient even if called directly.
	if _, err := cfg.obSendSES(context.Background(), obRow{To: "guest@other.example", Subject: "Hi"}, obPayload{}, "body", "", nil); err == nil {
		t.Fatal("obSendSES must refuse non-allowlisted recipient on staging")
	}

	// Raw MIME message with attachment must strip non-allowlisted CC from both Destination and MIME headers.
	req, err := cfg.obBuildSESRequest(
		obRow{ID: 7, Kind: "host_alert", To: "owner@example.com", CC: "guest@other.example", Subject: "With file"},
		obPayload{}, "hello", "", []obAttachment{{Filename: "a.txt", Maintype: "text", Subtype: "plain", Data: []byte("hi")}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(req.Destination.CcAddresses) != 0 {
		t.Fatalf("CcAddresses must be empty, got %v", req.Destination.CcAddresses)
	}
	rawBytes, err := base64.StdEncoding.DecodeString(req.Content.Raw.Data)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawBytes), "guest@other.example") {
		t.Fatalf("raw MIME must not contain stripped CC address")
	}
}
