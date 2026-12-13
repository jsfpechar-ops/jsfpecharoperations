package mockchannex

import (
	"fmt"
	"strings"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

// FrameBase is the same-origin path the staging Channel iFrame is served from. The
// real Channex origin is never contacted in mock mode.
const FrameBase = "/_staging/mock-channex"

// ThreadIDPrefix marks every seeded guest thread ID.
const ThreadIDPrefix = "mock-th-"

const seedNights = 60

// Minor units are halere (CZK x 100). Weekend nights (Fri and Sat) cost more.
const (
	weekdayMinor int64 = 250000
	weekendMinor int64 = 280000
)

// Night is one seeded calendar night. Dates are YYYY-MM-DD in UTC.
type Night struct {
	Date       string
	PriceMinor int64
	MinStay    int
}

// NightRates lists the seeded nights from the day of now, the same values the mock
// serves through GetRestrictions and the staging calendar stores in the database.
func NightRates(now time.Time, nights int) []Night {
	start := now.UTC().Truncate(24 * time.Hour)
	out := make([]Night, 0, nights)
	for i := 0; i < nights; i++ {
		day := start.AddDate(0, 0, i)
		minStay := 1
		if isWeekend(day) {
			minStay = 2
		}
		out = append(out, Night{Date: day.Format(dateLayout), PriceMinor: nightlyMinor(day), MinStay: minStay})
	}
	return out
}

// LeonDraftFor returns the canned staging answer Leon shows for a seeded guest question.
func LeonDraftFor(externalThreadID string) (string, bool) {
	switch {
	case strings.HasSuffix(externalThreadID, "-1"):
		return "Dobrý den, heslo k Wi-Fi najdete na kartičce v kuchyni. Check-in je od 15:00. Pokud přijedete dříve, napište nám a zkusíme vám vyjít vstříc.", true
	case strings.HasSuffix(externalThreadID, "-2"):
		return "Dobrý den, parkování je zdarma na ulici před domem a nejbližší placené parkoviště je asi 150 metrů. Check-out můžete mít až v 11:00, potvrzuji.", true
	}
	return "", false
}

func nightlyMinor(day time.Time) int64 {
	if isWeekend(day) {
		return weekendMinor
	}
	return weekdayMinor
}

func isWeekend(day time.Time) bool {
	wd := day.Weekday()
	return wd == time.Friday || wd == time.Saturday
}

func majorString(minor int64) string {
	return fmt.Sprintf("%d.%02d", minor/100, minor%100)
}

type demoStay struct {
	ota      string
	guest    string
	language string
	nights   int
	offset   int
}

var demoStays = []demoStay{
	{ota: "airbnb", guest: "Lucie Horáková", language: "cs", nights: 2, offset: 0},
	{ota: "booking_com", guest: "Hannah Weber", language: "de", nights: 3, offset: 3},
	{ota: "direct", guest: "Petr Černý", language: "cs", nights: 3, offset: 9},
}

// demoData builds the seeded revisions, guest threads and review for one property.
// IDs derive from the property ID, so repeated seeding produces the same records.
func demoData(propertyID, roomTypeID, ratePlanID string, now time.Time) ([]pms.BookingRevision, []*thread, pms.Review) {
	today := now.Truncate(24 * time.Hour)
	var revs []pms.BookingRevision
	var threads []*thread
	var review pms.Review
	for i, s := range demoStays {
		arrive := today.AddDate(0, 0, s.offset)
		depart := arrive.AddDate(0, 0, s.nights)
		days := map[string]string{}
		var total int64
		for d := arrive; d.Before(depart); d = d.AddDate(0, 0, 1) {
			price := nightlyMinor(d)
			days[d.Format(dateLayout)] = majorString(price)
			total += price
		}
		bookingID := fmt.Sprintf("mock-bk-%s-%d", propertyID, i+1)
		revs = append(revs, pms.BookingRevision{
			ID:                 fmt.Sprintf("mock-rev-%s-%d", propertyID, i+1),
			BookingID:          bookingID,
			PropertyID:         propertyID,
			Status:             "new",
			OTAName:            s.ota,
			OTAReservationCode: fmt.Sprintf("MOCK%04d", i+1),
			ArrivalDate:        arrive.Format(dateLayout),
			DepartureDate:      depart.Format(dateLayout),
			ArrivalHour:        "15:00",
			InsertedAt:         now.Add(-time.Duration(i+1) * time.Hour).Format(time.RFC3339),
			Currency:           "CZK",
			Amount:             majorString(total),
			Customer: pms.GuestContact{
				Name:     firstWord(s.guest),
				Surname:  lastWord(s.guest),
				Mail:     fmt.Sprintf("guest%d@mock.invalid", i+1),
				Phone:    fmt.Sprintf("+420 600 000 %03d", i+1),
				Country:  "CZ",
				Language: s.language,
			},
			Rooms: []pms.RoomStay{{
				RoomTypeID:    roomTypeID,
				RatePlanID:    ratePlanID,
				BookingRoomID: fmt.Sprintf("mock-br-%s-%d", propertyID, i+1),
				CheckIn:       arrive.Format(dateLayout),
				CheckOut:      depart.Format(dateLayout),
				Amount:        majorString(total),
				Days:          days,
				Occupancy:     pms.Occupancy{Adults: 2},
			}},
		})
	}

	threads = append(threads, &thread{
		meta: pms.MessageThread{
			ID:                    fmt.Sprintf("mock-th-%s-1", propertyID),
			PropertyID:            propertyID,
			BookingID:             revs[0].BookingID,
			OTAName:               "airbnb",
			Title:                 demoStays[0].guest,
			LastMessageReceivedAt: now.Add(-time.Hour).Format(time.RFC3339),
		},
		msgs: []pms.Message{
			{
				ID:        fmt.Sprintf("mock-th-%s-1-m1", propertyID),
				Sender:    "guest",
				Body:      "Ahoj, jaké je heslo na Wi-Fi? A šlo by přijet už ve 12:00?",
				CreatedAt: now.Add(-time.Hour).Format(time.RFC3339),
			},
		},
	})
	threads[0].msgs[0].ThreadID = threads[0].meta.ID

	threads = append(threads, &thread{
		meta: pms.MessageThread{
			ID:                    fmt.Sprintf("mock-th-%s-2", propertyID),
			PropertyID:            propertyID,
			BookingID:             revs[1].BookingID,
			OTAName:               "booking_com",
			Title:                 demoStays[1].guest,
			LastMessageReceivedAt: now.Add(-3 * time.Hour).Format(time.RFC3339),
		},
		msgs: []pms.Message{
			{
				ID:        fmt.Sprintf("mock-th-%s-2-m1", propertyID),
				Sender:    "guest",
				Body:      "Hi, is there parking nearby? Can we check out at 11:00 instead of 10:00?",
				CreatedAt: now.Add(-3 * time.Hour).Format(time.RFC3339),
			},
		},
	})
	threads[1].msgs[0].ThreadID = threads[1].meta.ID

	review = pms.Review{
		ID:           fmt.Sprintf("mock-rev-review-%s-1", propertyID),
		PropertyID:   propertyID,
		BookingID:    revs[1].BookingID,
		OTAName:      "booking_com",
		OverallScore: 9.2,
		Score:        9,
		ReviewerName: demoStays[1].guest,
		Comment:      "Byt byl čistý a klidný, check-in proběhl bez problémů. Doporučuji.",
		ReceivedAt:   now.Add(-24 * time.Hour).Format(time.RFC3339),
	}
	return revs, threads, review
}

func firstWord(s string) string {
	for i, r := range s {
		if r == ' ' {
			return s[:i]
		}
	}
	return s
}

func lastWord(s string) string {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == ' ' {
			return s[i+1:]
		}
	}
	return ""
}
