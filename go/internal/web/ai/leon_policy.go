package ai

import (
	"strconv"
	"strings"
	"time"
)

// LeonTopic is one row of the host-facing Leon autonomy matrix.
type LeonTopic string

const (
	LeonTopicWifiCheckIn LeonTopic = "wifi_checkin"
	LeonTopicHouseRules  LeonTopic = "house_rules"
	LeonTopicEarlyLate   LeonTopic = "early_late"
	LeonTopicExtensions  LeonTopic = "extensions_pricing"
	LeonTopicCleaner     LeonTopic = "cleaner_maintenance"
	LeonTopicComplaints  LeonTopic = "complaints_refunds"
)

// LeonMatrixTopics lists the six matrix rows in display order.
var LeonMatrixTopics = []LeonTopic{
	LeonTopicWifiCheckIn, LeonTopicHouseRules, LeonTopicEarlyLate,
	LeonTopicExtensions, LeonTopicCleaner, LeonTopicComplaints,
}

// LeonTopicSetting is what Leon does with a topic while Autopilot is on.
type LeonTopicSetting string

const (
	LeonAutoSend LeonTopicSetting = "auto_send"
	LeonSuggest  LeonTopicSetting = "suggest"
	LeonEscalate LeonTopicSetting = "escalate"
)

// LeonTopicSettings lists the choices a host can make for a topic.
var LeonTopicSettings = []LeonTopicSetting{LeonAutoSend, LeonSuggest, LeonEscalate}

// ParseLeonTopicSetting accepts only a known setting value.
func ParseLeonTopicSetting(raw string) (LeonTopicSetting, bool) {
	for _, s := range LeonTopicSettings {
		if string(s) == raw {
			return s, true
		}
	}
	return "", false
}

// LeonAutonomyPolicy is Leon's effective configuration for one scope. Autopilot
// false is Suggest mode: Leon drafts and the host sends. Confidence is "strict"
// or "balanced". Quiet hours are "HH:MM" Prague local time.
type LeonAutonomyPolicy struct {
	Autopilot  bool
	Topics     map[LeonTopic]LeonTopicSetting
	Confidence string
	QuietStart string
	QuietEnd   string
}

// DefaultLeonAutonomyPolicy is Suggest mode with the matrix defaults. The two
// Auto-send rows are the topics the inbox already answered without a host.
func DefaultLeonAutonomyPolicy() LeonAutonomyPolicy {
	return LeonAutonomyPolicy{
		Topics: map[LeonTopic]LeonTopicSetting{
			LeonTopicWifiCheckIn: LeonAutoSend,
			LeonTopicHouseRules:  LeonAutoSend,
			LeonTopicEarlyLate:   LeonSuggest,
			LeonTopicExtensions:  LeonSuggest,
			LeonTopicCleaner:     LeonSuggest,
			LeonTopicComplaints:  LeonEscalate,
		},
		Confidence: "strict",
		QuietStart: "22:00",
		QuietEnd:   "07:30",
	}
}

// LegacyAutonomyPolicy turns the workspace auto_reply_level (1 or 2) into a policy.
// It is the fallback when no leon_autonomy_policy row exists.
func LegacyAutonomyPolicy(level int) LeonAutonomyPolicy {
	p := DefaultLeonAutonomyPolicy()
	p.Autopilot = level == 2
	return p
}

// Setting returns the effective setting for a topic. Complaints, refunds and
// damage stay on Escalate whatever is stored.
func (p LeonAutonomyPolicy) Setting(t LeonTopic) LeonTopicSetting {
	if t == LeonTopicComplaints {
		return LeonEscalate
	}
	if s, ok := p.Topics[t]; ok {
		return s
	}
	return LeonEscalate
}

// WithTopic returns a copy with one topic changed. The complaints lock still applies.
func (p LeonAutonomyPolicy) WithTopic(t LeonTopic, s LeonTopicSetting) LeonAutonomyPolicy {
	out := p
	out.Topics = make(map[LeonTopic]LeonTopicSetting, len(p.Topics)+1)
	for k, v := range p.Topics {
		out.Topics[k] = v
	}
	if t != LeonTopicComplaints {
		out.Topics[t] = s
	}
	return out
}

// guideTopicLeon maps the Guide topics Leon may answer from to a matrix row.
// A Guide topic missing here has no Auto-send path.
var guideTopicLeon = map[string]LeonTopic{
	"wifi":     LeonTopicWifiCheckIn,
	"arrival":  LeonTopicWifiCheckIn,
	"kitchen":  LeonTopicHouseRules,
	"heating":  LeonTopicHouseRules,
	"trash":    LeonTopicHouseRules,
	"checkout": LeonTopicHouseRules,
	"area":     LeonTopicHouseRules,
}

// LeonTopicForGuide returns the matrix row a Guide topic answers under.
func LeonTopicForGuide(guideTopic string) (LeonTopic, bool) {
	t, ok := guideTopicLeon[guideTopic]
	return t, ok
}

// LeonCorrectableGuideTopics lists the Guide topics in guest order that map to
// a Leon autonomy matrix row and can be taught or downgraded from the inbox.
func LeonCorrectableGuideTopics() []string {
	var out []string
	for _, topic := range guideTopics {
		if _, ok := guideTopicLeon[topic]; ok {
			out = append(out, topic)
		}
	}
	return out
}

// leonAccessTerms mark a reply as touching entry codes, locks or access. Matching
// is a case-insensitive substring test, so Czech word stems are covered.
var leonAccessTerms = []string{
	"pin", "code", "kód", "kod", "keypad", "lock", "key", "door", "access",
	"zámek", "zamek", "klíč", "klic", "dveř", "vchod", "vstup", "přístup", "pristup",
	"schránk", "schrank",
}

// leonUncertainPhrases catch hedging in strict confidence mode so uncertain
// replies downgrade cleanly to Suggest instead of auto-sending.
var leonUncertainPhrases = []string{
	"not sure", "unsure", "maybe", "probably", "might be",
	"check with the host", "confirm with the host",
	"nejsem si jist", "možná", "pravděpodobně", "zeptejte se hostitele",
}

func leonUncertainReply(text string) bool {
	lower := strings.ToLower(text)
	for _, phrase := range leonUncertainPhrases {
		if strings.Contains(lower, phrase) {
			return true
		}
	}
	return false
}

// InQuietHours reports whether now (converted to Europe/Prague local time) falls
// inside the policy's quiet-hours window [QuietStart, QuietEnd). Emergencies
// always bypass quiet hours in the caller.
func (p LeonAutonomyPolicy) InQuietHours(now time.Time) bool {
	startMin, okStart := parseClockMinutes(p.QuietStart)
	endMin, okEnd := parseClockMinutes(p.QuietEnd)
	if !okStart || !okEnd || startMin == endMin {
		return false
	}
	loc, err := time.LoadLocation("Europe/Prague")
	if err != nil {
		loc = time.UTC
	}
	local := now.In(loc)
	cur := local.Hour()*60 + local.Minute()
	if startMin < endMin {
		return cur >= startMin && cur < endMin
	}
	return cur >= startMin || cur < endMin
}

func parseClockMinutes(raw string) (int, bool) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) != 2 || len(parts[0]) != 2 || len(parts[1]) != 2 {
		return 0, false
	}
	h, errH := strconv.Atoi(parts[0])
	m, errM := strconv.Atoi(parts[1])
	if errH != nil || errM != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

func leonAccessTerm(text string) bool {
	lower := strings.ToLower(text)
	for _, term := range leonAccessTerms {
		if strings.Contains(lower, term) {
			return true
		}
	}
	return false
}

// TopicReason returns "" when the reply text and every cited card pass the
// policy, or the first failed reason. A digit run of 4 or more is blocked when
// the reply or a cited arrival card touches access, so a raw PIN or door code
// never reaches an OTA chat. Other numbers, such as tram lines or Wi-Fi
// passwords, pass.
func (p LeonAutonomyPolicy) TopicReason(text string, cards []LeonCard, usedCardIDs []int64) string {
	byID := make(map[int64]LeonCard, len(cards))
	for _, c := range cards {
		byID[c.ID] = c
	}
	access := leonAccessTerm(text)
	for _, id := range usedCardIDs {
		c, ok := byID[id]
		if !ok {
			return "unknown_card"
		}
		guideTopic, known := guideKindTopicOf(c.Kind)
		topic, mapped := guideTopicLeon[guideTopic]
		if !known || !mapped {
			return "topic_not_safe"
		}
		switch p.Setting(topic) {
		case LeonSuggest:
			return "topic_suggest"
		case LeonEscalate:
			return "topic_escalate"
		}
		if guideTopic == "arrival" {
			access = true
			if inboxCodeRun.MatchString(inboxCardText(c)) {
				return "arrival_code"
			}
		}
	}
	if access && inboxCodeRun.MatchString(text) {
		return "arrival_code"
	}
	return ""
}
