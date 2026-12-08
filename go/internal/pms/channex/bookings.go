package channex

import (
	"context"
	"net/http"
	"net/url"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

// GetBookingRevision is the only supported read path. Do not use GET /api/v1/bookings for sync.
func (c *Client) GetBookingRevision(ctx context.Context, id string) (pms.BookingRevision, error) {
	var env envelope
	if err := c.do(ctx, http.MethodGet, "/api/v1/booking_revisions/"+url.PathEscape(id), nil, nil, &env); err != nil {
		return pms.BookingRevision{}, err
	}
	return decodeOne(env.Data, func(b *pms.BookingRevision, id string) { b.ID = id })
}

// ListBookingsSince is for manual outage recovery only (pms.RecoverBookingsSince),
// never for scheduled sync. since is an RFC3339 timestamp.
func (c *Client) ListBookingsSince(ctx context.Context, since string) ([]pms.BookingRevision, error) {
	var env listEnvelope
	q := url.Values{"filter[inserted_at][gte]": {since}}
	if err := c.do(ctx, http.MethodGet, "/api/v1/bookings", q, nil, &env); err != nil {
		return nil, err
	}
	return decodeAll(env.Data, func(b *pms.BookingRevision, id string) {
		b.ID = id
		if b.BookingID == "" {
			b.BookingID = id
		}
	})
}

func (c *Client) ListBookingRevisionsFeed(ctx context.Context, propertyID string) ([]pms.BookingRevision, error) {
	var env listEnvelope
	q := url.Values{"filter[property_id]": {propertyID}}
	if err := c.do(ctx, http.MethodGet, "/api/v1/booking_revisions/feed", q, nil, &env); err != nil {
		return nil, err
	}
	return decodeAll(env.Data, func(b *pms.BookingRevision, id string) { b.ID = id })
}

// AckBookingRevision masks guest contact fields (mail, phone, country, address, notes) as "***" on Channex.
// Read and persist customer data before calling it.
func (c *Client) AckBookingRevision(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/api/v1/booking_revisions/"+url.PathEscape(id)+"/ack", nil, nil, nil)
}
