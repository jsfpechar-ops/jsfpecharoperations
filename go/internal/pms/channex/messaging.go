package channex

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"strconv"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

const maxListPages = 50

type relRef struct {
	Data *struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	} `json:"data"`
}

type channexRelationships struct {
	Property relRef `json:"property"`
	Booking  relRef `json:"booking"`
	Channel  relRef `json:"channel"`
}

func parseRels(raw json.RawMessage) channexRelationships {
	var r channexRelationships
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &r)
	}
	return r
}

func decodeThread(r resource) (pms.MessageThread, error) {
	var attr struct {
		PropertyID            string `json:"property_id"`
		BookingID             string `json:"booking_id"`
		OTAName               string `json:"ota_name"`
		Provider              string `json:"provider"`
		Title                 string `json:"title"`
		IsClosed              bool   `json:"is_closed"`
		LastMessageReceivedAt string `json:"last_message_received_at"`
	}
	if len(r.Attributes) > 0 {
		if err := json.Unmarshal(r.Attributes, &attr); err != nil {
			return pms.MessageThread{}, err
		}
	}
	rels := parseRels(r.Relationships)
	propID := attr.PropertyID
	if propID == "" && rels.Property.Data != nil {
		propID = rels.Property.Data.ID
	}
	bookingID := attr.BookingID
	if bookingID == "" && rels.Booking.Data != nil {
		bookingID = rels.Booking.Data.ID
	}
	ota := attr.Provider
	if ota == "" {
		ota = attr.OTAName
	}
	return pms.MessageThread{
		ID:                    r.ID,
		PropertyID:            propID,
		BookingID:             bookingID,
		OTAName:               ota,
		Title:                 attr.Title,
		IsClosed:              attr.IsClosed,
		LastMessageReceivedAt: attr.LastMessageReceivedAt,
	}, nil
}

func decodeReview(r resource) (pms.Review, error) {
	var attr struct {
		PropertyID   string  `json:"property_id"`
		BookingID    string  `json:"booking_id"`
		OTAName      string  `json:"ota_name"`
		OTA          string  `json:"ota"`
		Score        int     `json:"score"`
		OverallScore float64 `json:"overall_score"`
		ReviewerName string  `json:"reviewer_name"`
		GuestName    string  `json:"guest_name"`
		Comment      string  `json:"comment"`
		Content      string  `json:"content"`
		Reply        string  `json:"reply"`
		IsReplied    bool    `json:"is_replied"`
		ReceivedAt   string  `json:"received_at"`
	}
	if len(r.Attributes) > 0 {
		if err := json.Unmarshal(r.Attributes, &attr); err != nil {
			return pms.Review{}, err
		}
	}
	rels := parseRels(r.Relationships)
	propID := attr.PropertyID
	if propID == "" && rels.Property.Data != nil {
		propID = rels.Property.Data.ID
	}
	bookingID := attr.BookingID
	if bookingID == "" && rels.Booking.Data != nil {
		bookingID = rels.Booking.Data.ID
	}
	ota := firstNonEmpty(attr.OTA, attr.OTAName)
	content := firstNonEmpty(attr.Content, attr.Comment)
	reviewer := firstNonEmpty(attr.ReviewerName, attr.GuestName)
	overall := attr.OverallScore
	scoreInt := attr.Score
	if overall == 0 && scoreInt > 0 {
		overall = float64(scoreInt)
	}
	if scoreInt == 0 && overall > 0 {
		scoreInt = int(math.Round(overall))
	}
	return pms.Review{
		ID:           r.ID,
		PropertyID:   propID,
		BookingID:    bookingID,
		OTAName:      ota,
		Score:        scoreInt,
		OverallScore: overall,
		ReviewerName: reviewer,
		Comment:      content,
		Reply:        attr.Reply,
		IsReplied:    attr.IsReplied,
		ReceivedAt:   attr.ReceivedAt,
	}, nil
}

func (c *Client) ListMessageThreads(ctx context.Context, propertyID string) ([]pms.MessageThread, error) {
	var all []pms.MessageThread
	for page := 1; page <= maxListPages; page++ {
		var env listEnvelope
		q := url.Values{
			"filter[property_id]": {propertyID},
			"pagination[page]":    {strconv.Itoa(page)},
			"pagination[limit]":   {"100"},
		}
		if err := c.do(ctx, http.MethodGet, "/api/v1/message_threads", q, nil, &env); err != nil {
			return nil, err
		}
		for _, r := range env.Data {
			t, err := decodeThread(r)
			if err != nil {
				return nil, err
			}
			all = append(all, t)
		}
		if len(env.Data) == 0 || (env.Meta.Total > 0 && len(all) >= env.Meta.Total) || (env.Meta.Total == 0 && len(env.Data) < 100) {
			break
		}
	}
	return all, nil
}

func (c *Client) GetMessageThread(ctx context.Context, threadID string) (pms.MessageThread, error) {
	var env envelope
	if err := c.do(ctx, http.MethodGet, "/api/v1/message_threads/"+url.PathEscape(threadID), nil, nil, &env); err != nil {
		return pms.MessageThread{}, err
	}
	return decodeThread(env.Data)
}

func (c *Client) ListThreadMessages(ctx context.Context, threadID string) ([]pms.Message, error) {
	var all []pms.Message
	path := "/api/v1/message_threads/" + url.PathEscape(threadID) + "/messages"
	for page := 1; page <= maxListPages; page++ {
		var env listEnvelope
		q := url.Values{
			"pagination[page]":  {strconv.Itoa(page)},
			"pagination[limit]": {"100"},
		}
		if err := c.do(ctx, http.MethodGet, path, q, nil, &env); err != nil {
			return nil, err
		}
		batch, err := decodeAll(env.Data, func(m *pms.Message, id string) {
			m.ID = id
			m.ThreadID = threadID
		})
		if err != nil {
			return nil, err
		}
		all = append(all, batch...)
		if len(batch) == 0 {
			break
		}
		effLimit := env.Meta.Limit
		if effLimit <= 0 {
			effLimit = 100
		}
		if env.Meta.Total > 0 {
			if len(all) >= env.Meta.Total {
				break
			}
		} else if len(batch) < effLimit {
			break
		}
	}
	return all, nil
}

// SendThreadMessageWithID sends one message with zero retries and returns the
// provider's message ID so the caller can persist and reconcile it durably.
func (c *Client) SendThreadMessageWithID(ctx context.Context, threadID, body string) (string, error) {
	path := "/api/v1/message_threads/" + url.PathEscape(threadID) + "/messages"
	var env envelope
	if err := c.doNoRetry(ctx, http.MethodPost, path, nil, map[string]any{"message": map[string]any{"message": body}}, &env); err != nil {
		return "", err
	}
	return env.Data.ID, nil
}

// SendThreadMessage uses doNoRetry so a transport failure after Channex accepts
// the message never publishes duplicate OTA guest messages.
func (c *Client) SendThreadMessage(ctx context.Context, threadID, body string) error {
	_, err := c.SendThreadMessageWithID(ctx, threadID, body)
	return err
}

// SendBookingMessageWithID sends a booking-level OTA message with zero retries
// and returns Channex's message ID so callers can reconcile delivery durably.
func (c *Client) SendBookingMessageWithID(ctx context.Context, bookingID, body string) (string, error) {
	path := "/api/v1/bookings/" + url.PathEscape(bookingID) + "/messages"
	var env envelope
	if err := c.doNoRetry(ctx, http.MethodPost, path, nil, map[string]any{"message": map[string]any{"message": body}}, &env); err != nil {
		return "", err
	}
	return env.Data.ID, nil
}

// SendBookingMessage uses doNoRetry to avoid duplicate OTA guest messages.
func (c *Client) SendBookingMessage(ctx context.Context, bookingID, body string) error {
	_, err := c.SendBookingMessageWithID(ctx, bookingID, body)
	return err
}

func (c *Client) ListReviews(ctx context.Context, propertyID string) ([]pms.Review, error) {
	var all []pms.Review
	for page := 1; page <= maxListPages; page++ {
		var env listEnvelope
		q := url.Values{
			"filter[property_id]": {propertyID},
			"pagination[page]":    {strconv.Itoa(page)},
			"pagination[limit]":   {"100"},
		}
		if err := c.do(ctx, http.MethodGet, "/api/v1/reviews", q, nil, &env); err != nil {
			return nil, err
		}
		for _, r := range env.Data {
			rv, err := decodeReview(r)
			if err != nil {
				return nil, err
			}
			all = append(all, rv)
		}
		if len(env.Data) == 0 || (env.Meta.Total > 0 && len(all) >= env.Meta.Total) || (env.Meta.Total == 0 && len(env.Data) < 100) {
			break
		}
	}
	return all, nil
}

// ReplyReview uses doNoRetry so ambiguous transport errors never double-post review replies.
func (c *Client) ReplyReview(ctx context.Context, reviewID, body string) error {
	path := "/api/v1/reviews/" + url.PathEscape(reviewID) + "/reply"
	return c.doNoRetry(ctx, http.MethodPost, path, nil, map[string]any{"reply": map[string]any{"reply": body}}, nil)
}
