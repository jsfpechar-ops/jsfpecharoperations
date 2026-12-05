package doorcodes

import (
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/statemachine"
)

func TestRevokeTargetStateMatchesStateMachine(t *testing.T) {
	cases := []struct {
		from string
		want string
	}{
		{StateIssued, StateRevokePending},
		{StatePending, StateRevoked},
		{StateRetrying, StateRevoked},
		{StateExpired, ""},
		{StateFailed, ""},
		{StateRevoked, ""},
		{StateRevokePending, ""},
	}
	for _, tc := range cases {
		got := RevokeTargetState(tc.from)
		if got != tc.want {
			t.Errorf("RevokeTargetState(%q) = %q, want %q", tc.from, got, tc.want)
			continue
		}
		if got == "" {
			continue
		}
		if !allowedMove(tc.from, got) {
			t.Errorf("local transitions table rejects %q -> %q", tc.from, got)
		}
		if !statemachine.Allowed("door_code.state", tc.from, got) {
			t.Errorf("statemachine.Allowed(door_code.state, %q, %q) = false", tc.from, got)
		}
	}
}
