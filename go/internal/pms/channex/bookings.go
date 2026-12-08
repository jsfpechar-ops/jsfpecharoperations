package channex

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

const (
	defaultFeedPageSize = 100
	maxRecoveryPages    = 100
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
// never for scheduled sync. Uses filter[updated_at][gte] so modifications and
// cancellations of older bookings during an outage are recovered too.
func (c *Client) ListBookingsSince(ctx context.Context, since string) ([]pms.BookingRevision, error) {
	var all []pms.BookingRevision
	for page := 1; page <= maxRecoveryPages; page++ {
		var env listEnvelope
		q := url.Values{
			"filter[updated_at][gte]": {since},
			"pagination[page]":        {strconv.Itoa(page)},
			"pagination[limit]":       {strconv.Itoa(defaultFeedPageSize)},
			"order[updated_at]":       {"asc"},
		}
		if err := c.do(ctx, http.MethodGet, "/api/v1/bookings", q, nil, &env); err != nil {
			return nil, err
		}
		batch, err := decodeAll(env.Data, func(b *pms.BookingRevision, id string) {
			b.ID = id
			if b.BookingID == "" {
				b.BookingID = id
			}
		})
		if err != nil {
			return nil, err
		}
		all = append(all, batch...)
		if len(batch) == 0 {
			break
		}
		limit := env.Meta.Limit
		if limit <= 0 {
			limit = defaultFeedPageSize
		}
		if env.Meta.Total > 0 {
			if len(all) >= env.Meta.Total {
				break
			}
		} else if len(batch) < limit {
			break
		}
	}
	return all, nil
}

// ListBookingRevisionsFeedPage fetches one explicit oldest-first page from the
// unacked feed, returning revisions together with Channex's meta total & limit.
func (c *Client) ListBookingRevisionsFeedPage(ctx context.Context, propertyID string, page, limit int) ([]pms.BookingRevision, int, int, error) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = defaultFeedPageSize
	}
	var env listEnvelope
	q := url.Values{
		"pagination[page]":   {strconv.Itoa(page)},
		"pagination[limit]":  {strconv.Itoa(limit)},
		"order[inserted_at]": {"asc"},
	}
	if propertyID != "" {
		q.Set("filter[property_id]", propertyID)
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/booking_revisions/feed", q, nil, &env); err != nil {
		return nil, 0, 0, err
	}
	revs, err := decodeAll(env.Data, func(b *pms.BookingRevision, id string) { b.ID = id })
	if err != nil {
		return nil, 0, 0, err
	}
	effLimit := env.Meta.Limit
	if effLimit <= 0 {
		effLimit = limit
	}
	return revs, env.Meta.Total, effLimit, nil
}

func (c *Client) ListBookingRevisionsFeed(ctx context.Context, propertyID string) ([]pms.BookingRevision, error) {
	revs, _, _, err := c.ListBookingRevisionsFeedPage(ctx, propertyID, 1, defaultFeedPageSize)
	return revs, err
}

// AckBookingRevision masks guest contact fields (mail, phone, country, address, notes) as "***" on Channex.
// Read and persist customer data before calling it.
func (c *Client) AckBookingRevision(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/api/v1/booking_revisions/"+url.PathEscape(id)+"/ack", nil, nil, nil)
}
