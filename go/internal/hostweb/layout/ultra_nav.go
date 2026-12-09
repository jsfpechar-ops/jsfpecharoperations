package layout

import "strconv"

// Ultra navigation is additive: when hasPMS is false both builders return nil,
// so the Standard and Max navigation markup stays exactly as it was.

type ultraItem struct {
	Href, Key, English string
}

var ultraSideItems = []ultraItem{
	{Href: "/", Key: "nav.today", English: "Today"},
	{Href: "/inbox", Key: "nav.inbox", English: "Inbox"},
	{Href: "/calendar", Key: "nav.calendar", English: "Calendar"},
	{Href: "/reservations", Key: "nav.stays", English: "Stays"},
	{Href: "/apartments", Key: "nav.properties", English: "Properties"},
	{Href: "/channels", Key: "nav.channels", English: "Channels"},
	{Href: "/cleaning", Key: "nav.cleaning", English: "Cleaning"},
	{Href: "/stay-fees", Key: "nav.stay_fees", English: "Stay fees"},
}

var ultraPhoneItems = []ultraItem{
	{Href: "/", Key: "nav.today", English: "Today"},
	{Href: "/inbox", Key: "nav.inbox", English: "Inbox"},
	{Href: "/calendar", Key: "nav.calendar", English: "Calendar"},
	{Href: "/reservations", Key: "nav.stays", English: "Stays"},
	{Href: "/menu", Key: "nav.menu", English: "Menu"},
}

// UltraSideNav returns the Ultra desktop sidebar with English labels.
func UltraSideNav(hasPMS bool, inboxBadge int) []navLink {
	return UltraSideNavWith(hasPMS, inboxBadge, nil)
}

// UltraPhoneTabs returns the five-slot Ultra phone tab bar with English labels.
func UltraPhoneTabs(hasPMS bool) []navLink {
	return UltraPhoneTabsWith(hasPMS, nil)
}

// UltraSideNavWith returns the Ultra desktop sidebar. t translates the label
// keys; nil keeps the English fallbacks. The Inbox entry carries inboxBadge as
// its count only when it is positive.
func UltraSideNavWith(hasPMS bool, inboxBadge int, t func(string) string) []navLink {
	if !hasPMS {
		return nil
	}
	links := ultraLinks(ultraSideItems, t)
	if inboxBadge > 0 {
		links[1].Count = strconv.Itoa(inboxBadge)
	}
	return links
}

// UltraPhoneTabsWith returns the Ultra phone tab bar. t translates the label keys.
func UltraPhoneTabsWith(hasPMS bool, t func(string) string) []navLink {
	if !hasPMS {
		return nil
	}
	return ultraLinks(ultraPhoneItems, t)
}

func ultraLinks(items []ultraItem, t func(string) string) []navLink {
	out := make([]navLink, 0, len(items))
	for _, it := range items {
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
