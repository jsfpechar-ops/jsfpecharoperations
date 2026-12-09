package reviews

import "time"

const (
	AutopilotAutoPublish = "auto_publish"
	AutopilotEscalate    = "escalate"
	AutopilotSuggest     = "suggest"
)

const (
	autopilotMinDelayMinutes = 120
	autopilotDelayWindow     = 241
)

// ReviewDecision is the Review Autopilot verdict for one review.
type ReviewDecision struct {
	Action string
}

// EvaluateReviewAutopilot decides what to do with a review. A scale of 5 or less is read as a
// 5-star review (Airbnb); anything larger as a 10-point review (Booking.com).
// Low reviews always escalate, even with auto-publish off, so host remediation is never skipped.
func EvaluateReviewAutopilot(rating float64, scale int, autoEnabled bool) ReviewDecision {
	if scale <= 5 {
		switch {
		case rating < 4.0:
			return ReviewDecision{Action: AutopilotEscalate}
		case autoEnabled && rating >= 5.0:
			return ReviewDecision{Action: AutopilotAutoPublish}
		}
		return ReviewDecision{Action: AutopilotSuggest}
	}
	switch {
	case rating < 8.0:
		return ReviewDecision{Action: AutopilotEscalate}
	case autoEnabled && rating >= 9.0:
		return ReviewDecision{Action: AutopilotAutoPublish}
	}
	return ReviewDecision{Action: AutopilotSuggest}
}

// AutopublishDelay returns a deterministic 2h to 6h hold for an auto-published reply, derived
// from the review ID so the same review always gets the same window.
func AutopublishDelay(reviewID int64) time.Duration {
	slot := ((reviewID % autopilotDelayWindow) + autopilotDelayWindow) % autopilotDelayWindow
	return time.Duration(autopilotMinDelayMinutes+slot) * time.Minute
}
