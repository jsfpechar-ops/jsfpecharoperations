package ubyport

import (
	"context"
	"errors"
)

// FilingTarget is the seam between filing callers and a statutory destination.
// UbyPort is the primary implementation; a Czech eTurista target implements the
// same methods and needs no change in callers.
type FilingTarget interface {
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

// ErrNoSender is returned by UbyPortTarget when it has no transport to submit through.
var ErrNoSender = errors.New("ubyport: filing target has no sender")

// UbyPortTarget adapts Sender to FilingTarget for UbyPort.
type UbyPortTarget struct {
	Sender Sender
}

func (UbyPortTarget) Name() string { return "ubyport" }

func (t UbyPortTarget) SubmitStay(ctx context.Context, req FilingRequest) (FilingResult, error) {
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

func (UbyPortTarget) SupportsAutoDuplicate(code string) bool {
	return IsDuplicateCode(code, nil)
}
