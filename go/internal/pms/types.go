package pms

import (
	"context"
	"errors"
	"strings"
)

var (
	ErrRateLimited             = errors.New("pms: rate limited")
	ErrNotFound                = errors.New("pms: not found")
	ErrForbidden               = errors.New("pms: forbidden")
	ErrUpstream                = errors.New("pms: upstream error")
	ErrUnmappedProperty        = errors.New("pms: unmapped external property")
	ErrFilingClaimInFlight     = errors.New("pms: ubyport filing claim in flight; retry revision after filing completes")
	ErrUnsupportedRoomTopology = errors.New("pms: unsupported multi-room or mismatched room-type revision; quarantined for operator review")
)

// Provider is the contract every PMS adapter implements. Callers depend on this
// interface only, so a second adapter (for example NextPax) can be added without
// touching sync or UI code.
type Provider interface {
	CreateGroup(ctx context.Context, title string) (Group, error)
	CreateProperty(ctx context.Context, p Property) (Property, error)
	CreateRoomType(ctx context.Context, rt RoomType) (RoomType, error)
	CreateRatePlan(ctx context.Context, rp RatePlan) (RatePlan, error)
	PushAvailability(ctx context.Context, updates []AvailabilityUpdate) error
	PushRestrictions(ctx context.Context, updates []RestrictionUpdate) error
	GetBookingRevision(ctx context.Context, id string) (BookingRevision, error)
	ListBookingRevisionsFeed(ctx context.Context, propertyID string) ([]BookingRevision, error)
	ListBookingsSince(ctx context.Context, since string) ([]BookingRevision, error)
	AckBookingRevision(ctx context.Context, id string) error
	ListMessageThreads(ctx context.Context, propertyID string) ([]MessageThread, error)
	ListThreadMessages(ctx context.Context, threadID string) ([]Message, error)
	SendThreadMessage(ctx context.Context, threadID, body string) error
	ListReviews(ctx context.Context, propertyID string) ([]Review, error)
	ReplyReview(ctx context.Context, reviewID, body string) error
	CreateOneTimeToken(ctx context.Context, propertyID, groupID, username string) (IFrameSession, error)
}

type Group struct {
	ID    string
	Title string
}

type Property struct {
	ID       string
	GroupID  string
	Title    string
	Currency string
	Timezone string
}

type RoomType struct {
	ID         string
	PropertyID string
	Title      string
	Count      int
	MaxAdults  int
}

type RatePlan struct {
	ID         string
	PropertyID string
	RoomTypeID string
	Title      string
	Currency   string
	Occupancy  int
}

// AvailabilityUpdate covers a closed date range. Single days use DateFrom == DateTo.
type AvailabilityUpdate struct {
	PropertyID   string `json:"property_id"`
	RoomTypeID   string `json:"room_type_id"`
	DateFrom     string `json:"date_from"`
	DateTo       string `json:"date_to"`
	Availability int    `json:"availability"`
}

// RestrictionUpdate uses pointers so a partial update (for example rate-only)
// omits untouched fields instead of overwriting them with zero values.
// Rate is in minor units (cents, halere).
type RestrictionUpdate struct {
	PropertyID        string `json:"property_id"`
	RatePlanID        string `json:"rate_plan_id"`
	DateFrom          string `json:"date_from"`
	DateTo            string `json:"date_to"`
	Rate              *int64 `json:"rate,omitempty"`
	MinStayArrival    *int   `json:"min_stay_arrival,omitempty"`
	MinStayThrough    *int   `json:"min_stay_through,omitempty"`
	MaxStay           *int   `json:"max_stay,omitempty"`
	ClosedToArrival   *bool  `json:"closed_to_arrival,omitempty"`
	ClosedToDeparture *bool  `json:"closed_to_departure,omitempty"`
	StopSell          *bool  `json:"stop_sell,omitempty"`
}

type Occupancy struct {
	Adults   int `json:"adults"`
	Children int `json:"children"`
	Infants  int `json:"infants"`
}

// GuestContact holds guest identity fields. Providers mask these as "***" after
// a booking revision is acknowledged, so callers check HasMaskedContact before use.
type GuestContact struct {
	Name     string `json:"name"`
	Surname  string `json:"surname"`
	Mail     string `json:"mail"`
	Phone    string `json:"phone"`
	Country  string `json:"country"`
	Language string `json:"language"`
	Address  string `json:"address"`
	City     string `json:"city"`
	Zip      string `json:"zip"`
}

func (g GuestContact) HasMaskedContact() bool {
	for _, v := range []string{g.Mail, g.Phone, g.Country, g.Address} {
		if strings.Contains(v, "***") {
			return true
		}
	}
	return false
}

// RoomStay.Days maps each night (YYYY-MM-DD) to its major-unit decimal amount.
type RoomStay struct {
	RoomTypeID    string            `json:"room_type_id"`
	RatePlanID    string            `json:"rate_plan_id"`
	BookingRoomID string            `json:"booking_room_id"`
	CheckIn       string            `json:"checkin_date"`
	CheckOut      string            `json:"checkout_date"`
	IsCancelled   bool              `json:"is_cancelled"`
	Amount        string            `json:"amount"`
	Days          map[string]string `json:"days"`
	Occupancy     Occupancy         `json:"occupancy"`
}

// BookingRevision amounts are major-unit decimal strings, for example "230.00".
type BookingRevision struct {
	ID                 string       `json:"-"`
	BookingID          string       `json:"booking_id"`
	PropertyID         string       `json:"property_id"`
	Status             string       `json:"status"`
	OTAName            string       `json:"ota_name"`
	OTAReservationCode string       `json:"ota_reservation_code"`
	ArrivalDate        string       `json:"arrival_date"`
	DepartureDate      string       `json:"departure_date"`
	ArrivalHour        string       `json:"arrival_hour"`
	InsertedAt         string       `json:"inserted_at"`
	Currency           string       `json:"currency"`
	Amount             string       `json:"amount"`
	AcknowledgeStatus  string       `json:"acknowledge_status"`
	Customer           GuestContact `json:"customer"`
	Rooms              []RoomStay   `json:"rooms"`
}

type MessageThread struct {
	ID                    string `json:"-"`
	PropertyID            string `json:"property_id"`
	BookingID             string `json:"booking_id"`
	OTAName               string `json:"ota_name"`
	Title                 string `json:"title"`
	IsClosed              bool   `json:"is_closed"`
	LastMessageReceivedAt string `json:"last_message_received_at"`
}

type Message struct {
	ID        string `json:"-"`
	ThreadID  string `json:"-"`
	Sender    string `json:"sender"`
	Body      string `json:"message"`
	CreatedAt string `json:"inserted_at"`
}

type Review struct {
	ID           string  `json:"-"`
	PropertyID   string  `json:"property_id"`
	BookingID    string  `json:"booking_id"`
	OTAName      string  `json:"ota_name"`
	Score        int     `json:"score"`
	OverallScore float64 `json:"overall_score"`
	ReviewerName string  `json:"reviewer_name"`
	Comment      string  `json:"comment"`
	Reply        string  `json:"reply"`
	IsReplied    bool    `json:"is_replied"`
	ReceivedAt   string  `json:"received_at"`
}

type WebhookEvent struct {
	Event           string
	UserID          string
	ObjectID        string
	PropertyID      string
	BookingID       string
	MessageThreadID string
}

type IFrameSession struct {
	Token string `json:"token"`
}
