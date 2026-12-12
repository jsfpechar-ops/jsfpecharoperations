package doorcodes

import (
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ttlock"
)

func TestIssueUsesPerPropertyBufferHours(t *testing.T) {
	f := newFixture(t)
	// Apartment default is door_code_early_hours = door_code_late_hours = 1; switch this property to exact times (0).
	f.exec("UPDATE apartment SET door_code_early_hours = 0, door_code_late_hours = 0 WHERE id = $1", f.apt)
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

func TestIssueUsesAsymmetricEarlyLateHours(t *testing.T) {
	f := newFixture(t)
	f.exec("UPDATE apartment SET door_code_early_hours = 3, door_code_late_hours = 0 WHERE id = $1", f.apt)
	if ok, err := f.svc.Issue(f.ctx, f.dc, false); err != nil || !ok {
		t.Fatalf("Issue: ok=%v err=%v", ok, err)
	}
	wantStart, wantEnd, err := ttlock.StayWindowAsymmetric("2026-11-15", "2026-11-18", 14, 10, 3, 0)
	if err != nil {
		t.Fatal(err)
	}
	d := f.row(f.dc)
	if derefOr(d.ValidFrom, "") != msToISO(wantStart) || derefOr(d.ValidTo, "") != msToISO(wantEnd) {
		t.Fatalf("asymmetric window got %s..%s, want %s..%s", derefOr(d.ValidFrom, ""), derefOr(d.ValidTo, ""), msToISO(wantStart), msToISO(wantEnd))
	}
}

func TestMoveReplacesUpcomingCodeWhenBufferChanges(t *testing.T) {
	e := newLcEnv(t)
	e.issued()
	e.exec("UPDATE door_code SET next_attempt_at = NULL WHERE id = $1", e.dc)
	e.lk.creates = 0
	e.lk.create = func(string) (string, string, error) { return "777888", "code-exact", nil }
	// Five days before stay, host switches from 1h margins to exact check-in/check-out (0).
	e.exec("UPDATE apartment SET door_code_early_hours = 0, door_code_late_hours = 0 WHERE id = $1", e.apt)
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

func TestMoveReplacesUpcomingCodeWhenEarlyOrLateHoursChange(t *testing.T) {
	cases := []struct {
		name        string
		set         string
		early, late int
	}{
		{name: "early", set: "door_code_early_hours = 3", early: 3, late: 1},
		{name: "late", set: "door_code_late_hours = 0", early: 1, late: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newLcEnv(t)
			e.issued()
			e.exec("UPDATE door_code SET next_attempt_at = NULL WHERE id = $1", e.dc)
			e.lk.creates = 0
			newCode := "code-" + tc.name
			e.lk.create = func(string) (string, string, error) { return "777888", newCode, nil }
			e.exec("UPDATE apartment SET "+tc.set+" WHERE id = $1", e.apt)
			e.clk.t = time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)
			e.moveTick()

			wantStart, wantEnd, err := ttlock.StayWindowAsymmetric("2026-11-15", "2026-11-18", 14, 10, tc.early, tc.late)
			if err != nil {
				t.Fatal(err)
			}
			d := e.row(e.dc)
			if d.State != StateIssued || derefOr(d.ProviderCodeID, "") != newCode {
				t.Fatalf("after %s change: state=%s code=%q", tc.name, d.State, derefOr(d.ProviderCodeID, ""))
			}
			if derefOr(d.ValidFrom, "") != msToISO(wantStart) || derefOr(d.ValidTo, "") != msToISO(wantEnd) {
				t.Fatalf("moved window got %s..%s, want %s..%s", derefOr(d.ValidFrom, ""), derefOr(d.ValidTo, ""), msToISO(wantStart), msToISO(wantEnd))
			}
		})
	}
}

func TestReviveRespectsZeroBufferWindow(t *testing.T) {
	f := newFixture(t)
	f.exec("UPDATE apartment SET door_code_early_hours = 0, door_code_late_hours = 0 WHERE id = $1", f.apt)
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

func TestReviveRespectsZeroLateHoursWithEarlyThree(t *testing.T) {
	f := newFixture(t)
	f.exec("UPDATE apartment SET door_code_early_hours = 3, door_code_late_hours = 0 WHERE id = $1", f.apt)
	f.exec("UPDATE door_code SET state = $1, provider_code_id = NULL WHERE id = $2", StateExpired, f.dc)
	// Checkout is 2026-11-18 10:00 CET (09:00 UTC). Early margin does not extend the stay end,
	// so at 09:30 UTC (10:30 CET) with late=0 the window has already ended and nothing is revived.
	f.clk.t = time.Date(2026, 11, 18, 9, 30, 0, 0, time.UTC)
	r, _, _ := recReconciler(f, &recFakeLifecycle{})
	n, err := r.reviveUnissuedExpired(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("revived %d rows after late=0 checkout time, want 0", n)
	}
}
