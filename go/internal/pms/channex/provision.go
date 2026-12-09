package channex

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

const oneTimeTokenPath = "/api/v1/auth/one_time_token"

type oneTimeTokenEnvelope struct {
	Data struct {
		Token string `json:"token"`
	} `json:"data"`
}

// rateOption field order matches the Channex payload; Rate stays 0 because rates are set via ARI.
type rateOption struct {
	Occupancy int  `json:"occupancy"`
	IsPrimary bool `json:"is_primary"`
	Rate      int  `json:"rate"`
}

func upsertTarget(collection, id string) (string, string) {
	if id == "" {
		return http.MethodPost, collection
	}
	return http.MethodPut, collection + "/" + url.PathEscape(id)
}

func (c *Client) CreateGroup(ctx context.Context, title string) (pms.Group, error) {
	var env envelope
	body := map[string]any{"group": map[string]any{"title": title}}
	if err := c.do(ctx, http.MethodPost, "/api/v1/groups", nil, body, &env); err != nil {
		return pms.Group{}, err
	}
	return pms.Group{ID: env.Data.ID, Title: title}, nil
}

// CreateProperty posts when p.ID is empty and puts when it is set.
func (c *Client) CreateProperty(ctx context.Context, p pms.Property) (pms.Property, error) {
	method, path := upsertTarget("/api/v1/properties", p.ID)
	body := map[string]any{"property": map[string]any{
		"title": p.Title, "currency": p.Currency, "timezone": p.Timezone, "group_id": p.GroupID,
	}}
	var env envelope
	if err := c.do(ctx, method, path, nil, body, &env); err != nil {
		return pms.Property{}, err
	}
	if p.ID == "" {
		p.ID = env.Data.ID
	}
	return p, nil
}

func (c *Client) CreateRoomType(ctx context.Context, rt pms.RoomType) (pms.RoomType, error) {
	method, path := upsertTarget("/api/v1/room_types", rt.ID)
	body := map[string]any{"room_type": map[string]any{
		"property_id": rt.PropertyID, "title": rt.Title, "count_of_rooms": rt.Count,
		"occ_adults": rt.MaxAdults, "occ_children": 0, "occ_infants": 0, "default_occupancy": rt.MaxAdults,
	}}
	var env envelope
	if err := c.do(ctx, method, path, nil, body, &env); err != nil {
		return pms.RoomType{}, err
	}
	if rt.ID == "" {
		rt.ID = env.Data.ID
	}
	return rt, nil
}

func (c *Client) CreateRatePlan(ctx context.Context, rp pms.RatePlan) (pms.RatePlan, error) {
	method, path := upsertTarget("/api/v1/rate_plans", rp.ID)
	body := map[string]any{"rate_plan": map[string]any{
		"property_id": rp.PropertyID, "room_type_id": rp.RoomTypeID, "title": rp.Title,
		"currency": rp.Currency, "sell_mode": "per_room", "rate_mode": "manual",
		"options": []rateOption{{Occupancy: rp.Occupancy, IsPrimary: true}},
	}}
	var env envelope
	var err error
	if rp.ID == "" {
		// Unkeyed POST creation must never auto-retry on transport/timeout errors
		// to avoid creating duplicate upstream rate plans.
		err = c.doNoRetry(ctx, method, path, nil, body, &env)
	} else {
		err = c.do(ctx, method, path, nil, body, &env)
	}
	if err != nil {
		return pms.RatePlan{}, err
	}
	if rp.ID == "" {
		rp.ID = env.Data.ID
	}
	return rp, nil
}

// ListRatePlans fetches the provider's existing rate plans for one property so
// callers can reconcile before retrying POST creation and validate manual IDs.
func (c *Client) ListRatePlans(ctx context.Context, propertyID string) ([]pms.RatePlan, error) {
	var resp struct {
		Data []struct {
			ID         string `json:"id"`
			Attributes struct {
				PropertyID string `json:"property_id"`
				RoomTypeID string `json:"room_type_id"`
				Title      string `json:"title"`
				Currency   string `json:"currency"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/rate_plans?filter[property_id]="+url.QueryEscape(propertyID), nil, nil, &resp); err != nil {
		return nil, err
	}
	out := make([]pms.RatePlan, 0, len(resp.Data))
	for _, d := range resp.Data {
		out = append(out, pms.RatePlan{
			ID:         d.ID,
			PropertyID: d.Attributes.PropertyID,
			RoomTypeID: d.Attributes.RoomTypeID,
			Title:      d.Attributes.Title,
			Currency:   d.Attributes.Currency,
		})
	}
	return out, nil
}

// InstallApplication activates a Channex application (such as "channex_messages")
// on a property using Channex's documented application_installation payload.
func (c *Client) InstallApplication(ctx context.Context, propertyID, applicationCode string) error {
	body := map[string]any{"application_installation": map[string]any{
		"property_id":      propertyID,
		"application_code": applicationCode,
	}}
	return c.do(ctx, http.MethodPost, "/api/v1/applications/install", nil, body, nil)
}

func (c *Client) CreateOneTimeToken(ctx context.Context, propertyID, groupID, username string) (pms.IFrameSession, error) {
	token := map[string]any{"property_id": propertyID, "username": username}
	if groupID != "" {
		token["group_id"] = groupID
	}
	var env oneTimeTokenEnvelope
	if err := c.do(ctx, http.MethodPost, oneTimeTokenPath, nil, map[string]any{"one_time_token": token}, &env); err != nil {
		return pms.IFrameSession{}, err
	}
	return pms.IFrameSession{Token: env.Data.Token}, nil
}

// ChannelIFrameURL builds the one-time Channel iFrame URL. All query values are
// URL-encoded, so a token containing "&" or "=" cannot inject extra parameters.
func ChannelIFrameURL(baseURL, token, propertyID, groupID string, channels []string) string {
	q := url.Values{}
	q.Set("oauth_session_key", token)
	q.Set("app_mode", "headless")
	q.Set("redirect_to", "/channels")
	q.Set("property_id", propertyID)
	if groupID != "" {
		q.Set("group_id", groupID)
	}
	q.Set("channels", strings.Join(channels, ","))
	return strings.TrimRight(baseURL, "/") + "/auth/exchange?" + q.Encode()
}
