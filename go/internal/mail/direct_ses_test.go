package mail

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSendDirectSESAndStagingAllowlist(t *testing.T) {
	var gotAuth, gotSubject, gotTo string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		var payload struct {
			Destination struct {
				ToAddresses []string `json:"ToAddresses"`
			} `json:"Destination"`
			Content struct {
				Simple struct {
					Subject struct {
						Data string `json:"Data"`
					} `json:"Subject"`
				} `json:"Simple"`
			} `json:"Content"`
		}
		_ = json.Unmarshal(raw, &payload)
		if len(payload.Destination.ToAddresses) > 0 {
			gotTo = payload.Destination.ToAddresses[0]
		}
		gotSubject = payload.Content.Simple.Subject.Data
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"MessageId":"msg-direct-42"}`))
	}))
	defer srv.Close()

	cfg := Config{
		Backend:         BackendSES,
		Deployment:      "staging",
		From:            "noreply@ubyhost.cz",
		SESRegion:       "eu-central-1",
		AccessKeyID:     "AKIAEXAMPLE",
		SecretAccessKey: "secret-key-example",
		Allowlist:       []string{"@ubyhost.cz"},
		SESEndpoint:     srv.URL,
		Now:             func() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) },
	}

	if _, err := cfg.SendDirect(context.Background(), "outside@example.com", "Alert", "Body"); err == nil {
		t.Fatal("staging allowlist must block non-allowlisted recipient")
	}

	id, err := cfg.SendDirect(context.Background(), "ops@ubyhost.cz", "Watchdog stall alert", "Queue stalled")
	if err != nil {
		t.Fatalf("expected direct SES success, got %v", err)
	}
	if id != "msg-direct-42" || gotTo != "ops@ubyhost.cz" || gotSubject != "Watchdog stall alert" {
		t.Fatalf("unexpected delivery: id=%q to=%q subj=%q", id, gotTo, gotSubject)
	}
	if !strings.HasPrefix(gotAuth, "AWS4-HMAC-SHA256 ") {
		t.Fatalf("missing SigV4 header: %q", gotAuth)
	}

	consoleCfg := Config{Backend: BackendConsole}
	cid, err := consoleCfg.SendDirect(context.Background(), "ops@ubyhost.cz", "Test", "Body")
	if err != nil || cid != "console-direct" {
		t.Fatalf("console direct failed: id=%q err=%v", cid, err)
	}
}
