// Package mockchannex is the staging-only, in-memory stand-in for the Channex API.
// The cmd layer uses it only when UBYHOST_CHANNEX_MODE=mock passes envguard. It makes
// no network calls and holds all state in process memory.
package mockchannex

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

const (
	dateLayout      = "2006-01-02"
	maxMockRangeDay = 400
)

var (
	_ pms.Provider               = (*Client)(nil)
	_ pms.DoctorReadbackProvider = (*Client)(nil)
	_ pms.BookingMessageSender   = (*Client)(nil)
	_ pms.ARIPusher              = (*Client)(nil)
	_ pms.ARIAvailabilityProbe   = (*Client)(nil)
)

type thread struct {
	meta pms.MessageThread
	msgs []pms.Message
}

// Client implements the Channex provider contract against memory. The zero value is
// usable; New sets the clock.
type Client struct {
	Now func() time.Time

	mu        sync.Mutex
	seq       int64
	avail     map[string]pms.AvailabilityUpdate
	rates     map[string]pms.RestrictionUpdate
	ratePlans []pms.RatePlan
	threads   []*thread
	revisions []pms.BookingRevision
	acked     map[string]bool
	reviews   []pms.Review
	installs  map[string]bool
	seeded    map[string]bool
}

// New returns an empty mock. A nil now uses time.Now.
func New(now func() time.Time) *Client {
	return &Client{Now: now}
}

func (c *Client) at() time.Time {
	if c.Now != nil {
		return c.Now().UTC()
	}
	return time.Now().UTC()
}

func (c *Client) nextID(prefix string) string {
	c.seq++
	return fmt.Sprintf("%s-%d", prefix, c.seq)
}

func (c *Client) CreateGroup(_ context.Context, title string) (pms.Group, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return pms.Group{ID: c.nextID("mock-grp"), Title: title}, nil
}

func (c *Client) CreateProperty(_ context.Context, p pms.Property) (pms.Property, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if p.ID == "" {
		p.ID = c.nextID("mock-prop")
	}
	return p, nil
}

func (c *Client) CreateRoomType(_ context.Context, rt pms.RoomType) (pms.RoomType, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if rt.ID == "" {
		rt.ID = c.nextID("mock-rt")
	}
	return rt, nil
}

func (c *Client) CreateRatePlan(_ context.Context, rp pms.RatePlan) (pms.RatePlan, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if rp.ID == "" {
		rp.ID = c.nextID("mock-rp")
	}
	for i, existing := range c.ratePlans {
		if existing.ID == rp.ID {
			c.ratePlans[i] = rp
			return rp, nil
		}
	}
	c.ratePlans = append(c.ratePlans, rp)
	return rp, nil
}

// ListRatePlans mirrors the real client's helper used by the pricing editor.
func (c *Client) ListRatePlans(_ context.Context, propertyID string) ([]pms.RatePlan, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []pms.RatePlan
	for _, rp := range c.ratePlans {
		if rp.PropertyID == propertyID {
			out = append(out, rp)
		}
	}
	return out, nil
}

// PushAvailability stores each night of every update so GetAvailability reads it back.
func (c *Client) PushAvailability(_ context.Context, updates []pms.AvailabilityUpdate) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.avail == nil {
		c.avail = map[string]pms.AvailabilityUpdate{}
	}
	for _, u := range updates {
		days, err := dayRange(u.DateFrom, u.DateTo)
		if err != nil {
			return err
		}
		for _, d := range days {
			one := u
			one.DateFrom, one.DateTo = d, d
			c.avail[availKey(u.PropertyID, u.RoomTypeID, d)] = one
		}
	}
	return nil
}

// PushRestrictions merges each night's non-nil fields, matching Channex partial updates.
func (c *Client) PushRestrictions(_ context.Context, updates []pms.RestrictionUpdate) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rates == nil {
		c.rates = map[string]pms.RestrictionUpdate{}
	}
	for _, u := range updates {
		days, err := dayRange(u.DateFrom, u.DateTo)
		if err != nil {
			return err
		}
		for _, d := range days {
			key := rateKey(u.PropertyID, u.RatePlanID, d)
			merged := c.rates[key]
			merged.PropertyID, merged.RatePlanID, merged.DateFrom, merged.DateTo = u.PropertyID, u.RatePlanID, d, d
			mergeRestriction(&merged, u)
			c.rates[key] = merged
		}
	}
	return nil
}

func (c *Client) GetAvailability(_ context.Context, propertyID, dateFrom, dateTo string) ([]pms.AvailabilityUpdate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []pms.AvailabilityUpdate
	for _, v := range c.avail {
		if v.PropertyID == propertyID && inRange(v.DateFrom, dateFrom, dateTo) {
			out = append(out, v)
		}
	}
	sortAvail(out)
	return out, nil
}

func (c *Client) GetRestrictions(_ context.Context, propertyID, dateFrom, dateTo string, _ []string) ([]pms.RestrictionUpdate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []pms.RestrictionUpdate
	for _, v := range c.rates {
		if v.PropertyID == propertyID && inRange(v.DateFrom, dateFrom, dateTo) {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].RatePlanID != out[j].RatePlanID {
			return out[i].RatePlanID < out[j].RatePlanID
		}
		return out[i].DateFrom < out[j].DateFrom
	})
	return out, nil
}

func (c *Client) GetBookingRevision(_ context.Context, id string) (pms.BookingRevision, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, rev := range c.revisions {
		if rev.ID == id {
			return rev, nil
		}
	}
	return pms.BookingRevision{}, pms.ErrNotFound
}

func (c *Client) ListBookingRevisionsFeed(_ context.Context, propertyID string) ([]pms.BookingRevision, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []pms.BookingRevision
	for _, rev := range c.revisions {
		if rev.PropertyID == propertyID {
			out = append(out, rev)
		}
	}
	return out, nil
}

// ListBookingsSince returns revisions not yet acknowledged, which is what the feed
// poller consumes. The since bound is ignored because the mock keeps no history.
func (c *Client) ListBookingsSince(_ context.Context, _ string) ([]pms.BookingRevision, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []pms.BookingRevision
	for _, rev := range c.revisions {
		if !c.acked[rev.ID] {
			out = append(out, rev)
		}
	}
	return out, nil
}

func (c *Client) AckBookingRevision(_ context.Context, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.acked == nil {
		c.acked = map[string]bool{}
	}
	c.acked[id] = true
	return nil
}

func (c *Client) ListMessageThreads(_ context.Context, propertyID string) ([]pms.MessageThread, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []pms.MessageThread
	for _, t := range c.threads {
		if t.meta.PropertyID == propertyID {
			out = append(out, t.meta)
		}
	}
	return out, nil
}

func (c *Client) ListThreadMessages(_ context.Context, threadID string) ([]pms.Message, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.thread(threadID)
	if t == nil {
		return nil, pms.ErrNotFound
	}
	return append([]pms.Message(nil), t.msgs...), nil
}

// SendThreadMessage records the host reply on the thread so the next sync shows it.
func (c *Client) SendThreadMessage(_ context.Context, threadID, body string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.thread(threadID)
	if t == nil {
		return pms.ErrNotFound
	}
	c.appendLocked(t, "host", body)
	return nil
}

// SendBookingMessageWithID is the journey sender. It returns the stored message ID.
func (c *Client) SendBookingMessageWithID(_ context.Context, bookingID, body string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, t := range c.threads {
		if t.meta.BookingID == bookingID {
			m := c.appendLocked(t, "host", body)
			return m.ID, nil
		}
	}
	return "", pms.ErrNotFound
}

func (c *Client) ListReviews(_ context.Context, propertyID string) ([]pms.Review, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []pms.Review
	for _, r := range c.reviews {
		if r.PropertyID == propertyID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (c *Client) ReplyReview(_ context.Context, reviewID, body string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range c.reviews {
		if c.reviews[i].ID == reviewID {
			c.reviews[i].Reply = body
			c.reviews[i].IsReplied = true
			return nil
		}
	}
	return pms.ErrNotFound
}

// CreateOneTimeToken mints a token the staging frame accepts. It carries no secret.
func (c *Client) CreateOneTimeToken(_ context.Context, propertyID, _, _ string) (pms.IFrameSession, error) {
	return pms.IFrameSession{Token: "mock-token-" + propertyID}, nil
}

// InstallApplication records the activation so ChatEnabled flips on the first connect.
func (c *Client) InstallApplication(_ context.Context, propertyID, applicationCode string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.installs == nil {
		c.installs = map[string]bool{}
	}
	c.installs[propertyID+"|"+applicationCode] = true
	return nil
}

// InjectGuestMessage appends an inbound guest message to a mock thread. It backs the
// staging "simulate guest message" action and returns the stored message.
func (c *Client) InjectGuestMessage(threadID, body string) (pms.Message, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.thread(threadID)
	if t == nil {
		return pms.Message{}, pms.ErrNotFound
	}
	t.meta.LastMessageReceivedAt = c.at().Format(time.RFC3339)
	return c.appendLocked(t, "guest", body), nil
}

// SeedProperty loads the staging demo data for one mapped property: three OTA
// bookings, two guest threads, one review, and 60 nights of rates and availability.
// It is idempotent. Repeat calls keep existing records, including acknowledgements.
func (c *Client) SeedProperty(propertyID, roomTypeID, ratePlanID string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seeded == nil {
		c.seeded = map[string]bool{}
	}
	if c.seeded[propertyID] {
		return
	}
	c.seeded[propertyID] = true
	now = now.UTC()
	revs, threads, review := demoData(propertyID, roomTypeID, ratePlanID, now)
	for _, rev := range revs {
		if !c.hasRevision(rev.ID) {
			c.revisions = append(c.revisions, rev)
		}
	}
	for _, t := range threads {
		if c.thread(t.meta.ID) == nil {
			c.threads = append(c.threads, t)
		}
	}
	if !c.hasReview(review.ID) {
		c.reviews = append(c.reviews, review)
	}
	c.seedRates(propertyID, roomTypeID, ratePlanID, now)
}

// Installed reports whether an application was activated on a property.
func (c *Client) Installed(propertyID, applicationCode string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.installs[propertyID+"|"+applicationCode]
}

func (c *Client) seedRates(propertyID, roomTypeID, ratePlanID string, now time.Time) {
	if c.rates == nil {
		c.rates = map[string]pms.RestrictionUpdate{}
	}
	if c.avail == nil {
		c.avail = map[string]pms.AvailabilityUpdate{}
	}
	start := now.Truncate(24 * time.Hour)
	for i := 0; i < 60; i++ {
		day := start.AddDate(0, 0, i)
		d := day.Format(dateLayout)
		key := rateKey(propertyID, ratePlanID, d)
		if _, ok := c.rates[key]; ok {
			continue
		}
		price := nightlyMinor(day)
		minStay := 1
		if isWeekend(day) {
			minStay = 2
		}
		c.rates[key] = pms.RestrictionUpdate{PropertyID: propertyID, RatePlanID: ratePlanID, DateFrom: d, DateTo: d, Rate: &price, MinStayArrival: &minStay}
		c.avail[availKey(propertyID, roomTypeID, d)] = pms.AvailabilityUpdate{PropertyID: propertyID, RoomTypeID: roomTypeID, DateFrom: d, DateTo: d, Availability: 1}
	}
}

func (c *Client) thread(id string) *thread {
	for _, t := range c.threads {
		if t.meta.ID == id {
			return t
		}
	}
	return nil
}

func (c *Client) hasRevision(id string) bool {
	for _, rev := range c.revisions {
		if rev.ID == id {
			return true
		}
	}
	return false
}

func (c *Client) hasReview(id string) bool {
	for _, r := range c.reviews {
		if r.ID == id {
			return true
		}
	}
	return false
}

func (c *Client) appendLocked(t *thread, sender, body string) pms.Message {
	m := pms.Message{
		ID:        fmt.Sprintf("%s-m%d", t.meta.ID, len(t.msgs)+1),
		ThreadID:  t.meta.ID,
		Sender:    sender,
		Body:      body,
		CreatedAt: c.at().Format(time.RFC3339),
	}
	t.msgs = append(t.msgs, m)
	return m
}

func availKey(propertyID, roomTypeID, day string) string {
	return propertyID + "|" + roomTypeID + "|" + day
}

func rateKey(propertyID, ratePlanID, day string) string {
	return propertyID + "|" + ratePlanID + "|" + day
}

func mergeRestriction(dst *pms.RestrictionUpdate, src pms.RestrictionUpdate) {
	if src.Rate != nil {
		dst.Rate = src.Rate
	}
	if src.MinStayArrival != nil {
		dst.MinStayArrival = src.MinStayArrival
	}
	if src.MinStayThrough != nil {
		dst.MinStayThrough = src.MinStayThrough
	}
	if src.MaxStay != nil {
		dst.MaxStay = src.MaxStay
	}
	if src.ClosedToArrival != nil {
		dst.ClosedToArrival = src.ClosedToArrival
	}
	if src.ClosedToDeparture != nil {
		dst.ClosedToDeparture = src.ClosedToDeparture
	}
	if src.StopSell != nil {
		dst.StopSell = src.StopSell
	}
}

func dayRange(from, to string) ([]string, error) {
	start, err := time.Parse(dateLayout, from)
	if err != nil {
		return nil, fmt.Errorf("mockchannex: bad date_from %q: %w", from, err)
	}
	end, err := time.Parse(dateLayout, to)
	if err != nil {
		return nil, fmt.Errorf("mockchannex: bad date_to %q: %w", to, err)
	}
	if end.Before(start) {
		return nil, fmt.Errorf("mockchannex: date_to before date_from")
	}
	var out []string
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		if len(out) >= maxMockRangeDay {
			return nil, fmt.Errorf("mockchannex: range exceeds %d days", maxMockRangeDay)
		}
		out = append(out, d.Format(dateLayout))
	}
	return out, nil
}

func inRange(day, from, to string) bool {
	if from != "" && day < from {
		return false
	}
	return to == "" || day <= to
}

func sortAvail(out []pms.AvailabilityUpdate) {
	sort.Slice(out, func(i, j int) bool {
		if out[i].RoomTypeID != out[j].RoomTypeID {
			return out[i].RoomTypeID < out[j].RoomTypeID
		}
		return strings.Compare(out[i].DateFrom, out[j].DateFrom) < 0
	})
}
