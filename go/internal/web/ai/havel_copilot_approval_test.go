package ai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

// havelApproveForTest records a host approval the way the confirm handler does:
// merge the allowlisted overrides, then bind owner, revision and merged steps.
func havelApproveForTest(t *testing.T, ownerID int64, p *HavelActionProposal, overrides map[string]string, now time.Time) {
	t.Helper()
	merged, err := ValidateAndMergeOverrides(p.Steps, overrides)
	if err != nil {
		t.Fatalf("merge overrides: %v", err)
	}
	p.Steps = merged
	if p.Revision == 0 {
		p.Revision = 1
	}
	digest, err := CanonicalProposalDigest(ownerID, p.Revision, p.Steps)
	if err != nil {
		t.Fatal(err)
	}
	p.ApprovedByUserID = ownerID
	p.ApprovedAt = copilotTS(now)
	p.ApprovalExpiresAt = copilotTS(now.Add(HavelApprovalTTL))
	p.ApprovalDigest = digest
	p.CanonicalDigest = digest
}

func havelCreateStaySteps() []HavelProposalStep {
	return []HavelProposalStep{{
		Type: "create_stay", Tier: 1, Title: "Create stay",
		Params: map[string]any{
			"property_id": int64(11), "date_from": "2026-12-10", "date_to": "2026-12-12",
			"guests": int64(2), "guest_email": "guest@example.test",
		},
	}}
}

func TestMergeStepOverridesRefusesIdentityKeys(t *testing.T) {
	base := map[string]any{"property_id": int64(11), "reservation_id": int64(101)}
	out := mergeStepOverrides(base, map[string]string{
		"step_0_property_id":    "12",
		"step_0_reservation_id": "1",
		"step_0_type":           "update_stay",
		"step_0_owner_user_id":  "2",
		"step_0_note":           "hi",
	}, 0)
	if out["property_id"] != int64(11) || out["reservation_id"] != int64(101) {
		t.Fatalf("identity keys changed: %+v", out)
	}
	if _, ok := out["type"]; ok {
		t.Fatalf("type leaked into params: %+v", out)
	}
	if _, ok := out["owner_user_id"]; ok {
		t.Fatalf("owner_user_id leaked into params: %+v", out)
	}
	if out["note"] != "hi" {
		t.Fatalf("editable note not merged: %+v", out)
	}
}

func TestApprovalGateRefusesUnapprovedMutatedAndExpired(t *testing.T) {
	ctx := context.Background()
	now := havelTNow
	p := &HavelActionProposal{ID: "hp_gate", Tier: 1, Steps: havelCreateStaySteps()}

	res, _, ok := ExecuteActionProposalWithConfirm(ctx, nil, 1, p, nil, "", now, true)
	if ok || len(res) != 1 || res[0].Error != "approval_missing" {
		t.Fatalf("unapproved proposal must be refused: ok=%v res=%+v", ok, res)
	}

	havelApproveForTest(t, 1, p, nil, now)
	p.Steps[0].Params["property_id"] = int64(12)
	res, _, ok = ExecuteActionProposalWithConfirm(ctx, nil, 1, p, nil, "", now, true)
	if ok || len(res) != 1 || res[0].Error != "approval_mismatch" {
		t.Fatalf("mutated steps must be refused: ok=%v res=%+v", ok, res)
	}

	havelApproveForTest(t, 1, p, nil, now)
	res, _, ok = ExecuteActionProposalWithConfirm(ctx, nil, 1, p, nil, "", now.Add(HavelApprovalTTL+time.Second), true)
	if ok || len(res) != 1 || res[0].Error != "approval_expired" {
		t.Fatalf("expired approval must be refused: ok=%v res=%+v", ok, res)
	}

	res, _, ok = ExecuteActionProposalWithConfirm(ctx, nil, 1, p, map[string]string{"step_0_summary": "raw"}, "", now, true)
	if ok || len(res) != 1 || res[0].Error != "approval_mismatch" {
		t.Fatalf("raw overrides after approval must be refused: ok=%v res=%+v", ok, res)
	}
}

type confirmCall struct {
	uid       int64
	ct, body  string
	noSession bool
	noToken   bool
}

func havelConfirmMux(pool *pgxpool.Pool, env HavelEnv) *http.ServeMux {
	mux := http.NewServeMux()
	deps := HavelDeps{Pool: pool, Env: env, Now: func() time.Time { return havelTNow }}
	for _, route := range HavelCopilotRoutes(deps, nil) {
		mux.Handle(route.Pattern, route.Handler)
	}
	return mux
}

func havelPostConfirm(t *testing.T, mux *http.ServeMux, pid string, c confirmCall) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/havel/actions/"+pid+"/confirm", strings.NewReader(c.body))
	if c.ct != "" {
		req.Header.Set("Content-Type", c.ct)
	}
	req.AddCookie(&http.Cookie{Name: "ubyhost_csrf", Value: havelTCSRF})
	if !c.noSession {
		req.AddCookie(&http.Cookie{Name: session.CookieName, Value: session.Sign(havelTSecret, map[string]any{"uid": c.uid, "sv": 1}, havelTNow)})
	}
	if !c.noToken {
		req.Header.Set("X-CSRF-Token", havelTToken(t))
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec.Code
}

func havelSavePendingPlan(t *testing.T, pool *pgxpool.Pool, ownerID int64) string {
	t.Helper()
	p, err := CopilotStore{Pool: pool}.SaveProposal(context.Background(), HavelActionProposal{
		OwnerUserID: ownerID, Tier: 1, Summary: "Plan", Steps: havelCreateStaySteps(),
	}, havelTNow)
	if err != nil {
		t.Fatal(err)
	}
	return p.ID
}

func havelProposalStatus(t *testing.T, pool *pgxpool.Pool, pid string) string {
	t.Helper()
	var status string
	if err := pool.QueryRow(context.Background(), `SELECT status FROM havel_action_proposal WHERE id = $1`, pid).Scan(&status); err != nil {
		t.Fatal(err)
	}
	return status
}

func TestHavelConfirmBrowserInputRejectionsKeepProposalPending(t *testing.T) {
	rig := havelNewRig(t, nil)
	mux := havelConfirmMux(rig.pool, rig.env)
	big := strings.Repeat("a", 33<<10)
	cases := []struct {
		name string
		call confirmCall
		want int
	}{
		{"malformed json", confirmCall{uid: 1, ct: "application/json", body: `{"overrides":`}, http.StatusBadRequest},
		{"unknown json field", confirmCall{uid: 1, ct: "application/json", body: `{"overrides":{},"evil":true}`}, http.StatusBadRequest},
		{"trailing json token", confirmCall{uid: 1, ct: "application/json", body: `{"overrides":{}} {}`}, http.StatusBadRequest},
		{"non-positive revision", confirmCall{uid: 1, ct: "application/json", body: `{"revision":0}`}, http.StatusBadRequest},
		{"oversized json", confirmCall{uid: 1, ct: "application/json", body: `{"overrides":{"step_0_summary":"` + big + `"}}`}, http.StatusRequestEntityTooLarge},
		{"oversized form", confirmCall{uid: 1, ct: "application/x-www-form-urlencoded", body: "step_0_summary=" + big}, http.StatusRequestEntityTooLarge},
		{"malformed form", confirmCall{uid: 1, ct: "application/x-www-form-urlencoded", body: "step_0_summary=%zz"}, http.StatusBadRequest},
		{"unsupported media type", confirmCall{uid: 1, ct: "text/plain", body: "x"}, http.StatusUnsupportedMediaType},
		{"tamper property_id", confirmCall{uid: 1, ct: "application/json", body: `{"overrides":{"step_0_property_id":"12"}}`}, http.StatusBadRequest},
		{"tamper reservation_id", confirmCall{uid: 1, ct: "application/json", body: `{"overrides":{"step_0_reservation_id":"102"}}`}, http.StatusBadRequest},
		{"tamper type", confirmCall{uid: 1, ct: "application/x-www-form-urlencoded", body: "step_0_type=update_stay"}, http.StatusBadRequest},
		{"non-editable tier", confirmCall{uid: 1, ct: "application/json", body: `{"overrides":{"step_0_tier":"2"}}`}, http.StatusBadRequest},
		{"out-of-range step", confirmCall{uid: 1, ct: "application/json", body: `{"overrides":{"step_5_summary":"x"}}`}, http.StatusBadRequest},
	}
	for _, tc := range cases {
		pid := havelSavePendingPlan(t, rig.pool, 1)
		if got := havelPostConfirm(t, mux, pid, tc.call); got != tc.want {
			t.Errorf("%s: status %d, want %d", tc.name, got, tc.want)
		}
		if st := havelProposalStatus(t, rig.pool, pid); st != "pending" {
			t.Errorf("%s: proposal status %q, want pending", tc.name, st)
		}
	}
}

func TestHavelConfirmCrossOwnerRefusedAndUntouched(t *testing.T) {
	rig := havelNewRig(t, nil)
	havelExec(t, rig.pool, `INSERT INTO user_account (id, username, password_hash, role, created_at, email, display_name)
		VALUES (2, 'other', 'x', 'host', '2026-01-01', 'other@example.test', 'Other')`,
		`INSERT INTO legal_acceptance (user_account_id, document, version, accepted_at, method) VALUES
		 (2, 'terms', '1.7', '2026-01-01', 'clickwrap'), (2, 'privacy', '1.8', '2026-01-01', 'clickwrap'), (2, 'dpa', '1.8', '2026-01-01', 'clickwrap')`)
	mux := havelConfirmMux(rig.pool, rig.env)
	pid := havelSavePendingPlan(t, rig.pool, 1)
	ctx := context.Background()
	store := CopilotStore{Pool: rig.pool}

	if got := havelPostConfirm(t, mux, pid, confirmCall{uid: 2, ct: "application/json", body: `{}`}); got != http.StatusNotFound {
		t.Errorf("cross-owner confirm status %d, want 404", got)
	}
	if p, err := store.GetProposal(ctx, 2, pid); err != nil || p != nil {
		t.Errorf("cross-owner status lookup leaked proposal: %+v err=%v", p, err)
	}
	if ok, err := store.CancelProposal(ctx, 2, pid); err != nil || ok {
		t.Errorf("cross-owner cancel changed proposal: ok=%v err=%v", ok, err)
	}
	if st := havelProposalStatus(t, rig.pool, pid); st != "pending" {
		t.Errorf("proposal status %q after cross-owner attempts, want pending", st)
	}
}

func TestHavelConfirmRevokedAccessLeavesProposalUntouched(t *testing.T) {
	rig := havelNewRig(t, nil)
	mux := havelConfirmMux(rig.pool, rig.env)
	cases := []struct {
		name string
		call confirmCall
	}{
		{"unauthenticated", confirmCall{uid: 1, ct: "application/json", body: `{}`, noSession: true}},
		{"missing csrf", confirmCall{uid: 1, ct: "application/json", body: `{}`, noToken: true}},
	}
	for _, tc := range cases {
		pid := havelSavePendingPlan(t, rig.pool, 1)
		got := havelPostConfirm(t, mux, pid, tc.call)
		if got == http.StatusOK || got == http.StatusConflict || got == http.StatusNoContent {
			t.Errorf("%s: status %d, want a refusal (login redirect or 401/403)", tc.name, got)
		}
		if st := havelProposalStatus(t, rig.pool, pid); st != "pending" {
			t.Errorf("%s: proposal status %q, want pending", tc.name, st)
		}
	}
}

func TestHavelConfirmHavelOffReturnsForbiddenAndKeepsPending(t *testing.T) {
	rig := havelNewRig(t, map[string]string{"UBYHOST_AI_FEATURES": ""})
	mux := havelConfirmMux(rig.pool, rig.env)
	pid := havelSavePendingPlan(t, rig.pool, 1)
	req := httptest.NewRequest(http.MethodPost, "/havel/actions/"+pid+"/confirm", strings.NewReader(`{"overrides":{}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", havelTToken(t))
	req.AddCookie(&http.Cookie{Name: "ubyhost_csrf", Value: havelTCSRF})
	req.AddCookie(&http.Cookie{Name: session.CookieName, Value: session.Sign(havelTSecret, map[string]any{"uid": int64(1), "sv": 1}, havelTNow)})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "havel_disabled") {
		t.Fatalf("havel off: status %d body %s, want 403 havel_disabled", rec.Code, rec.Body.String())
	}
	if st := havelProposalStatus(t, rig.pool, pid); st != "pending" {
		t.Fatalf("proposal status %q after havel-off confirm, want pending", st)
	}
}

func TestHavelConfirmConcurrentRequestsExecuteOnce(t *testing.T) {
	rig := havelNewRig(t, nil)
	mux := havelConfirmMux(rig.pool, rig.env)
	pid := havelSavePendingPlan(t, rig.pool, 1)
	start := make(chan struct{})
	codes := make(chan int, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			codes <- havelPostConfirm(t, mux, pid, confirmCall{uid: 1, ct: "application/json", body: `{"overrides":{}}`})
		}()
	}
	close(start)
	wg.Wait()
	close(codes)
	var ok, conflict int
	for code := range codes {
		switch code {
		case http.StatusOK:
			ok++
		case http.StatusConflict:
			conflict++
		default:
			t.Errorf("unexpected concurrent status %d", code)
		}
	}
	// With recoverable confirm, an overlapping second request gets 409
	// (proposal_in_progress), while a second request arriving after commit
	// replays the single confirmed result with 200. Both must execute once.
	if ok < 1 || ok+conflict != 2 {
		t.Fatalf("want (200=1,409=1) or idempotent replay (200=2,409=0), got 200=%d 409=%d", ok, conflict)
	}
	if st := havelProposalStatus(t, rig.pool, pid); st != "confirmed" {
		t.Fatalf("proposal status %q after concurrent confirm, want confirmed", st)
	}
	var auditCount int
	if err := rig.pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM audit WHERE owner_user_id = 1`).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount > 1 {
		t.Fatalf("concurrent confirm executed more than once: audit count=%d", auditCount)
	}
}
