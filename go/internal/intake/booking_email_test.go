package intake

import (
	"strings"
	"testing"
	"time"
)

type bookingCase struct {
	name       string
	raw        string
	channel    string
	code       string
	checkIn    string
	checkOut   string
	nights     int
	guests     int
	hint       string
	confidence string
	missing    string
}

func TestParseBookingEmail(t *testing.T) {
	cases := []bookingCase{
		{
			name:       "airbnb english",
			raw:        "Airbnb reservation confirmed\nConfirmation code: HM1234ABCD\nCheck-in: Dec 10, 2026\nCheckout: Dec 13, 2026\n2 guests\nProperty: Vinohrady 3\n",
			channel:    "airbnb",
			code:       "HM1234ABCD",
			checkIn:    "2026-12-10",
			checkOut:   "2026-12-13",
			nights:     3,
			guests:     2,
			hint:       "Vinohrady 3",
			confidence: "high",
		},
		{
			name:       "booking.com czech",
			raw:        "Booking.com\nPotvrzení rezervace\nRezervace číslo 4928173645\nPříjezd: 15. 12. 2026\nOdjezd: 18. 12. 2026\n3 hosté\nUbytování: Karlín Loft\n",
			channel:    "booking",
			code:       "4928173645",
			checkIn:    "2026-12-15",
			checkOut:   "2026-12-18",
			nights:     3,
			guests:     3,
			hint:       "Karlín Loft",
			confidence: "high",
		},
		{
			name:       "direct iso no guests",
			raw:        "Hi, your booking is for 2026-12-20 until 2026-12-22. See you.",
			channel:    "direct",
			checkIn:    "2026-12-20",
			checkOut:   "2026-12-22",
			nights:     2,
			confidence: "medium",
			missing:    "guest_count",
		},
		{
			name:       "empty text",
			raw:        "",
			channel:    "direct",
			confidence: "low",
			missing:    "check_in,check_out,guest_count",
		},
		{
			name:       "reversed dates",
			raw:        "Dates: 2026-12-13 to 2026-12-10",
			channel:    "direct",
			checkIn:    "2026-12-13",
			confidence: "low",
			missing:    "check_out,guest_count",
		},
		{
			name:       "same day",
			raw:        "Stay 2026-12-10 to 2026-12-10, 1 guest",
			channel:    "direct",
			checkIn:    "2026-12-10",
			guests:     1,
			confidence: "low",
			missing:    "check_out",
		},
	}

	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ParseBookingEmail(c.raw, now)
			if got.Channel != c.channel {
				t.Errorf("channel = %q, want %q", got.Channel, c.channel)
			}
			if got.ConfirmationCode != c.code {
				t.Errorf("code = %q, want %q", got.ConfirmationCode, c.code)
			}
			if got.CheckIn != c.checkIn {
				t.Errorf("check_in = %q, want %q", got.CheckIn, c.checkIn)
			}
			if got.CheckOut != c.checkOut {
				t.Errorf("check_out = %q, want %q", got.CheckOut, c.checkOut)
			}
			if got.Nights != c.nights {
				t.Errorf("nights = %d, want %d", got.Nights, c.nights)
			}
			if got.GuestCount != c.guests {
				t.Errorf("guests = %d, want %d", got.GuestCount, c.guests)
			}
			if got.PropertyHint != c.hint {
				t.Errorf("hint = %q, want %q", got.PropertyHint, c.hint)
			}
			if got.Confidence != c.confidence {
				t.Errorf("confidence = %q, want %q", got.Confidence, c.confidence)
			}
			if m := strings.Join(got.MissingFields, ","); m != c.missing {
				t.Errorf("missing = %q, want %q", m, c.missing)
			}
		})
	}
}
