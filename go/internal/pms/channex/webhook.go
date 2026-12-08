package channex

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

// channexReplayWindow is the largest timestamp skew, in seconds, in either direction.
const channexReplayWindow = 300

var knownWebhookEvents = map[string]bool{
	"booking":                         true,
	"booking_new":                     true,
	"booking_modification":            true,
	"booking_cancellation":            true,
	"non_acked_booking":               true,
	"ari":                             true,
	"message":                         true,
	"message_thread_booking_assigned": true,
	"review":                          true,
	"updated_review":                  true,
}

// VerifyChannexHMAC checks a Channex webhook. The signed string is
// timestamp + "." + body, HMAC-SHA256 with the webhook secret, lowercase hex.
// sigHeader may hold two comma-separated signatures during zero-downtime key
// rotation, and any one of them is accepted. Timestamps outside the replay
// window are rejected.
func VerifyChannexHMAC(secret, timestampHeader, sigHeader string, body []byte, now time.Time) bool {
	if secret == "" || sigHeader == "" {
		return false
	}
	ts := strings.TrimSpace(timestampHeader)
	unix, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return false
	}
	if skew := now.Unix() - unix; skew > channexReplayWindow || skew < -channexReplayWindow {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	want := []byte(hex.EncodeToString(mac.Sum(nil)))
	for _, part := range strings.Split(sigHeader, ",") {
		if hmac.Equal([]byte(strings.TrimSpace(part)), want) {
			return true
		}
	}
	return false
}

func ParseWebhookEvent(body []byte) (pms.WebhookEvent, error) {
	var raw struct {
		Event      string `json:"event"`
		UserID     string `json:"user_id"`
		PropertyID string `json:"property_id"`
		Payload    struct {
			ID              string `json:"id"`
			PropertyID      string `json:"property_id"`
			BookingID       string `json:"booking_id"`
			MessageThreadID string `json:"message_thread_id"`
			RevisionID      string `json:"revision_id"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return pms.WebhookEvent{}, errors.New("channex: malformed webhook body")
	}
	if !knownWebhookEvents[raw.Event] {
		return pms.WebhookEvent{}, errors.New("channex: unsupported webhook event")
	}
	p := raw.Payload
	propertyID := raw.PropertyID
	if propertyID == "" {
		propertyID = p.PropertyID
	}
	return pms.WebhookEvent{
		Event:           raw.Event,
		UserID:          raw.UserID,
		ObjectID:        firstNonEmpty(p.RevisionID, p.ID, p.BookingID, p.MessageThreadID),
		PropertyID:      propertyID,
		BookingID:       p.BookingID,
		MessageThreadID: p.MessageThreadID,
	}, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
