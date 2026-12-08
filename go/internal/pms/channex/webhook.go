package channex

import (
	"bytes"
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

// ParseWebhookEvent parses both object-payload events (booking, message, review)
// and array-payload events (Channex's documented ARI webhook sends payload: [...]).
func ParseWebhookEvent(body []byte) (pms.WebhookEvent, error) {
	var raw struct {
		Event      string          `json:"event"`
		UserID     string          `json:"user_id"`
		PropertyID string          `json:"property_id"`
		Payload    json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return pms.WebhookEvent{}, errors.New("channex: malformed webhook body")
	}
	if !knownWebhookEvents[raw.Event] {
		return pms.WebhookEvent{}, errors.New("channex: unsupported webhook event")
	}
	ev := pms.WebhookEvent{
		Event:      raw.Event,
		UserID:     raw.UserID,
		PropertyID: raw.PropertyID,
	}
	trimmed := bytes.TrimSpace(raw.Payload)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var p struct {
			ID              string `json:"id"`
			PropertyID      string `json:"property_id"`
			BookingID       string `json:"booking_id"`
			MessageThreadID string `json:"message_thread_id"`
			RevisionID      string `json:"revision_id"`
		}
		if err := json.Unmarshal(trimmed, &p); err != nil {
			return pms.WebhookEvent{}, errors.New("channex: malformed webhook payload")
		}
		if ev.PropertyID == "" {
			ev.PropertyID = p.PropertyID
		}
		ev.ObjectID = firstNonEmpty(p.RevisionID, p.ID, p.BookingID, p.MessageThreadID)
		ev.BookingID = p.BookingID
		ev.MessageThreadID = p.MessageThreadID
	} else if len(trimmed) > 0 && trimmed[0] == '[' {
		// Array payloads (e.g. ARI updates) are valid JSON arrays; ensure valid JSON.
		var items []json.RawMessage
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return pms.WebhookEvent{}, errors.New("channex: malformed webhook array payload")
		}
	}
	return ev, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
