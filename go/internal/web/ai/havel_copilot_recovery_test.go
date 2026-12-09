package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

var recoveryTS = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func TestHavelRecoveryReclaimsExpiredLeaseAndRunsOnce(t *testing.T) {
	ctx := context.Background()
	pool := havelExecFixtures(t)
	store := CopilotStore{Pool: pool}
	p := HavelActionProposal{ID: "prop-rec-claim", Tier: 1, Steps: []HavelProposalStep{{
		Type: "create_stay", Tier: 1,
		Params: map[string]any{"property_id": int64(11), "date_from": "2027-03-01", "date_to": "2027-03-03", "guests": int64(2)},
	}}}
	persistExecTestProposal(t, pool, &p)
	havelApproveForTest(t, 1, &p, nil, recoveryTS)
	if _, err := store.ClaimApprovedProposal(ctx, 1, 1, p.ID, p.Revision, p.Steps, p.ApprovalDigest, recoveryTS); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE havel_action_proposal SET execution_lease_until = '2000-01-01T00:00:00Z' WHERE id = $1`, p.ID); err != nil {
		t.Fatal(err)
	}
	reclaimed, err := store.ReclaimStaleExecution(ctx, 1, p.ID, p.Revision, p.ApprovalDigest, recoveryTS)
	if err != nil || reclaimed == nil {
		t.Fatalf("reclaim: proposal=%v err=%v", reclaimed, err)
	}
	results, _, ok := ExecuteActionProposalWithConfirm(ctx, pool, 1, reclaimed, nil, "", recoveryTS, true)
	if !ok {
		t.Fatalf("execute: %+v", results)
	}
	if err := store.FinishProposal(ctx, 1, p.ID, "confirmed", results, ""); err != nil {
		t.Fatalf("finish: %v", err)
	}
	var stays, outcomes int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM reservation WHERE apartment_id = 11 AND source = 'manual' AND substr(date_from,1,10) = '2027-03-01'`).Scan(&stays); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM havel_proposal_step_outcome WHERE proposal_id = $1 AND status = 'succeeded'`, p.ID).Scan(&outcomes); err != nil {
		t.Fatal(err)
	}
	if stays != 1 || outcomes != 1 {
		t.Fatalf("stays=%d outcomes=%d; want 1 and 1", stays, outcomes)
	}
}

func TestHavelRecoveryReplaysCompletedStepBetweenSteps(t *testing.T) {
	ctx := context.Background()
	pool := havelExecFixtures(t)
	step0 := HavelProposalStep{Type: "create_stay", Tier: 1, Params: map[string]any{
		"property_id": int64(11), "date_from": "2027-03-10", "date_to": "2027-03-12", "guests": int64(2),
	}}
	step1 := HavelProposalStep{Type: "update_stay", Tier: 1, Params: map[string]any{
		"reservation_id": "from_step_1", "date_to": "2027-03-13",
	}}
	p := HavelActionProposal{ID: "prop-rec-between", Tier: 1, Steps: []HavelProposalStep{step0}}
	persistExecTestProposal(t, pool, &p)
	havelApproveForTest(t, 1, &p, nil, recoveryTS)
	if _, _, ok := ExecuteActionProposalWithConfirm(ctx, pool, 1, &p, nil, "", recoveryTS, true); !ok {
		t.Fatal("first run (step 1 only) failed")
	}
	p.Steps = []HavelProposalStep{step0, step1}
	havelApproveForTest(t, 1, &p, nil, recoveryTS)
	results, _, ok := ExecuteActionProposalWithConfirm(ctx, pool, 1, &p, nil, "", recoveryTS, true)
	if !ok || len(results) != 2 || !results[0].OK || !results[1].OK {
		t.Fatalf("retry: ok=%v results=%+v", ok, results)
	}
	var stays int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM reservation WHERE apartment_id = 11 AND source = 'manual' AND substr(date_from,1,10) = '2027-03-10'`).Scan(&stays); err != nil {
		t.Fatal(err)
	}
	if stays != 1 {
		t.Fatalf("stays=%d; want 1 (step 1 must not run twice)", stays)
	}
}

func TestHavelRecoveryFinishFailureIsSurfacedAndRetryable(t *testing.T) {
	ctx := context.Background()
	pool := havelExecFixtures(t)
	store := CopilotStore{Pool: pool}
	p := HavelActionProposal{ID: "prop-rec-finish", Tier: 1, Steps: []HavelProposalStep{{
		Type: "create_stay", Tier: 1,
		Params: map[string]any{"property_id": int64(11), "date_from": "2027-03-20", "date_to": "2027-03-22", "guests": int64(2)},
	}}}
	persistExecTestProposal(t, pool, &p)
	havelApproveForTest(t, 1, &p, nil, recoveryTS)
	if _, err := store.ClaimApprovedProposal(ctx, 1, 1, p.ID, p.Revision, p.Steps, p.ApprovalDigest, recoveryTS); err != nil {
		t.Fatalf("claim: %v", err)
	}
	results, _, ok := ExecuteActionProposalWithConfirm(ctx, pool, 1, &p, nil, "", recoveryTS, true)
	if !ok {
		t.Fatalf("execute: %+v", results)
	}
	if err := store.FinishProposal(ctx, 999, p.ID, "confirmed", results, ""); err == nil {
		t.Fatal("finish for a non-owner must fail, not report success")
	}
	if err := store.FinishProposal(ctx, 1, p.ID, "confirmed", results, ""); err != nil {
		t.Fatalf("retry finish: %v", err)
	}
	got, err := store.GetProposal(ctx, 1, p.ID)
	if err != nil || got == nil || got.Status != "confirmed" {
		t.Fatalf("after retry: proposal=%+v err=%v", got, err)
	}
	var stays int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM reservation WHERE apartment_id = 11 AND source = 'manual' AND substr(date_from,1,10) = '2027-03-20'`).Scan(&stays); err != nil {
		t.Fatal(err)
	}
	if stays != 1 {
		t.Fatalf("stays=%d; want 1", stays)
	}
}

func TestHavelRecoveryConcurrentClaimOnlyOneWins(t *testing.T) {
	ctx := context.Background()
	pool := havelExecFixtures(t)
	store := CopilotStore{Pool: pool}
	p := HavelActionProposal{ID: "prop-rec-race", Tier: 1, Steps: []HavelProposalStep{{
		Type: "create_stay", Tier: 1,
		Params: map[string]any{"property_id": int64(11), "date_from": "2027-04-10", "date_to": "2027-04-12", "guests": int64(2)},
	}}}
	persistExecTestProposal(t, pool, &p)
	havelApproveForTest(t, 1, &p, nil, recoveryTS)

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		wins int
	)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := store.ClaimApprovedProposal(ctx, 1, 1, p.ID, p.Revision, p.Steps, p.ApprovalDigest, recoveryTS)
			if err == nil && got != nil {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if wins != 1 {
		t.Fatalf("concurrent claims won=%d; want exactly 1", wins)
	}
	live, err := store.ReclaimStaleExecution(ctx, 1, p.ID, p.Revision, p.ApprovalDigest, recoveryTS)
	if err != nil || live != nil {
		t.Fatalf("live lease must not be reclaimed: proposal=%v err=%v", live, err)
	}
}

func TestHavelRecoveryCreateStayOverlapPolicy(t *testing.T) {
	ctx := context.Background()
	pool := havelExecFixtures(t)
	run := func(id string, extra map[string]any) HavelStepResult {
		params := map[string]any{"property_id": int64(11), "date_from": "2027-04-01", "date_to": "2027-04-03", "guests": int64(2)}
		for k, v := range extra {
			params[k] = v
		}
		p := HavelActionProposal{ID: id, Tier: 1, Steps: []HavelProposalStep{{Type: "create_stay", Tier: 1, Params: params}}}
		persistExecTestProposal(t, pool, &p)
		havelApproveForTest(t, 1, &p, nil, recoveryTS)
		results, _, _ := ExecuteActionProposalWithConfirm(ctx, pool, 1, &p, nil, "", recoveryTS, true)
		if len(results) != 1 {
			t.Fatalf("%s: results=%+v", id, results)
		}
		return results[0]
	}
	if first := run("prop-rec-ov-1", nil); !first.OK {
		t.Fatalf("first stay: %+v", first)
	}
	if rejected := run("prop-rec-ov-2", nil); rejected.OK {
		t.Fatal("overlapping create_stay must be rejected by default")
	}
	if allowed := run("prop-rec-ov-3", map[string]any{"allow_overlap": true}); !allowed.OK {
		t.Fatalf("allow_overlap create_stay: %+v", allowed)
	}
	var stays int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM reservation WHERE apartment_id = 11 AND source = 'manual' AND substr(date_from,1,10) = '2027-04-01'`).Scan(&stays); err != nil {
		t.Fatal(err)
	}
	if stays != 2 {
		t.Fatalf("stays=%d; want 2 (first + allow_overlap)", stays)
	}
}

func recoveryStaySteps(dateFrom, dateTo string) []HavelProposalStep {
	return []HavelProposalStep{{
		Type: "create_stay", Tier: 1, Title: "Create stay",
		Params: map[string]any{
			"property_id": int64(11), "date_from": dateFrom, "date_to": dateTo,
			"guests": int64(2), "guest_email": "guest@example.test",
		},
	}}
}

func recoveryPlan(t *testing.T, pool *pgxpool.Pool, dateFrom, dateTo string) string {
	t.Helper()
	p, err := CopilotStore{Pool: pool}.SaveProposal(context.Background(), HavelActionProposal{
		OwnerUserID: 1, Tier: 1, Summary: "Plan", Steps: recoveryStaySteps(dateFrom, dateTo),
	}, havelTNow)
	if err != nil {
		t.Fatal(err)
	}
	return p.ID
}

func recoveryClaim(t *testing.T, pool *pgxpool.Pool, pid string) {
	t.Helper()
	ctx := context.Background()
	store := CopilotStore{Pool: pool}
	p, err := store.GetProposal(ctx, 1, pid)
	if err != nil || p == nil {
		t.Fatalf("load proposal: proposal=%v err=%v", p, err)
	}
	havelApproveForTest(t, 1, p, nil, havelTNow)
	claimed, err := store.ClaimApprovedProposal(ctx, 1, 1, pid, p.Revision, p.Steps, p.ApprovalDigest, havelTNow)
	if err != nil || claimed == nil {
		t.Fatalf("claim: proposal=%v err=%v", claimed, err)
	}
}

func recoveryPost(t *testing.T, mux *http.ServeMux, pid, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/havel/actions/"+pid+"/confirm", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", havelTToken(t))
	req.AddCookie(&http.Cookie{Name: "ubyhost_csrf", Value: havelTCSRF})
	req.AddCookie(&http.Cookie{Name: session.CookieName, Value: session.Sign(havelTSecret, map[string]any{"uid": int64(1), "sv": 1}, havelTNow)})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func recoveryJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("body %q: %v", rec.Body.String(), err)
	}
	return out
}

func recoveryStayCount(t *testing.T, pool *pgxpool.Pool, dateFrom string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM reservation WHERE apartment_id = 11 AND source = 'manual' AND substr(date_from,1,10) = $1`, dateFrom).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestHavelConfirmRecoveryHTTP(t *testing.T) {
	t.Run("confirmed retry with matching digest replays without side effects", func(t *testing.T) {
		rig := havelNewRig(t, nil)
		mux := havelConfirmMux(rig.pool, rig.env)
		pid := recoveryPlan(t, rig.pool, "2027-03-01", "2027-03-03")
		if first := recoveryPost(t, mux, pid, `{}`); first.Code != http.StatusOK {
			t.Fatalf("first confirm: status %d body %s", first.Code, first.Body.String())
		}
		retry := recoveryPost(t, mux, pid, `{}`)
		body := recoveryJSON(t, retry)
		if retry.Code != http.StatusOK || body["recovered"] != true || body["status"] != "confirmed" {
			t.Fatalf("retry: status %d body %s", retry.Code, retry.Body.String())
		}
		if n := recoveryStayCount(t, rig.pool, "2027-03-01"); n != 1 {
			t.Fatalf("stays=%d after retry; want 1", n)
		}
		var outcomes int
		if err := rig.pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM havel_proposal_step_outcome WHERE proposal_id = $1 AND status = 'succeeded'`, pid).Scan(&outcomes); err != nil {
			t.Fatal(err)
		}
		if outcomes != 1 {
			t.Fatalf("succeeded step outcomes=%d; want 1", outcomes)
		}
	})

	t.Run("confirmed retry with mismatched override returns 409", func(t *testing.T) {
		rig := havelNewRig(t, nil)
		mux := havelConfirmMux(rig.pool, rig.env)
		pid := recoveryPlan(t, rig.pool, "2027-03-05", "2027-03-07")
		if first := recoveryPost(t, mux, pid, `{}`); first.Code != http.StatusOK {
			t.Fatalf("first confirm: status %d body %s", first.Code, first.Body.String())
		}
		retry := recoveryPost(t, mux, pid, `{"overrides":{"step_0_summary":"Changed guest"}}`)
		if retry.Code != http.StatusConflict || !strings.Contains(retry.Body.String(), "approval_mismatch") {
			t.Fatalf("mismatched retry: status %d body %s; want 409 approval_mismatch", retry.Code, retry.Body.String())
		}
		if n := recoveryStayCount(t, rig.pool, "2027-03-05"); n != 1 {
			t.Fatalf("stays=%d after mismatched retry; want 1", n)
		}
	})

	t.Run("executing with live lease returns 409 proposal_in_progress", func(t *testing.T) {
		rig := havelNewRig(t, nil)
		mux := havelConfirmMux(rig.pool, rig.env)
		pid := recoveryPlan(t, rig.pool, "2027-03-10", "2027-03-12")
		recoveryClaim(t, rig.pool, pid)
		rec := recoveryPost(t, mux, pid, `{}`)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "proposal_in_progress") {
			t.Fatalf("live lease: status %d body %s; want 409 proposal_in_progress", rec.Code, rec.Body.String())
		}
		if st := havelProposalStatus(t, rig.pool, pid); st != "executing" {
			t.Fatalf("proposal status %q; want executing", st)
		}
		if n := recoveryStayCount(t, rig.pool, "2027-03-10"); n != 0 {
			t.Fatalf("stays=%d while lease is live; want 0", n)
		}
	})

	t.Run("executing with expired lease is reclaimed and completed", func(t *testing.T) {
		rig := havelNewRig(t, nil)
		mux := havelConfirmMux(rig.pool, rig.env)
		pid := recoveryPlan(t, rig.pool, "2027-03-15", "2027-03-17")
		recoveryClaim(t, rig.pool, pid)
		if _, err := rig.pool.Exec(context.Background(), `UPDATE havel_action_proposal SET execution_lease_until = '2000-01-01T00:00:00Z' WHERE id = $1`, pid); err != nil {
			t.Fatal(err)
		}
		rec := recoveryPost(t, mux, pid, `{}`)
		body := recoveryJSON(t, rec)
		if rec.Code != http.StatusOK || body["ok"] != true || body["status"] != "confirmed" {
			t.Fatalf("expired lease: status %d body %s; want 200 confirmed", rec.Code, rec.Body.String())
		}
		if n := recoveryStayCount(t, rig.pool, "2027-03-15"); n != 1 {
			t.Fatalf("stays=%d after reclaim; want 1", n)
		}
	})
}
