package inbox

import "testing"

func TestShadowGraduationEligible(t *testing.T) {
	cases := []struct {
		name      string
		autopilot bool
		approvals int
		want      bool
	}{
		{"no approvals in suggest", false, 0, false},
		{"four approvals stay hidden", false, 4, false},
		{"five approvals show card", false, 5, true},
		{"many approvals show card", false, 40, true},
		{"already autopilot hides card", true, 12, false},
		{"autopilot with no approvals hides card", true, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shadowGraduationEligible(tc.autopilot, tc.approvals); got != tc.want {
				t.Fatalf("shadowGraduationEligible(%v, %d) = %v, want %v", tc.autopilot, tc.approvals, got, tc.want)
			}
		})
	}
}
