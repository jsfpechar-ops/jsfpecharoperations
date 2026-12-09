package ai

import "testing"

func TestDefaultLeonAutonomyPolicy(t *testing.T) {
	p := DefaultLeonAutonomyPolicy()
	if p.Autopilot {
		t.Fatal("default must be Suggest mode, not Autopilot")
	}
	if p.Confidence != "strict" || p.QuietStart != "22:00" || p.QuietEnd != "07:30" {
		t.Fatalf("defaults = %q %q %q", p.Confidence, p.QuietStart, p.QuietEnd)
	}
	want := map[LeonTopic]LeonTopicSetting{
		LeonTopicWifiCheckIn: LeonAutoSend,
		LeonTopicHouseRules:  LeonAutoSend,
		LeonTopicEarlyLate:   LeonSuggest,
		LeonTopicExtensions:  LeonSuggest,
		LeonTopicCleaner:     LeonSuggest,
		LeonTopicComplaints:  LeonEscalate,
	}
	for topic, setting := range want {
		if got := p.Setting(topic); got != setting {
			t.Fatalf("Setting(%s) = %s, want %s", topic, got, setting)
		}
	}
}

func TestLegacyAutonomyPolicyMapsLevel(t *testing.T) {
	if LegacyAutonomyPolicy(1).Autopilot {
		t.Fatal("level 1 must map to Suggest")
	}
	if !LegacyAutonomyPolicy(2).Autopilot {
		t.Fatal("level 2 must map to Autopilot")
	}
}

func TestComplaintsStayEscalateWhenStoredAsAutoSend(t *testing.T) {
	p := DefaultLeonAutonomyPolicy().WithTopic(LeonTopicComplaints, LeonAutoSend)
	if got := p.Setting(LeonTopicComplaints); got != LeonEscalate {
		t.Fatalf("complaints setting = %s, want escalate", got)
	}
}

func TestWithTopicCopiesAndLeavesOriginal(t *testing.T) {
	base := DefaultLeonAutonomyPolicy()
	changed := base.WithTopic(LeonTopicWifiCheckIn, LeonSuggest)
	if got := changed.Setting(LeonTopicWifiCheckIn); got != LeonSuggest {
		t.Fatalf("changed wifi = %s, want suggest", got)
	}
	if got := base.Setting(LeonTopicWifiCheckIn); got != LeonAutoSend {
		t.Fatalf("original wifi mutated to %s", got)
	}
}

func TestParseLeonTopicSetting(t *testing.T) {
	if _, ok := ParseLeonTopicSetting("auto_send"); !ok {
		t.Fatal("auto_send rejected")
	}
	if _, ok := ParseLeonTopicSetting("always"); ok {
		t.Fatal("unknown setting accepted")
	}
}

func TestUnknownTopicFailsClosed(t *testing.T) {
	p := LeonAutonomyPolicy{Autopilot: true, Topics: map[LeonTopic]LeonTopicSetting{}}
	if got := p.Setting(LeonTopicWifiCheckIn); got != LeonEscalate {
		t.Fatalf("missing topic setting = %s, want escalate", got)
	}
}

func TestTopicReasonMatrix(t *testing.T) {
	heating := LeonCard{ID: 20, Kind: "heating", Title: "Heating"}
	cards := []LeonCard{l2WifiCard, l2RulesCard, l2ArrivalCode, heating}
	with := func(topic LeonTopic, s LeonTopicSetting) LeonAutonomyPolicy {
		return DefaultLeonAutonomyPolicy().WithTopic(topic, s)
	}
	cases := []struct {
		name string
		p    LeonAutonomyPolicy
		text string
		used []int64
		want string
	}{
		{"wifi auto-send by default", DefaultLeonAutonomyPolicy(), "The router is on the shelf.", []int64{1}, ""},
		{"wifi downgraded to suggest", with(LeonTopicWifiCheckIn, LeonSuggest), "The router is on the shelf.", []int64{1}, "topic_suggest"},
		{"house rules escalated", with(LeonTopicHouseRules, LeonEscalate), "The heater is on the wall.", []int64{20}, "topic_escalate"},
		{"house rules auto-send", DefaultLeonAutonomyPolicy(), "The heater is on the wall.", []int64{20}, ""},
		{"unmapped house rules card stays not safe", DefaultLeonAutonomyPolicy(), "Shoes off at the door.", []int64{2}, "topic_not_safe"},
		{"arrival card with PIN blocked", DefaultLeonAutonomyPolicy(), "Use the keypad.", []int64{4}, "arrival_code"},
		{"door code in reply blocked", DefaultLeonAutonomyPolicy(), "The door code is 4821.", []int64{1}, "arrival_code"},
		{"keypad PIN on house rules card blocked", DefaultLeonAutonomyPolicy(), "Keypad PIN 4821", []int64{20}, "arrival_code"},
		{"code word with 4 digits blocked", DefaultLeonAutonomyPolicy(), "Your code is 8842.", []int64{1}, "arrival_code"},
		{"wifi password digits allowed", DefaultLeonAutonomyPolicy(), "The Wi-Fi password is Blue88421903.", []int64{1}, ""},
		{"tram line digits allowed", DefaultLeonAutonomyPolicy(), "Take tram 2212 from the stop.", []int64{20}, ""},
		{"short digits allowed", DefaultLeonAutonomyPolicy(), "Floor 3, door 12.", []int64{1}, ""},
		{"unknown card", DefaultLeonAutonomyPolicy(), "Park on the street.", []int64{99}, "unknown_card"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.p.TopicReason(tc.text, cards, tc.used); got != tc.want {
				t.Fatalf("TopicReason = %q, want %q", got, tc.want)
			}
		})
	}
}
