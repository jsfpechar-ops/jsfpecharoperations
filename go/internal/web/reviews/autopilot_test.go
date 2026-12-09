package reviews

import (
	"testing"
	"time"
)

func TestEvaluateReviewAutopilot(t *testing.T) {
	tests := []struct {
		name        string
		rating      float64
		scale       int
		autoEnabled bool
		want        string
	}{
		{"five stars on five scale auto publishes", 5, 5, true, AutopilotAutoPublish},
		{"five stars with auto off only suggests", 5, 5, false, AutopilotSuggest},
		{"four point nine on five scale suggests", 4.9, 5, true, AutopilotSuggest},
		{"four point zero on five scale suggests", 4.0, 5, true, AutopilotSuggest},
		{"three point nine on five scale escalates", 3.9, 5, true, AutopilotEscalate},
		{"three point nine on five scale escalates with auto off", 3.9, 5, false, AutopilotEscalate},
		{"one star escalates", 1, 5, true, AutopilotEscalate},
		{"ten on ten scale auto publishes", 10, 10, true, AutopilotAutoPublish},
		{"nine on ten scale auto publishes", 9.0, 10, true, AutopilotAutoPublish},
		{"nine on ten scale with auto off suggests", 9.0, 10, false, AutopilotSuggest},
		{"eight point nine on ten scale suggests", 8.9, 10, true, AutopilotSuggest},
		{"eight point zero on ten scale suggests", 8.0, 10, true, AutopilotSuggest},
		{"seven point nine on ten scale escalates", 7.9, 10, true, AutopilotEscalate},
		{"seven point nine on ten scale escalates with auto off", 7.9, 10, false, AutopilotEscalate},
		{"low ten scale rating never auto publishes", 2.0, 10, true, AutopilotEscalate},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := EvaluateReviewAutopilot(tt.rating, tt.scale, tt.autoEnabled)
			if got.Action != tt.want {
				t.Fatalf("EvaluateReviewAutopilot(%v, %d, %v).Action = %q, want %q", tt.rating, tt.scale, tt.autoEnabled, got.Action, tt.want)
			}
		})
	}
}

func TestEvaluateReviewAutopilotNeverAutoPublishesLowReviews(t *testing.T) {
	for _, rating := range []float64{0, 1, 3.99} {
		if d := EvaluateReviewAutopilot(rating, 5, true); d.Action == AutopilotAutoPublish {
			t.Fatalf("rating %v on 5 scale auto-published", rating)
		}
	}
	for _, rating := range []float64{0, 5, 7.99} {
		if d := EvaluateReviewAutopilot(rating, 10, true); d.Action == AutopilotAutoPublish {
			t.Fatalf("rating %v on 10 scale auto-published", rating)
		}
	}
}

func TestAutopublishDelayWithinWindow(t *testing.T) {
	lo := 2 * time.Hour
	hi := 6 * time.Hour
	for _, id := range []int64{-1000003, -1, 0, 1, 240, 241, 242, 9999999, 1 << 40} {
		d := AutopublishDelay(id)
		if d < lo || d > hi {
			t.Fatalf("AutopublishDelay(%d) = %v, outside [%v, %v]", id, d, lo, hi)
		}
	}
}

func TestAutopublishDelayIsDeterministic(t *testing.T) {
	for _, id := range []int64{1, 42, 987654321} {
		if a, b := AutopublishDelay(id), AutopublishDelay(id); a != b {
			t.Fatalf("AutopublishDelay(%d) changed between calls: %v then %v", id, a, b)
		}
	}
	if AutopublishDelay(7) == AutopublishDelay(8) {
		t.Fatalf("adjacent review IDs share a delay window; expected spread")
	}
}
