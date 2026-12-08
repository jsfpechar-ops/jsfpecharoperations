package channex

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

const signaturePrefix = "sha256="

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

// VerifyWebhookSignature accepts a raw hex HMAC-SHA256 or a "sha256=<hex>" header and compares in constant time.
func VerifyWebhookSignature(secret, headerSig string, body []byte) bool {
	if secret == "" || headerSig == "" {
		return false
	}
	sig := strings.TrimPrefix(strings.TrimSpace(headerSig), signaturePrefix)
	got, err := hex.DecodeString(sig)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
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
