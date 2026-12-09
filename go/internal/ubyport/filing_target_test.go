package ubyport

import (
	"context"
	"errors"
	"testing"
)

type fakeSender struct {
	result SubmitResult
	err    error
	calls  int
}

func (f *fakeSender) Submit(_ context.Context, _ map[string]*string, _ []map[string]any) (SubmitResult, error) {
	f.calls++
	return f.result, f.err
}

func TestUbyPortDestinationIdentity(t *testing.T) {
	var dest FilingDestination = UbyPortDestination{}
	if got := dest.Name(); got != "ubyport" {
		t.Errorf("Name() = %q, want ubyport", got)
	}
}

func TestSupportsAutoDuplicate(t *testing.T) {
	cases := map[string]bool{
		"150":         true,
		"0150":        true,
		"ERR_CZE_150": true,
		"112":         false,
		"1":           false,
		"":            false,
	}
	for code, want := range cases {
		if got := (UbyPortDestination{}).SupportsAutoDuplicate(code); got != want {
			t.Errorf("SupportsAutoDuplicate(%q) = %v, want %v", code, got, want)
		}
	}
}

func TestUbyPortDestinationSubmitStay(t *testing.T) {
	cases := []struct {
		name         string
		result       SubmitResult
		err          error
		wantAccepted bool
		wantDup      bool
		wantErr      bool
	}{
		{
			name:         "clean submission is accepted",
			result:       SubmitResult{ReceiptPDF: "pdf"},
			wantAccepted: true,
		},
		{
			name:    "duplicate record is reported as duplicate, not accepted",
			result:  SubmitResult{RecordErrors: []string{"150: Duplicate record"}},
			wantDup: true,
		},
		{
			name:   "other record error is neither accepted nor duplicate",
			result: SubmitResult{RecordErrors: []string{"112: Invalid nationality"}},
		},
		{
			name:   "header error is not accepted",
			result: SubmitResult{HeaderErrors: "auth"},
		},
		{
			name:    "transport error propagates",
			err:     &Error{Kind: ErrTransport, Msg: "dial failed"},
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sender := &fakeSender{result: tc.result, err: tc.err}
			got, err := UbyPortDestination{Sender: sender}.SubmitStay(context.Background(), FilingRequest{})
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Accepted != tc.wantAccepted {
				t.Errorf("Accepted = %v, want %v", got.Accepted, tc.wantAccepted)
			}
			if got.Duplicate != tc.wantDup {
				t.Errorf("Duplicate = %v, want %v", got.Duplicate, tc.wantDup)
			}
			if sender.calls != 1 {
				t.Errorf("sender called %d times, want 1", sender.calls)
			}
		})
	}
}

func TestUbyPortDestinationWithoutSender(t *testing.T) {
	_, err := UbyPortDestination{}.SubmitStay(context.Background(), FilingRequest{})
	if !errors.Is(err, ErrNoSender) {
		t.Errorf("err = %v, want ErrNoSender", err)
	}
}
