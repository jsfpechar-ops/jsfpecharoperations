package team

import (
	"errors"
	"testing"
	"time"
)

func vacationDate(day int) time.Time {
	return time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC)
}

func TestValidateVacationHandoff(t *testing.T) {
	now := time.Date(2026, 12, 9, 22, 0, 0, 0, time.UTC)
	valid := VacationHandoffRequest{
		OwnerUserID:    1,
		DelegateUserID: 2,
		DelegateRole:   RoleManager,
		StartDate:      vacationDate(10),
		EndDate:        vacationDate(17),
	}
	with := func(f func(*VacationHandoffRequest)) VacationHandoffRequest {
		r := valid
		f(&r)
		return r
	}

	tests := []struct {
		name string
		req  VacationHandoffRequest
		want error
	}{
		{name: "manager week is valid", req: valid},
		{
			name: "reception single day is valid",
			req: with(func(r *VacationHandoffRequest) {
				r.DelegateRole = RoleReception
				r.EndDate = vacationDate(10)
			}),
		},
		{
			name: "exactly 90 days is valid",
			req: with(func(r *VacationHandoffRequest) {
				r.EndDate = vacationDate(10).AddDate(0, 0, 90)
			}),
		},
		{
			name: "91 days exceeds the window",
			req: with(func(r *VacationHandoffRequest) {
				r.EndDate = vacationDate(10).AddDate(0, 0, 91)
			}),
			want: ErrVacationWindow,
		},
		{
			name: "end before start",
			req: with(func(r *VacationHandoffRequest) {
				r.EndDate = vacationDate(9)
			}),
			want: ErrVacationDates,
		},
		{
			name: "owner role cannot be delegated",
			req: with(func(r *VacationHandoffRequest) {
				r.DelegateRole = RoleOwner
			}),
			want: ErrVacationDelegateRole,
		},
		{
			name: "cleaner role cannot be delegated",
			req: with(func(r *VacationHandoffRequest) {
				r.DelegateRole = RoleCleaner
			}),
			want: ErrVacationDelegateRole,
		},
		{
			name: "read only role cannot be delegated",
			req: with(func(r *VacationHandoffRequest) {
				r.DelegateRole = RoleReadOnly
			}),
			want: ErrVacationDelegateRole,
		},
		{
			name: "unknown role is rejected",
			req: with(func(r *VacationHandoffRequest) {
				r.DelegateRole = "superadmin"
			}),
			want: ErrVacationDelegateRole,
		},
		{
			name: "delegate equal to owner is rejected",
			req: with(func(r *VacationHandoffRequest) {
				r.DelegateUserID = r.OwnerUserID
			}),
			want: ErrVacationDelegate,
		},
		{
			name: "empty delegate is rejected",
			req: with(func(r *VacationHandoffRequest) {
				r.DelegateUserID = 0
			}),
			want: ErrVacationDelegate,
		},
		{
			name: "handoff that already ended is rejected",
			req: with(func(r *VacationHandoffRequest) {
				r.StartDate = vacationDate(1)
				r.EndDate = vacationDate(8)
			}),
			want: ErrVacationEnded,
		},
		{
			name: "handoff ending today is still valid",
			req: with(func(r *VacationHandoffRequest) {
				r.StartDate = vacationDate(1)
				r.EndDate = vacationDate(9)
			}),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateVacationHandoff(tc.req, now)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestIsVacationActive(t *testing.T) {
	h := VacationHandoff{VacationHandoffRequest{
		OwnerUserID:    1,
		DelegateUserID: 2,
		DelegateRole:   RoleReception,
		StartDate:      vacationDate(10),
		EndDate:        vacationDate(12),
	}}

	tests := []struct {
		name string
		now  time.Time
		want bool
	}{
		{name: "day before start is inactive", now: time.Date(2026, 12, 9, 23, 59, 59, 0, time.UTC), want: false},
		{name: "first second of start day is active", now: vacationDate(10), want: true},
		{name: "middle day is active", now: time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC), want: true},
		{name: "last second of end day is active", now: time.Date(2026, 12, 12, 23, 59, 59, 0, time.UTC), want: true},
		{name: "day after end is inactive", now: vacationDate(13), want: false},
		{name: "zero now is inactive", now: time.Time{}, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsVacationActive(h, tc.now); got != tc.want {
				t.Fatalf("IsVacationActive = %v, want %v", got, tc.want)
			}
		})
	}
	if err := ValidateVacationHandoff(VacationHandoffRequest{
		OwnerUserID: 0, DelegateUserID: 2, DelegateRole: RoleManager, StartDate: vacationDate(10), EndDate: vacationDate(12),
	}, vacationDate(9)); !errors.Is(err, ErrVacationDelegate) {
		t.Fatalf("zero owner err = %v, want ErrVacationDelegate", err)
	}
	if err := ValidateVacationHandoff(VacationHandoffRequest{
		OwnerUserID: 1, DelegateUserID: 2, DelegateRole: RoleManager,
	}, vacationDate(9)); !errors.Is(err, ErrVacationDates) {
		t.Fatalf("zero dates err = %v, want ErrVacationDates", err)
	}
}
