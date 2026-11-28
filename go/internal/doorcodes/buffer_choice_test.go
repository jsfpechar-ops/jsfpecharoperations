package doorcodes

import (
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ttlock"
)

func TestIssueUsesPerPropertyBufferHours(t *testing.T) {
	f := newFixture(t)
	// Apartment default is door_code_buffer_hours = 1; switch this property to exact times (0).
	f.exec("UPDATE apartment SET door_code_buffer_hours = 0 WHERE id = $1", f.apt)
	if ok, err := f.svc.Issue(f.ctx, f.dc, false); err != nil || !ok {
		t.Fatalf("Issue: ok=%v err=%v", ok, err)
	}
	wantStart, wantEnd, err := ttlock.StayWindow("2026-11-15", "2026-11-18", 14, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	d := f.row(f.dc)
	if derefOr(d.ValidFrom, "") != msToISO(wantStart) || derefOr(d.ValidTo, "") != msToISO(wantEnd) {
		t.Fatalf("exact window got %s..%s, want %s..%s", derefOr(d.ValidFrom, ""), derefOr(d.ValidTo, ""), msToISO(wantStart), msToISO(wantEnd))
	}
}

func TestMoveReplacesUpcomingCodeWhenBufferChanges(t *testing.T) {
	e := newLcEnv(t)
	e.issued()
	e.exec("UPDATE door_code SET next_attempt_at = NULL WHERE id = $1", e.dc)
	e.lk.creates = 0
	e.lk.create = func(string) (string, string, error) { return "777888", "code-exact", nil }
	// Five days before stay, host switches from 1h buffer to exact check-in/check-out (0).
	e.exec("UPDATE apartment SET door_code_buffer_hours = 0 WHERE id = $1", e.apt)
	e.clk.t = time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)
	e.moveTick()

	wantStart, wantEnd, err := ttlock.StayWindow("2026-11-15", "2026-11-18", 14, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	d := e.row(e.dc)
	if d.State != StateIssued || derefOr(d.ProviderCodeID, "") != "code-exact" {
		t.Fatalf("after buffer change: state=%s code=%q", d.State, derefOr(d.ProviderCodeID, ""))
	}
	if derefOr(d.ValidFrom, "") != msToISO(wantStart) || derefOr(d.ValidTo, "") != msToISO(wantEnd) {
		t.Fatalf("moved window got %s..%s, want %s..%s", derefOr(d.ValidFrom, ""), derefOr(d.ValidTo, ""), msToISO(wantStart), msToISO(wantEnd))
	}
}

func TestReviveRespectsZeroBufferWindow(t *testing.T) {
	f := newFixture(t)
	f.exec("UPDATE apartment SET door_code_buffer_hours = 0 WHERE id = $1", f.apt)
	f.exec("UPDATE door_code SET state = $1, provider_code_id = NULL WHERE id = $2", StateExpired, f.dc)
	// Checkout is 2026-11-18 10:00 CET (09:00 UTC). At 09:30 UTC (10:30 CET), a 1h buffer would
	// still be active until 11:00 CET, but with buffer=0 the stay window already ended.
	f.clk.t = time.Date(2026, 11, 18, 9, 30, 0, 0, time.UTC)
	r, _, _ := recReconciler(f, &recFakeLifecycle{})
	n, err := r.reviveUnissuedExpired(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("revived %d rows after exact checkout time, want 0", n)
	}
}
