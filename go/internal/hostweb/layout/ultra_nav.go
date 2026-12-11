package layout

import (
	"net/http"
	"strconv"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
)

// Ultra navigation is additive: when hasPMS is false both builders return nil,
// so the Standard and Max navigation markup stays exactly as it was.

type ultraItem struct {
	Href, Key, English string
}

// ultraSideItems is the desktop sidebar in order: Dnes and Ubytování, then
// Hosté a ceny (Zprávy, Kalendář), then Úřady a finance (Pobyty, Poplatky z pobytu).
var ultraSideItems = []ultraItem{
	{Href: "/", Key: "nav.today", English: "Today"},
	{Href: "/apartments", Key: "nav.properties", English: "Properties"},
	{Href: "/inbox", Key: "nav.ultra_messages", English: "Messages"},
	{Href: "/calendar", Key: "nav.calendar", English: "Calendar"},
	{Href: "/reservations", Key: "nav.stays", English: "Stays"},
	{Href: "/stay-fees", Key: "nav.stay_fees", English: "Stay fees"},
}

// ultraPhoneItems is the phone bottom bar: Dnes, Zprávy, Kalendář, Ubytování, Více.
var ultraPhoneItems = []ultraItem{
	{Href: "/", Key: "nav.today", English: "Today"},
	{Href: "/inbox", Key: "nav.ultra_messages", English: "Messages"},
	{Href: "/calendar", Key: "nav.calendar", English: "Calendar"},
	{Href: "/apartments", Key: "nav.properties", English: "Properties"},
	{Href: "/settings", Key: "nav.more", English: "More"},
}

// ultraNavRoutes is every route the Ultra shell links to. A delegated session
// hides the ones hostweb.DelegatedRouteAllowed denies, so no shell link leads to a 403.
var ultraNavRoutes = []string{
	"/", "/inbox", "/calendar", "/channels", "/apartments", "/stay-fees", "/invoices",
	"/reviews", "/statements", "/team", "/settings", "/guide", "/reservations", "/cleaning",
	"/inbox/settings",
}

// delegatedNavHidden returns the Ultra shell routes that a delegated role may not open.
// Owners and impersonating sessions are not delegated and get no hidden routes.
func delegatedNavHidden(role string) map[string]bool {
	hidden := make(map[string]bool, len(ultraNavRoutes))
	for _, href := range ultraNavRoutes {
		if !hostweb.DelegatedRouteAllowed(http.MethodGet, href, role) {
			hidden[href] = true
		}
	}
	return hidden
}

// UltraSideNav returns the Ultra desktop sidebar with English labels.
func UltraSideNav(hasPMS bool, inboxBadge int) []navLink {
	return UltraSideNavFor(hasPMS, inboxBadge, nil, nil)
}

// UltraPhoneTabs returns the five-slot Ultra phone tab bar with English labels.
func UltraPhoneTabs(hasPMS bool) []navLink {
	return UltraPhoneTabsFor(hasPMS, nil, nil)
}

// UltraSideNavWith returns the Ultra desktop sidebar. t translates the label
// keys; nil keeps the English fallbacks. The Messages entry carries inboxBadge
// as its count only when it is positive.
func UltraSideNavWith(hasPMS bool, inboxBadge int, t func(string) string) []navLink {
	return UltraSideNavFor(hasPMS, inboxBadge, t, nil)
}

// UltraPhoneTabsWith returns the Ultra phone tab bar. t translates the label keys.
func UltraPhoneTabsWith(hasPMS bool, t func(string) string) []navLink {
	return UltraPhoneTabsFor(hasPMS, t, nil)
}

// UltraSideNavFor is UltraSideNavWith without the links in hidden (see delegatedNavHidden).
func UltraSideNavFor(hasPMS bool, inboxBadge int, t func(string) string, hidden map[string]bool) []navLink {
	if !hasPMS {
		return nil
	}
	links := ultraLinks(ultraSideItems, t, hidden)
	for i := range links {
		if links[i].Href == "/inbox" && inboxBadge > 0 {
			links[i].Count = strconv.Itoa(inboxBadge)
		}
	}
	return links
}

// UltraPhoneTabsFor is UltraPhoneTabsWith without the links in hidden (see delegatedNavHidden).
func UltraPhoneTabsFor(hasPMS bool, t func(string) string, hidden map[string]bool) []navLink {
	if !hasPMS {
		return nil
	}
	return ultraLinks(ultraPhoneItems, t, hidden)
}

// ultraLinks drops hidden hrefs. The More tab always stays because its sheet holds logout.
func ultraLinks(items []ultraItem, t func(string) string, hidden map[string]bool) []navLink {
	out := make([]navLink, 0, len(items))
	for _, it := range items {
		if hidden[it.Href] && it.Key != "nav.more" {
			continue
		}
		label := it.English
		if t != nil {
			if translated := t(it.Key); translated != "" && translated != it.Key {
				label = translated
			}
		}
		out = append(out, navLink{Href: it.Href, Label: label})
	}
	return out
}
