package channex

import (
	"context"
	"net/http"
	"net/url"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

func (c *Client) ListMessageThreads(ctx context.Context, propertyID string) ([]pms.MessageThread, error) {
	var env listEnvelope
	q := url.Values{"filter[property_id]": {propertyID}}
	if err := c.do(ctx, http.MethodGet, "/api/v1/message_threads", q, nil, &env); err != nil {
		return nil, err
	}
	return decodeAll(env.Data, func(t *pms.MessageThread, id string) { t.ID = id })
}

func (c *Client) GetMessageThread(ctx context.Context, threadID string) (pms.MessageThread, error) {
	var env envelope
	if err := c.do(ctx, http.MethodGet, "/api/v1/message_threads/"+url.PathEscape(threadID), nil, nil, &env); err != nil {
		return pms.MessageThread{}, err
	}
	return decodeOne(env.Data, func(t *pms.MessageThread, id string) { t.ID = id })
}

func (c *Client) ListThreadMessages(ctx context.Context, threadID string) ([]pms.Message, error) {
	var env listEnvelope
	path := "/api/v1/message_threads/" + url.PathEscape(threadID) + "/messages"
	if err := c.do(ctx, http.MethodGet, path, nil, nil, &env); err != nil {
		return nil, err
	}
	return decodeAll(env.Data, func(m *pms.Message, id string) {
		m.ID = id
		m.ThreadID = threadID
	})
}

func (c *Client) SendThreadMessage(ctx context.Context, threadID, body string) error {
	path := "/api/v1/message_threads/" + url.PathEscape(threadID) + "/messages"
	return c.do(ctx, http.MethodPost, path, nil, map[string]any{"message": map[string]any{"message": body}}, nil)
}

// SendBookingMessage is unverified against staging; confirm the route before enabling it.
func (c *Client) SendBookingMessage(ctx context.Context, bookingID, body string) error {
	path := "/api/v1/bookings/" + url.PathEscape(bookingID) + "/messages"
	return c.do(ctx, http.MethodPost, path, nil, map[string]any{"message": map[string]any{"message": body}}, nil)
}

func (c *Client) ListReviews(ctx context.Context, propertyID string) ([]pms.Review, error) {
	var env listEnvelope
	q := url.Values{"filter[property_id]": {propertyID}}
	if err := c.do(ctx, http.MethodGet, "/api/v1/reviews", q, nil, &env); err != nil {
		return nil, err
	}
	return decodeAll(env.Data, func(r *pms.Review, id string) { r.ID = id })
}

// ReplyReview is unverified against staging; confirm the reply route before enabling it.
func (c *Client) ReplyReview(ctx context.Context, reviewID, body string) error {
	path := "/api/v1/reviews/" + url.PathEscape(reviewID) + "/reply"
	return c.do(ctx, http.MethodPost, path, nil, map[string]any{"reply": map[string]any{"message": body}}, nil)
}
