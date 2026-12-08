package pms

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"
)

const (
	webhookMaxBody         = 1 << 20
	ChannexSignatureHeader = "x-hmac-signature-256"
	ChannexTimestampHeader = "x-hmac-timestamp"
)

// WebhookHandler serves POST /webhooks/channex. Verify and Parse are injected
// (channex.VerifyChannexHMAC and channex.ParseWebhookEvent) because the
// channex package imports pms, so pms cannot import it back.
type WebhookHandler struct {
	Secret          string
	OwnUserID       string
	SignatureHeader string
	TimestampHeader string
	Enabled         func() bool
	Now             func() time.Time
	Verify          func(secret, timestamp, sig string, body []byte, now time.Time) bool
	Parse           func(body []byte) (WebhookEvent, error)
	Enqueue         func(ctx context.Context, ev WebhookEvent) error
}

func (h *WebhookHandler) now() time.Time {
	if h.Now == nil {
		return time.Now()
	}
	return h.Now()
}

func (h *WebhookHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.Enabled == nil || !h.Enabled() {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, webhookMaxBody))
	if err != nil {
		status := http.StatusBadRequest
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		http.Error(w, http.StatusText(status), status)
		return
	}
	if !h.Verify(h.Secret, r.Header.Get(h.TimestampHeader), r.Header.Get(h.SignatureHeader), body, h.now()) {
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	}
	ev, err := h.Parse(body)
	if err != nil {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}
	if ev.Event == "ari" && ev.UserID != "" && ev.UserID == h.OwnUserID {
		w.WriteHeader(http.StatusOK)
		return
	}
	if err := h.Enqueue(r.Context(), ev); err != nil {
		slog.Error("channex webhook enqueue failed", "event", ev.Event, "property_id", ev.PropertyID)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	slog.Info("channex webhook accepted", "event", ev.Event, "property_id", ev.PropertyID, "object_id", ev.ObjectID)
	w.WriteHeader(http.StatusOK)
}
