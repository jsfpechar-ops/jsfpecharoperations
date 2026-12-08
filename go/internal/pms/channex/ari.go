package channex

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

type availabilityRow struct {
	pms.AvailabilityUpdate
	Date string `json:"date"`
}

type restrictionRow struct {
	pms.RestrictionUpdate
	Date string `json:"date"`
}

func (c *Client) PushAvailability(ctx context.Context, updates []pms.AvailabilityUpdate) error {
	if len(updates) == 0 {
		return nil
	}
	return c.do(ctx, http.MethodPost, "/api/v1/availability", nil, map[string]any{"values": updates}, nil)
}

func (c *Client) PushRestrictions(ctx context.Context, updates []pms.RestrictionUpdate) error {
	if len(updates) == 0 {
		return nil
	}
	return c.do(ctx, http.MethodPost, "/api/v1/restrictions", nil, map[string]any{"values": updates}, nil)
}

func (c *Client) GetAvailability(ctx context.Context, propertyID, dateFrom, dateTo string) ([]pms.AvailabilityUpdate, error) {
	var env listEnvelope
	if err := c.do(ctx, http.MethodGet, "/api/v1/availability", rangeQuery(propertyID, dateFrom, dateTo), nil, &env); err != nil {
		return nil, err
	}
	rows, err := decodeAll(env.Data, func(r *availabilityRow, _ string) {})
	if err != nil {
		return nil, err
	}
	out := make([]pms.AvailabilityUpdate, 0, len(rows))
	for _, r := range rows {
		r.DateFrom, r.DateTo = r.Date, r.Date
		out = append(out, r.AvailabilityUpdate)
	}
	return out, nil
}

// GetRestrictions requires at least one field: Channex returns 400 without filter[restrictions].
func (c *Client) GetRestrictions(ctx context.Context, propertyID, dateFrom, dateTo string, fields []string) ([]pms.RestrictionUpdate, error) {
	if len(fields) == 0 {
		return nil, errors.New("channex: GET restrictions requires a filter[restrictions] field list")
	}
	q := rangeQuery(propertyID, dateFrom, dateTo)
	q.Set("filter[restrictions]", strings.Join(fields, ","))
	var env listEnvelope
	if err := c.do(ctx, http.MethodGet, "/api/v1/restrictions", q, nil, &env); err != nil {
		return nil, err
	}
	rows, err := decodeAll(env.Data, func(r *restrictionRow, _ string) {})
	if err != nil {
		return nil, err
	}
	out := make([]pms.RestrictionUpdate, 0, len(rows))
	for _, r := range rows {
		r.DateFrom, r.DateTo = r.Date, r.Date
		out = append(out, r.RestrictionUpdate)
	}
	return out, nil
}

func rangeQuery(propertyID, dateFrom, dateTo string) url.Values {
	return url.Values{
		"filter[property_id]": {propertyID},
		"filter[date][gte]":   {dateFrom},
		"filter[date][lte]":   {dateTo},
	}
}
