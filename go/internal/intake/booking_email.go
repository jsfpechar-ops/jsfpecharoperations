package intake

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type ParsedBooking struct {
	Channel          string   `json:"channel"`
	ConfirmationCode string   `json:"confirmation_code"`
	CheckIn          string   `json:"check_in"`
	CheckOut         string   `json:"check_out"`
	Nights           int      `json:"nights"`
	GuestCount       int      `json:"guest_count"`
	PropertyHint     string   `json:"property_hint"`
	Confidence       string   `json:"confidence"`
	MissingFields    []string `json:"missing_fields"`
}

const monthAlternation = `january|february|march|april|may|june|july|august|september|october|november|december|jan|feb|mar|apr|jun|jul|aug|sep|oct|nov|dec`

const dateLayout = "2006-01-02"

var (
	airbnbCodeRe  = regexp.MustCompile(`\bHM[A-Z0-9]{8}\b`)
	bookingCodeRe = regexp.MustCompile(`(?i)(?:confirmation|reservation|rezervace|číslo)[^0-9]{0,20}(\d{8,12})`)
	isoDateRe     = regexp.MustCompile(`\b(\d{4})-(\d{2})-(\d{2})\b`)
	dottedDateRe  = regexp.MustCompile(`\b(\d{1,2})\.\s?(\d{1,2})\.\s?(\d{4})\b`)
	monthFirstRe  = regexp.MustCompile(`(?i)\b(` + monthAlternation + `)\.?\s+(\d{1,2}),?\s+(\d{4})\b`)
	dayFirstRe    = regexp.MustCompile(`(?i)\b(\d{1,2})\s+(` + monthAlternation + `)\.?,?\s+(\d{4})\b`)
	guestRe       = regexp.MustCompile(`(?i)\b([1-9][0-9]?)\s*(?:guests?|adults?|hosté|hosty|hostů|host|osoby|osoba|osob)(?:[^\p{L}]|$)`)
	propertyRe    = regexp.MustCompile(`(?im)^[ \t]*(?:listing|property|apartment|ubytování|apartmán)[ \t]*:[ \t]*(.+)$`)
)

var monthNumbers = map[string]int{
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
	"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
}

type dateHit struct {
	at  time.Time
	pos int
}

func ParseBookingEmail(rawText string, now time.Time) ParsedBooking {
	out := ParsedBooking{
		Channel:          detectChannel(strings.ToLower(rawText)),
		ConfirmationCode: extractConfirmationCode(rawText),
		GuestCount:       extractGuestCount(rawText),
		PropertyHint:     extractPropertyHint(rawText),
	}

	checkIn, checkOut := extractStay(rawText)
	if !checkIn.IsZero() {
		out.CheckIn = checkIn.Format(dateLayout)
	}
	if !checkOut.IsZero() {
		out.CheckOut = checkOut.Format(dateLayout)
		out.Nights = int(checkOut.Sub(checkIn).Hours() / 24)
	}

	out.MissingFields = []string{}
	if out.CheckIn == "" {
		out.MissingFields = append(out.MissingFields, "check_in")
	}
	if out.CheckOut == "" {
		out.MissingFields = append(out.MissingFields, "check_out")
	}
	if out.GuestCount == 0 {
		out.MissingFields = append(out.MissingFields, "guest_count")
	}

	switch {
	case out.CheckIn != "" && out.CheckOut != "" && out.Nights > 0 && out.GuestCount > 0:
		out.Confidence = "high"
	case out.CheckIn != "" && out.CheckOut != "" && out.Nights > 0:
		out.Confidence = "medium"
	default:
		out.Confidence = "low"
	}
	return out
}

func detectChannel(lower string) string {
	switch {
	case strings.Contains(lower, "airbnb"):
		return "airbnb"
	case strings.Contains(lower, "booking.com"), strings.Contains(lower, "rezervace číslo"), strings.Contains(lower, "pin code"):
		return "booking"
	default:
		return "direct"
	}
}

func extractConfirmationCode(text string) string {
	if code := airbnbCodeRe.FindString(text); code != "" {
		return code
	}
	if m := bookingCodeRe.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return ""
}

func extractStay(text string) (time.Time, time.Time) {
	var hits []dateHit
	hits = appendDateHits(hits, text, isoDateRe, func(g []string) (time.Time, bool) {
		return makeDate(atoi(g[1]), atoi(g[2]), atoi(g[3]))
	})
	hits = appendDateHits(hits, text, dottedDateRe, func(g []string) (time.Time, bool) {
		return makeDate(atoi(g[3]), atoi(g[2]), atoi(g[1]))
	})
	hits = appendDateHits(hits, text, monthFirstRe, func(g []string) (time.Time, bool) {
		return makeDate(atoi(g[3]), monthNumber(g[1]), atoi(g[2]))
	})
	hits = appendDateHits(hits, text, dayFirstRe, func(g []string) (time.Time, bool) {
		return makeDate(atoi(g[3]), monthNumber(g[2]), atoi(g[1]))
	})

	sort.SliceStable(hits, func(i, j int) bool { return hits[i].pos < hits[j].pos })

	var dates []time.Time
	for _, h := range hits {
		if n := len(dates); n > 0 && dates[n-1].Equal(h.at) {
			continue
		}
		dates = append(dates, h.at)
	}
	if len(dates) == 0 {
		return time.Time{}, time.Time{}
	}
	in := dates[0]
	for _, d := range dates[1:] {
		if d.After(in) {
			return in, d
		}
	}
	return in, time.Time{}
}

func appendDateHits(hits []dateHit, text string, re *regexp.Regexp, build func(g []string) (time.Time, bool)) []dateHit {
	for _, loc := range re.FindAllStringSubmatchIndex(text, -1) {
		g := make([]string, len(loc)/2)
		for i := range g {
			if loc[2*i] >= 0 {
				g[i] = text[loc[2*i]:loc[2*i+1]]
			}
		}
		if at, ok := build(g); ok {
			hits = append(hits, dateHit{at: at, pos: loc[0]})
		}
	}
	return hits
}

func makeDate(y, m, d int) (time.Time, bool) {
	if m < 1 || m > 12 || d < 1 || d > 31 {
		return time.Time{}, false
	}
	t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	if t.Day() != d || int(t.Month()) != m {
		return time.Time{}, false
	}
	return t, true
}

func monthNumber(name string) int {
	if len(name) < 3 {
		return 0
	}
	return monthNumbers[strings.ToLower(name[:3])]
}

func extractGuestCount(text string) int {
	m := guestRe.FindStringSubmatch(text)
	if m == nil {
		return 0
	}
	n := atoi(m[1])
	if n > 60 {
		n = 60
	}
	return n
}

func extractPropertyHint(text string) string {
	m := propertyRe.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	s := strings.TrimSpace(m[1])
	if utf8.RuneCountInString(s) > 80 {
		s = string([]rune(s)[:80])
	}
	return s
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
