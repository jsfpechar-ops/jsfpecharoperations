package inbox

import (
	"strings"
	"time"
	_ "time/tzdata"
	"unicode"
)

var pragueLocation = loadPragueLocation()

func loadPragueLocation() *time.Location {
	loc, err := time.LoadLocation("Europe/Prague")
	if err != nil {
		return time.UTC
	}
	return loc
}

var storedTimeLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02T15:04:05Z07:00",
	"2006-01-02 15:04:05Z07:00",
	"2006-01-02 15:04:05",
	"2006-01-02T15:04:05",
}

// displayTime renders a stored UTC timestamp as Europe/Prague clock time for
// today, or day.month. time for older items. Unparseable input renders empty,
// never the raw timestamp.
func displayTime(raw string) string {
	return humanTime(raw, time.Now())
}

func humanTime(raw string, now time.Time) string {
	t, ok := parseStoredTime(raw)
	if !ok {
		return ""
	}
	local := t.In(pragueLocation)
	if sameLocalDay(local, now.In(pragueLocation)) {
		return local.Format("15:04")
	}
	return local.Format("02.01. 15:04")
}

func parseStoredTime(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	for _, layout := range storedTimeLayouts {
		if t, err := time.Parse(layout, raw); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func sameLocalDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

// guestInitials returns up to two uppercase initials from a guest name.
func guestInitials(name string) string {
	var b strings.Builder
	n := 0
	for _, field := range strings.Fields(name) {
		if n == 2 {
			break
		}
		b.WriteRune(unicode.ToUpper([]rune(field)[0]))
		n++
	}
	if n == 0 {
		return "?"
	}
	return b.String()
}

const previewMaxRunes = 70

// previewText flattens a message body to one line, truncated for the thread list.
func previewText(body string) string {
	flat := strings.Join(strings.Fields(body), " ")
	r := []rune(flat)
	if len(r) <= previewMaxRunes {
		return flat
	}
	return string(r[:previewMaxRunes]) + "..."
}

// channelClass maps an OTA or direct channel name to its CSS modifier class.
func channelClass(channel string) string {
	c := strings.ToLower(channel)
	switch {
	case strings.Contains(c, "airbnb"):
		return "is-airbnb"
	case strings.Contains(c, "booking"):
		return "is-booking"
	case strings.Contains(c, "expedia"):
		return "is-expedia"
	default:
		return "is-direct"
	}
}
