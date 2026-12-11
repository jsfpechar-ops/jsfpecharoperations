package inbox

import (
	"strconv"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

// pageData matches the fields read by templates/inbox.tmpl. Labels are i18n keys.
type pageData struct {
	Notice        string
	SimulateGuest bool
	Filter        string
	Filters       []filterLink
	Threads       []threadRow
	Active        *threadView
	TopicOptions  []guideTopicOption
	Stay          *stayRailView
	Rail          []railStep
	SettingsHref  string
	EventsURL     string

	CanWriteWorkspaceGuide bool
}

type filterLink struct {
	Key     string
	Href    string
	Current bool
}

type threadRow struct {
	Href          string
	Guest         string
	Channel       string
	Inquiry       bool
	NeedsHost     bool
	Current       bool
	Initials      string
	ChannelClass  string
	TimeLabel     string
	ApartmentName string
	Preview       string
}

type threadView struct {
	ID                int64
	Guest             string
	Initials          string
	Channel           string
	Inquiry           bool
	Messages          []msgView
	Draft             *draftView
	HasUnresolvedSend bool
	EscalationSummary string
	EscalationUpset   bool
	ReplyPath         string
	DraftPath         string
	TeachPath         string
}

type msgView struct {
	Sender    string
	SenderKey string
	Body      string
	State     string
	Pills     []pillView
	TimeLabel string
	// CorrectPath and Topics are set only on Leon-sent messages that can be corrected.
	CorrectPath string
	Topics      []string
	CanSuggest  bool
}

// withSuggestRights sets CanSuggest on every message. Callers pass the same
// PermPricingWrite gate that InboxCorrectHandler enforces for action=suggest.
func withSuggestRights(v *threadView, canSuggest bool) *threadView {
	for i := range v.Messages {
		v.Messages[i].CanSuggest = canSuggest
	}
	return v
}

type pillView struct {
	Key   string
	Upset bool
}

type draftView struct {
	ID       int64
	Body     string
	Sources  []sourceChip
	SendPath string
}

type sourceChip struct {
	ID   string
	Href string
}

type stayRailView struct {
	ReservationID          int64
	ApartmentName          string
	DateRangeDisplay       string
	Nights                 int
	GuestProgress          string
	StayHref               string
	CheckInURL             string
	SameDayCheckoutBefore  bool
	SameDayCheckinAfter    bool
	CleanerIssueNote       string
	CleanerIssueReportedAt string
}

type railStep struct {
	Key      string
	Detail   string
	State    string
	StateKey string
}

var noticeKeys = map[string]string{
	"sent":           "inbox.notice.sent",
	"saved":          "inbox.notice.saved",
	"corrected":      "inbox.notice.corrected",
	"drafted":        "inbox.notice.drafted",
	"failed":         "inbox.notice.failed",
	"unavailable":    "inbox.draft.unavailable",
	"invalid":        "inbox.save.invalid",
	"conflict":       "inbox.send.conflict",
	"no_apartment":   "inbox.save.no_apartment",
	"reply_invalid":  "inbox.reply.invalid",
	"settings_saved": "inbox.settings.notice.saved",
	"card_saved":     "inbox.settings.notice.card_saved",
	"card_deleted":   "inbox.settings.notice.card_deleted",
	"journey_saved":  "inbox.settings.notice.journey_saved",

	"guide_import_queued":  "inbox.settings.notice.guide_import_queued",
	"guide_import_mock":    "inbox.settings.notice.guide_import_mock",
	"guide_import_off":     "inbox.settings.notice.guide_import_off",
	"guide_import_link":    "inbox.settings.notice.guide_import_link",
	"guide_import_busy":    "inbox.settings.notice.guide_import_busy",
	"guide_import_plan":    "inbox.settings.notice.guide_import_plan",
	"guide_import_refused": "inbox.settings.notice.guide_import_refused",
	"guide_promoted":       "inbox.settings.notice.guide_promoted",
	"guide_promote_exists": "inbox.settings.notice.guide_promote_exists",
}

var filterKeys = []struct{ Name, Label string }{
	{"needs_me", "inbox.filter.needs_me"},
	{"all", "inbox.filter.all"},
	{"inquiries", "inbox.filter.inquiries"},
}

var senderKeys = map[string]string{
	"guest": "inbox.msg.guest",
	"host":  "inbox.msg.host",
	"leon":  "inbox.msg.leon",
}

// normalizeFilter keeps only the three known filters and defaults to needs_me.
func normalizeFilter(raw string) string {
	for _, f := range filterKeys {
		if raw == f.Name {
			return raw
		}
	}
	return "needs_me"
}

func noticeKey(raw string) string {
	return noticeKeys[raw]
}

func filterLinks(current string) []filterLink {
	out := make([]filterLink, 0, len(filterKeys))
	for _, f := range filterKeys {
		out = append(out, filterLink{
			Key:     f.Label,
			Href:    "/inbox?filter=" + f.Name,
			Current: f.Name == current,
		})
	}
	return out
}

func threadRows(threads []Thread, currentID int64) []threadRow {
	out := make([]threadRow, 0, len(threads))
	for _, t := range threads {
		out = append(out, threadRow{
			Href:          threadPath(t.ID),
			Guest:         t.Guest,
			Channel:       t.Channel,
			Inquiry:       t.IsInquiry,
			NeedsHost:     t.NeedsHost,
			Current:       t.ID == currentID,
			Initials:      guestInitials(t.Guest),
			ChannelClass:  channelClass(t.Channel),
			TimeLabel:     displayTime(t.LastMessageAt),
			ApartmentName: t.ApartmentName,
			Preview:       previewText(t.LastPreview),
		})
	}
	return out
}

// buildThreadView shapes one thread for the page. The Leon draft is the newest
// sendable leon answer still in draft or approved. Unresolved sending /
// unknown_outcome messages lock new sends until confirmed.
func buildThreadView(t Thread, msgs []Message) *threadView {
	base := threadPath(t.ID)
	v := &threadView{
		ID:        t.ID,
		Guest:     t.Guest,
		Initials:  guestInitials(t.Guest),
		Channel:   t.Channel,
		Inquiry:   t.IsInquiry,
		ReplyPath: base + "/reply",
		DraftPath: base + "/draft",
		TeachPath: base + "/teach",
	}
	for _, m := range msgs {
		if m.State == "sending" || m.State == "unknown_outcome" {
			v.HasUnresolvedSend = true
		}
		// Skip empty internal escalation rows from the guest transcript; surface
		// their host summary in the calm escalation callout above the composer.
		if m.Sender == "leon" && m.State == "draft" && m.LeonKind != "" && m.LeonKind != "answer" && strings.TrimSpace(m.Body) == "" {
			if strings.TrimSpace(m.HostSummary) != "" {
				v.EscalationSummary = m.HostSummary
				v.EscalationUpset = m.Upset
			}
			continue
		}
		if isSendableDraft(m) {
			v.Draft = &draftView{
				ID:       m.ID,
				Body:     m.Body,
				Sources:  sourceChips(m.SourcesJSON),
				SendPath: base + "/send",
			}
			continue
		}
		mv := msgViewOf(m)
		if m.Sender == "leon" && m.State == "sent" {
			mv.CorrectPath = base + "/correct"
			mv.Topics = ai.LeonCorrectableGuideTopics()
		}
		v.Messages = append(v.Messages, mv)
	}
	return v
}

// isSendableDraft ensures only grounded Leon answers (never internal ask_host,
// emergency, refuse, or empty escalation rows) are offered for guest sending.
func isSendableDraft(m Message) bool {
	if m.Sender != "leon" || (m.State != "draft" && m.State != "approved") {
		return false
	}
	if m.LeonKind != "" && m.LeonKind != "answer" {
		return false
	}
	return len(strings.TrimSpace(m.Body)) > 0
}

func msgViewOf(m Message) msgView {
	v := msgView{Sender: m.Sender, SenderKey: senderKeys[m.Sender], Body: m.Body, State: m.State, TimeLabel: displayTime(m.CreatedAt)}
	if m.Sender == "" {
		v.Sender = "guest"
		v.SenderKey = senderKeys["guest"]
	}
	if m.Upset {
		v.Pills = append(v.Pills, pillView{Key: "inbox.pill.upset", Upset: true})
	}
	if m.State == "sending" || m.State == "unknown_outcome" {
		v.Pills = append(v.Pills, pillView{Key: "inbox.pill.confirming"})
	}
	if m.State == "failed" {
		v.Pills = append(v.Pills, pillView{Key: "inbox.pill.failed", Upset: true})
	}
	return v
}

func sourceChips(raw string) []sourceChip {
	ids := decodeSources(raw)
	out := make([]sourceChip, 0, len(ids))
	for _, id := range ids {
		if !validSourceID(id) {
			continue
		}
		out = append(out, sourceChip{ID: id, Href: "/guide#" + id})
	}
	return out
}

// validSourceID accepts only short alphanumeric card ids such as c12.
func validSourceID(id string) bool {
	if len(id) < 2 || len(id) > 16 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z') && !(c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

func stayRailFromDetails(sd StayDetails) *stayRailView {
	if !sd.HasStay {
		return nil
	}
	return &stayRailView{
		ReservationID:          sd.ReservationID,
		ApartmentName:          sd.ApartmentName,
		DateRangeDisplay:       sd.DateRangeDisplay,
		Nights:                 sd.Nights,
		GuestProgress:          sd.GuestProgress(),
		StayHref:               sd.StayHref,
		CheckInURL:             sd.PermanentCheckInURL,
		SameDayCheckoutBefore:  sd.SameDayCheckoutBefore,
		SameDayCheckinAfter:    sd.SameDayCheckinAfter,
		CleanerIssueNote:       sd.CleanerIssueNote,
		CleanerIssueReportedAt: sd.CleanerIssueReportedAt,
	}
}

// railSteps returns the waiting 5-step Czech compliance rail when no stay is
// selected or linked (e.g. inbox list or pre-booking Airbnb inquiry).
func railSteps() []railStep {
	keys := []string{"inbox.rail.step1", "inbox.rail.step2", "inbox.rail.step3", "inbox.rail.step4", "inbox.rail.step5"}
	out := make([]railStep, 0, len(keys))
	for _, k := range keys {
		out = append(out, railStep{Key: k, State: "todo", StateKey: "inbox.rail.todo"})
	}
	return out
}

// railStepsForStay computes the live 5-step Czech compliance rail from Postgres
// stay, guest, UbyPort, stay-fee, and TTLock/access state.
func railStepsForStay(sd StayDetails) []railStep {
	if !sd.HasStay {
		return railSteps()
	}

	// Step 1: Guest registration form (X/Y)
	step1 := railStep{Key: "inbox.rail.step1", Detail: sd.GuestProgress(), State: "todo", StateKey: "inbox.rail.todo"}
	switch sd.CheckInFormStatus() {
	case "complete":
		step1.State, step1.StateKey = "done", "inbox.rail.done"
	case "partial":
		step1.State, step1.StateKey = "attention", "inbox.rail.partial"
	default:
		if sd.IsCheckInDayOrPast {
			step1.State, step1.StateKey = "action", "inbox.rail.action"
		}
	}

	// Step 2: Identity documents checked
	step2 := railStep{Key: "inbox.rail.step2", State: "todo", StateKey: "inbox.rail.todo"}
	if sd.FilledGuests > 0 && sd.VerifiedGuests >= sd.FilledGuests {
		step2.State, step2.StateKey = "done", "inbox.rail.done"
	} else if sd.VerifiedGuests > 0 {
		step2.State, step2.StateKey = "attention", "inbox.rail.partial"
	} else if sd.FilledGuests > 0 && sd.IsCheckInDayOrPast {
		step2.State, step2.StateKey = "attention", "inbox.rail.attention"
	}

	// Step 3: UbyPort police report
	step3 := railStep{Key: "inbox.rail.step3", State: "todo", StateKey: "inbox.rail.todo"}
	switch {
	case sd.FailedGuests > 0:
		step3.State, step3.StateKey = "action", "inbox.rail.action"
	case sd.ReportableGuests > 0 && sd.ReportedGuests >= sd.ReportableGuests:
		step3.State, step3.StateKey = "done", "inbox.rail.done"
	case sd.FilledGuests > 0 && sd.ReportableGuests == 0:
		step3.State, step3.StateKey = "done", "inbox.rail.not_required"
	case sd.ReportableGuests > 0 && sd.ReportedGuests > 0:
		step3.State, step3.StateKey = "attention", "inbox.rail.partial"
	case sd.ReportableGuests > 0 && sd.IsCheckInDayOrPast:
		step3.State, step3.StateKey = "action", "inbox.rail.action"
	}

	// Step 4: Municipal stay fee recorded
	step4 := railStep{Key: "inbox.rail.step4", State: "todo", StateKey: "inbox.rail.todo"}
	switch {
	case !sd.StayFeeRequired:
		step4.State, step4.StateKey = "done", "inbox.rail.not_required"
	case sd.StayFeeRecorded:
		step4.State, step4.StateKey = "done", "inbox.rail.done"
	case sd.StayFeeCollect && sd.FilledGuests > 0:
		step4.State, step4.StateKey = "attention", "inbox.rail.attention"
	}

	// Step 5: Flat access handed over (TTLock or permanent code)
	step5 := railStep{Key: "inbox.rail.step5", State: "todo", StateKey: "inbox.rail.todo"}
	switch sd.DoorCodeState {
	case "ready", "permanent":
		step5.State, step5.StateKey = "done", "inbox.rail.done"
	case "failed":
		step5.State, step5.StateKey = "action", "inbox.rail.action"
	case "pending":
		if sd.IsCheckInDayOrPast {
			step5.State, step5.StateKey = "attention", "inbox.rail.attention"
		}
	}

	return []railStep{step1, step2, step3, step4, step5}
}

func threadPath(id int64) string {
	return "/inbox/" + strconv.FormatInt(id, 10)
}
