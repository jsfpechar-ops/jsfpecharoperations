package inbox

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

// leonPolicyForm is the Leon tab of /inbox/settings.
type leonPolicyForm struct {
	Autopilot  bool
	Confidence string
	QuietStart string
	QuietEnd   string
	Matrix     []leonMatrixRow
}

// leonMatrixRow is one topic row. Locked rows are shown as text, not a select.
type leonMatrixRow struct {
	Topic    string
	LabelKey string
	Current  string
	Locked   bool
	Options  []leonSettingOption
}

type leonSettingOption struct {
	Value    string
	LabelKey string
}

var leonSettingLabelKeys = map[ai.LeonTopicSetting]string{
	ai.LeonAutoSend: "inbox.settings.setting.auto_send",
	ai.LeonSuggest:  "inbox.settings.setting.suggest",
	ai.LeonEscalate: "inbox.settings.setting.escalate",
}

var clockPattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

func newLeonPolicyForm(p ai.LeonAutonomyPolicy) leonPolicyForm {
	form := leonPolicyForm{
		Autopilot:  p.Autopilot,
		Confidence: p.Confidence,
		QuietStart: p.QuietStart,
		QuietEnd:   p.QuietEnd,
	}
	for _, topic := range ai.LeonMatrixTopics {
		row := leonMatrixRow{
			Topic:    string(topic),
			LabelKey: "inbox.settings.topic." + string(topic),
			Current:  string(p.Setting(topic)),
			Locked:   topic == ai.LeonTopicComplaints,
		}
		for _, s := range ai.LeonTopicSettings {
			row.Options = append(row.Options, leonSettingOption{Value: string(s), LabelKey: leonSettingLabelKeys[s]})
		}
		form.Matrix = append(form.Matrix, row)
	}
	return form
}

// parseLeonPolicyForm reads the Leon tab. Complaints, refunds and damage is not
// posted, so it always stays Escalate.
func parseLeonPolicyForm(r *http.Request) (ai.LeonAutonomyPolicy, bool) {
	p := ai.DefaultLeonAutonomyPolicy()
	switch strings.TrimSpace(r.PostFormValue("mode")) {
	case "autopilot":
		p.Autopilot = true
	case "suggest":
	default:
		return ai.LeonAutonomyPolicy{}, false
	}
	for _, topic := range ai.LeonMatrixTopics {
		if topic == ai.LeonTopicComplaints {
			continue
		}
		s, ok := ai.ParseLeonTopicSetting(strings.TrimSpace(r.PostFormValue("topic_" + string(topic))))
		if !ok {
			return ai.LeonAutonomyPolicy{}, false
		}
		p = p.WithTopic(topic, s)
	}
	confidence := strings.TrimSpace(r.PostFormValue("confidence"))
	if confidence != "strict" && confidence != "balanced" {
		return ai.LeonAutonomyPolicy{}, false
	}
	start := strings.TrimSpace(r.PostFormValue("quiet_start"))
	end := strings.TrimSpace(r.PostFormValue("quiet_end"))
	if !clockPattern.MatchString(start) || !clockPattern.MatchString(end) {
		return ai.LeonAutonomyPolicy{}, false
	}
	p.Confidence = confidence
	p.QuietStart = start
	p.QuietEnd = end
	return p, true
}
