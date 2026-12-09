package ai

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

// LeonTopicSetting is what Leon does with a topic while Autopilot is on.
type LeonTopicSetting string

const (
	LeonAutoSend LeonTopicSetting = "auto_send"
	LeonSuggest  LeonTopicSetting = "suggest"
	LeonEscalate LeonTopicSetting = "escalate"
)

// LeonAutonomyPolicy is Leon's effective configuration for one scope. Autopilot
// false is Suggest mode: Leon drafts and the host sends.
type LeonAutonomyPolicy struct {
	Autopilot bool
	Topics    map[LeonTopic]LeonTopicSetting
}

// DefaultLeonAutonomyPolicy is Suggest mode with the matrix defaults. The two
// Auto-send rows are the topics the inbox already answered without a host.
func DefaultLeonAutonomyPolicy() LeonAutonomyPolicy {
	return LeonAutonomyPolicy{Topics: map[LeonTopic]LeonTopicSetting{
		LeonTopicWifiCheckIn: LeonAutoSend,
		LeonTopicHouseRules:  LeonAutoSend,
		LeonTopicEarlyLate:   LeonSuggest,
		LeonTopicExtensions:  LeonSuggest,
		LeonTopicCleaner:     LeonSuggest,
		LeonTopicComplaints:  LeonEscalate,
	}}
}

// LegacyAutonomyPolicy turns the workspace auto_reply_level (1 or 2) into a policy.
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

// TopicReason returns "" when the reply text and every cited card pass the
// policy, or the first failed reason. Any digit run of 4 or more in the reply
// text blocks the send, so no raw PIN or door code reaches an OTA chat.
func (p LeonAutonomyPolicy) TopicReason(text string, cards []LeonCard, usedCardIDs []int64) string {
	if inboxCodeRun.MatchString(text) {
		return "arrival_code"
	}
	byID := make(map[int64]LeonCard, len(cards))
	for _, c := range cards {
		byID[c.ID] = c
	}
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
		if guideTopic == "arrival" && inboxCodeRun.MatchString(inboxCardText(c)) {
			return "arrival_code"
		}
	}
	return ""
}
