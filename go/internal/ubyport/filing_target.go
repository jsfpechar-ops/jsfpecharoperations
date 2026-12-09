package ubyport

import (
	"context"
	"errors"
)

// FilingDestination is the submission-transport seam between filing callers and
// a statutory destination (distinct from actions.FilingTarget, which evaluates
// pre-filing readiness and statutory deadlines). UbyPort is the primary
// implementation; a Czech eTurista destination implements the same methods and
// needs no change in callers.
type FilingDestination interface {
	Name() string
	SubmitStay(ctx context.Context, req FilingRequest) (FilingResult, error)
	SupportsAutoDuplicate(code string) bool
}

// FilingRequest is one stay's submission payload, as built by the filing path.
type FilingRequest struct {
	Header map[string]*string
	Guests []map[string]any
}

// FilingResult reports what the destination answered for one stay.
type FilingResult struct {
	Accepted     bool
	Duplicate    bool
	RecordErrors []string
}

// ErrNoSender is returned by UbyPortDestination when it has no transport to submit through.
var ErrNoSender = errors.New("ubyport: filing destination has no sender")

// UbyPortDestination adapts Sender to FilingDestination for UbyPort.
type UbyPortDestination struct {
	Sender Sender
}

func (UbyPortDestination) Name() string { return "ubyport" }

func (t UbyPortDestination) SubmitStay(ctx context.Context, req FilingRequest) (FilingResult, error) {
	if t.Sender == nil {
		return FilingResult{}, ErrNoSender
	}
	sent, err := t.Sender.Submit(ctx, req.Header, req.Guests)
	if err != nil {
		return FilingResult{}, err
	}
	res := FilingResult{RecordErrors: sent.RecordErrors}
	for _, text := range sent.RecordErrors {
		if IsDuplicate(text) {
			res.Duplicate = true
		}
	}
	res.Accepted = len(sent.RecordErrors) == 0 && sent.HeaderErrors == ""
	return res, nil
}

func (UbyPortDestination) SupportsAutoDuplicate(code string) bool {
	return IsDuplicateCode(code, nil)
}
