package channex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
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

type ariPushResponse struct {
	Meta struct {
		Message  string `json:"message"`
		Warnings []any  `json:"warnings"`
	} `json:"meta"`
}

func (c *Client) PushAvailability(ctx context.Context, updates []pms.AvailabilityUpdate) error {
	if len(updates) == 0 {
		return nil
	}
	var resp ariPushResponse
	if err := c.do(ctx, http.MethodPost, "/api/v1/availability", nil, map[string]any{"values": updates}, &resp); err != nil {
		return err
	}
	if len(resp.Meta.Warnings) > 0 {
		return fmt.Errorf("%w: channex availability returned %d warning(s)", pms.ErrUpstream, len(resp.Meta.Warnings))
	}
	return nil
}

func (c *Client) PushRestrictions(ctx context.Context, updates []pms.RestrictionUpdate) error {
	if len(updates) == 0 {
		return nil
	}
	var resp ariPushResponse
	if err := c.do(ctx, http.MethodPost, "/api/v1/restrictions", nil, map[string]any{"values": updates}, &resp); err != nil {
		return err
	}
	if len(resp.Meta.Warnings) > 0 {
		return fmt.Errorf("%w: channex restrictions returned %d warning(s)", pms.ErrUpstream, len(resp.Meta.Warnings))
	}
	return nil
}

// GetAvailability decodes Channex's live map-shaped availability response
// {"data": {"<room_type_id>": {"YYYY-MM-DD": int}}} and also accepts the
// JSON:API array shape used in synthetic fixtures.
func (c *Client) GetAvailability(ctx context.Context, propertyID, dateFrom, dateTo string) ([]pms.AvailabilityUpdate, error) {
	var raw struct {
		Data json.RawMessage `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/availability", rangeQuery(propertyID, dateFrom, dateTo), nil, &raw); err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(string(raw.Data))
	if strings.HasPrefix(trimmed, "[") {
		var rs []resource
		if err := json.Unmarshal(raw.Data, &rs); err != nil {
			return nil, fmt.Errorf("channex: decode availability list: %w", err)
		}
		rows, err := decodeAll(rs, func(r *availabilityRow, _ string) {})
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
	var byRoom map[string]map[string]int
	if err := json.Unmarshal(raw.Data, &byRoom); err != nil {
		return nil, fmt.Errorf("channex: decode availability map: %w", err)
	}
	var out []pms.AvailabilityUpdate
	roomIDs := sortedKeys(byRoom)
	for _, rtID := range roomIDs {
		dates := sortedKeys(byRoom[rtID])
		for _, d := range dates {
			out = append(out, pms.AvailabilityUpdate{
				PropertyID: propertyID, RoomTypeID: rtID,
				DateFrom: d, DateTo: d, Availability: byRoom[rtID][d],
			})
		}
	}
	return out, nil
}

// GetRestrictions requires at least one field: Channex returns 400 without filter[restrictions].
// Decodes Channex's live map-shaped response {"data": {"<rate_plan_id>": {"YYYY-MM-DD": {...}}}}
// as well as the JSON:API array shape.
func (c *Client) GetRestrictions(ctx context.Context, propertyID, dateFrom, dateTo string, fields []string) ([]pms.RestrictionUpdate, error) {
	if len(fields) == 0 {
		return nil, errors.New("channex: GET restrictions requires a filter[restrictions] field list")
	}
	q := rangeQuery(propertyID, dateFrom, dateTo)
	q.Set("filter[restrictions]", strings.Join(fields, ","))
	var raw struct {
		Data json.RawMessage `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/restrictions", q, nil, &raw); err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(string(raw.Data))
	if strings.HasPrefix(trimmed, "[") {
		var rs []resource
		if err := json.Unmarshal(raw.Data, &rs); err != nil {
			return nil, fmt.Errorf("channex: decode restrictions list: %w", err)
		}
		rows, err := decodeAll(rs, func(r *restrictionRow, _ string) {})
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
	var byPlan map[string]map[string]struct {
		Rate              json.RawMessage `json:"rate"`
		MinStayArrival    *int            `json:"min_stay_arrival"`
		MinStayThrough    *int            `json:"min_stay_through"`
		MaxStay           *int            `json:"max_stay"`
		ClosedToArrival   *bool           `json:"closed_to_arrival"`
		ClosedToDeparture *bool           `json:"closed_to_departure"`
		StopSell          *bool           `json:"stop_sell"`
	}
	if err := json.Unmarshal(raw.Data, &byPlan); err != nil {
		return nil, fmt.Errorf("channex: decode restrictions map: %w", err)
	}
	var out []pms.RestrictionUpdate
	for _, rpID := range sortedKeys(byPlan) {
		for _, d := range sortedKeys(byPlan[rpID]) {
			cell := byPlan[rpID][d]
			u := pms.RestrictionUpdate{
				PropertyID:        propertyID,
				RatePlanID:        rpID,
				DateFrom:          d,
				DateTo:            d,
				MinStayArrival:    cell.MinStayArrival,
				MinStayThrough:    cell.MinStayThrough,
				MaxStay:           cell.MaxStay,
				ClosedToArrival:   cell.ClosedToArrival,
				ClosedToDeparture: cell.ClosedToDeparture,
				StopSell:          cell.StopSell,
			}
			if rateMinor, ok := parseRateMinor(cell.Rate); ok {
				u.Rate = &rateMinor
			}
			out = append(out, u)
		}
	}
	return out, nil
}

// parseRateMinor handles both Channex's live major-unit string ("120.00" -> 12000)
// and integer minor units (12000 -> 12000).
func parseRateMinor(raw json.RawMessage) (int64, bool) {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0, false
	}
	if strings.HasPrefix(s, `"`) {
		var str string
		if err := json.Unmarshal(raw, &str); err != nil || strings.TrimSpace(str) == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(str), 64)
		if err != nil {
			return 0, false
		}
		return int64(math.Round(f * 100)), true
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func rangeQuery(propertyID, dateFrom, dateTo string) url.Values {
	return url.Values{
		"filter[property_id]": {propertyID},
		"filter[date][gte]":   {dateFrom},
		"filter[date][lte]":   {dateTo},
	}
}
