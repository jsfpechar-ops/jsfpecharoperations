package team

import (
	"errors"
	"time"
)

const maxVacationHandoffDays = 90

var (
	ErrVacationDelegateRole = errors.New("team: vacation delegate role must be manager or reception")
	ErrVacationDelegate     = errors.New("team: vacation delegate must be a different user")
	ErrVacationDates        = errors.New("team: vacation end date is before start date")
	ErrVacationWindow       = errors.New("team: vacation handoff exceeds 90 days")
	ErrVacationEnded        = errors.New("team: vacation handoff already ended")
)

// VacationHandoffRequest is a co-host handoff. Dates are calendar days; only the UTC date part is used.
type VacationHandoffRequest struct {
	OwnerUserID    int64
	DelegateUserID int64
	DelegateRole   string
	StartDate      time.Time
	EndDate        time.Time
}

type VacationHandoff struct {
	VacationHandoffRequest
}

// ValidateVacationHandoff accepts only manager or reception delegates, so owner-level billing and delete rights never transfer.
func ValidateVacationHandoff(req VacationHandoffRequest, now time.Time) error {
	if req.OwnerUserID <= 0 || req.DelegateUserID <= 0 || req.DelegateUserID == req.OwnerUserID {
		return ErrVacationDelegate
	}
	if req.DelegateRole != RoleManager && req.DelegateRole != RoleReception {
		return ErrVacationDelegateRole
	}
	if req.StartDate.IsZero() || req.EndDate.IsZero() {
		return ErrVacationDates
	}
	start, end := vacationDay(req.StartDate), vacationDay(req.EndDate)
	if end.Before(start) {
		return ErrVacationDates
	}
	if end.Sub(start) > maxVacationHandoffDays*24*time.Hour {
		return ErrVacationWindow
	}
	if !now.IsZero() && end.Before(vacationDay(now)) {
		return ErrVacationEnded
	}
	return nil
}

// IsVacationActive reports whether now falls on a day within the handoff, inclusive of both ends.
func IsVacationActive(h VacationHandoff, now time.Time) bool {
	if h.StartDate.IsZero() || h.EndDate.IsZero() || now.IsZero() {
		return false
	}
	day := vacationDay(now)
	return !day.Before(vacationDay(h.StartDate)) && !day.After(vacationDay(h.EndDate))
}

func vacationDay(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
