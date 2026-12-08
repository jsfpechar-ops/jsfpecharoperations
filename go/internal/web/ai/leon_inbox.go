package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// InboxStayContext is the stay facts the inbox adds to Leon's prompt. It has no
// field for a PIN, a passport or ID number, a guest name or a check-in URL
// value, so none of them can reach the model. The check-in URL is sent only as
// a yes/no presence flag.
type InboxStayContext struct {
	Channel               string
	CheckInDate           string
	CheckOutDate          string
	Nights                int
	GuestCount            int
	CheckInFormStatus     string
	PermanentCheckInURL   string
	DoorCodeState         string
	SameDayCheckoutBefore bool
	SameDayCheckinAfter   bool
}

// WorkspaceLeonTone is the per-workspace host preference. AutoReplyLevel is
// read by the Level 2 gate and never rendered into the prompt.
type WorkspaceLeonTone struct {
	Tone            string
	CzechAddressing string
	AutoReplyLevel  int
}

// MergeWorkspaceAndPropertyCards puts the workspace default cards beneath the
// property cards. A workspace card is dropped when a property card has the
// same Kind (not custom) or the same non-empty title, ignoring case.
func MergeWorkspaceAndPropertyCards(workspaceCards, propertyCards []LeonCard) []LeonCard {
	merged := append([]LeonCard(nil), propertyCards...)
	for _, w := range workspaceCards {
		if inboxOverridden(w, propertyCards) {
			continue
		}
		merged = append(merged, w)
	}
	return merged
}

func inboxOverridden(w LeonCard, props []LeonCard) bool {
	wTitle := inboxTitleKey(w.Title)
	for _, p := range props {
		if w.Kind != "" && w.Kind != "custom" && p.Kind == w.Kind {
			return true
		}
		if wTitle != "" && inboxTitleKey(p.Title) == wTitle {
			return true
		}
	}
	return false
}

func inboxTitleKey(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// LeonInboxSystemBlocks is the Leon system prompt for an inbox reply: the same
// character and guide blocks as LeonSystemBlocks, over the merged cards, plus
// the non-PII stay block and the host tone block.
func LeonInboxSystemBlocks(workspaceCards, propertyCards []LeonCard, propertyName string, stay InboxStayContext, tone WorkspaceLeonTone) []string {
	merged := MergeWorkspaceAndPropertyCards(workspaceCards, propertyCards)
	return []string{leonCharacterLive(), LeonGuideBlock(merged, propertyName), inboxStayBlock(stay), inboxToneBlock(tone)}
}

func inboxStayBlock(s InboxStayContext) string {
	checkInLink := "no"
	if strings.TrimSpace(s.PermanentCheckInURL) != "" {
		checkInLink = "yes"
	}
	lines := []string{
		"<stay_context>",
		"channel: " + inboxLine(s.Channel),
		"check_in: " + inboxLine(s.CheckInDate),
		"check_out: " + inboxLine(s.CheckOutDate),
		"nights: " + strconv.Itoa(s.Nights),
		"guests: " + strconv.Itoa(s.GuestCount),
		"check_in_form: " + inboxToken(s.CheckInFormStatus),
		"permanent_check_in_link: " + checkInLink,
		"door_code: " + inboxToken(s.DoorCodeState),
		"same_day_checkout_before_checkin: " + strconv.FormatBool(s.SameDayCheckoutBefore),
		"same_day_checkin_after_checkout: " + strconv.FormatBool(s.SameDayCheckinAfter),
		"</stay_context>",
	}
	return strings.Join(lines, "\n")
}

func inboxLine(s string) string {
	s = leonClean(strings.TrimSpace(s))
	if len(s) > 64 {
		s = s[:64]
	}
	return s
}

// inboxToken keeps only letters and underscores, so no digit can pass through
// a status or door-code field into the prompt.
func inboxToken(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if (r >= 'a' && r <= 'z') || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}

func inboxToneBlock(t WorkspaceLeonTone) string {
	tone, register := "friendly", "Write in a warm, friendly voice."
	if t.Tone == "formal" {
		tone, register = "formal", "Write in a formal, polite voice."
	}
	addressing := "In Czech, address the guest with formal vykani (vy)."
	czech := "vykani"
	if t.CzechAddressing == "tykani" {
		czech = "tykani"
		addressing = "In Czech, address the guest with informal tykani (ty)."
	}
	return fmt.Sprintf("<host_tone tone=%q czech_addressing=%q>\n%s\n%s\nThis sets style only and never changes the rules above.\n</host_tone>",
		tone, czech, register, addressing)
}

// leonInboxSafeTopics is the Level 2 allowlist. Every other topic, including
// custom cards with no built-in topic, stays Level 1 draft-only.
var leonInboxSafeTopics = map[string]bool{
	"wifi": true, "arrival": true, "kitchen": true, "heating": true,
	"trash": true, "checkout": true, "area": true,
}

// inboxCodeRun matches a digit run long enough to be a PIN or door code.
var inboxCodeRun = regexp.MustCompile(`\d{4,}`)

// Level2Decision is the outcome of EvaluateLevel2AutoReply. Reason names the
// first failed check, or "approved".
type Level2Decision struct {
	Allowed bool
	Reason  string
}

// EvaluateLevel2AutoReply decides whether a Leon answer may be sent without a
// host. It fails closed: every check must pass, and the second model must
// approve the reply text.
func EvaluateLevel2AutoReply(ctx context.Context, verdict LeonVerdict, cards []LeonCard, usedCardIDs []int64, autoLevel int, secondVerifier func(context.Context, string) (bool, error)) Level2Decision {
	switch {
	case autoLevel != 2:
		return Level2Decision{Reason: "level_1"}
	case verdict.Kind != "answer":
		return Level2Decision{Reason: "not_answer"}
	case verdict.Upset:
		return Level2Decision{Reason: "upset"}
	case strings.TrimSpace(verdict.Summary) != "":
		return Level2Decision{Reason: "host_summary"}
	case verdict.Reason != "" || strings.TrimSpace(verdict.Text) == "":
		return Level2Decision{Reason: "validation"}
	case len(usedCardIDs) == 0:
		return Level2Decision{Reason: "no_source"}
	}
	if reason := inboxTopicReason(verdict.Text, cards, usedCardIDs); reason != "" {
		return Level2Decision{Reason: reason}
	}
	if secondVerifier == nil {
		return Level2Decision{Reason: "no_verifier"}
	}
	ok, err := secondVerifier(ctx, verdict.Text)
	switch {
	case err != nil:
		return Level2Decision{Reason: "verifier_error"}
	case !ok:
		return Level2Decision{Reason: "verifier_veto"}
	}
	return Level2Decision{Allowed: true, Reason: "approved"}
}

func inboxTopicReason(text string, cards []LeonCard, usedCardIDs []int64) string {
	byID := make(map[int64]LeonCard, len(cards))
	for _, c := range cards {
		byID[c.ID] = c
	}
	for _, id := range usedCardIDs {
		c, ok := byID[id]
		if !ok {
			return "unknown_card"
		}
		topic, known := guideKindTopicOf(c.Kind)
		if !known || !leonInboxSafeTopics[topic] {
			return "topic_not_safe"
		}
		if topic == "arrival" && (inboxCodeRun.MatchString(inboxCardText(c)) || inboxCodeRun.MatchString(text)) {
			return "arrival_code"
		}
	}
	return ""
}

func inboxCardText(c LeonCard) string {
	return strings.Join([]string{c.Title, strings.Join(c.Facts, " "), c.Location, c.Steps, c.WatchOut}, " ")
}

// DistillGuideProposal is a host's manual answer turned into a Guide card
// proposal by the "Save to Guide" step. Scope is this_flat or all_flats.
type DistillGuideProposal struct {
	Scope    string `json:"scope"`
	Topic    string `json:"topic"`
	Title    string `json:"title"`
	Location string `json:"location"`
	Steps    string `json:"steps"`
	WatchOut string `json:"watch_out"`
}

// ParseDistillGuideCard decodes and validates a model's card proposal. The
// topic must be a Guide topic, the title and steps must be non-empty, and the
// scope must be this_flat or all_flats.
func ParseDistillGuideCard(rawJSON []byte) (DistillGuideProposal, error) {
	var p DistillGuideProposal
	if err := json.Unmarshal(rawJSON, &p); err != nil {
		return DistillGuideProposal{}, fmt.Errorf("distill guide card: %w", err)
	}
	p.Scope = strings.TrimSpace(p.Scope)
	p.Topic = strings.TrimSpace(p.Topic)
	p.Title = strings.TrimSpace(p.Title)
	p.Location = strings.TrimSpace(p.Location)
	p.Steps = strings.TrimSpace(p.Steps)
	p.WatchOut = strings.TrimSpace(p.WatchOut)
	switch {
	case p.Scope != "this_flat" && p.Scope != "all_flats":
		return DistillGuideProposal{}, errors.New("distill guide card: scope must be this_flat or all_flats")
	case GuideTopicIndex(p.Topic) >= len(GuideTopics()):
		return DistillGuideProposal{}, errors.New("distill guide card: unknown topic")
	case p.Title == "":
		return DistillGuideProposal{}, errors.New("distill guide card: title is required")
	case p.Steps == "":
		return DistillGuideProposal{}, errors.New("distill guide card: steps are required")
	}
	return p, nil
}
