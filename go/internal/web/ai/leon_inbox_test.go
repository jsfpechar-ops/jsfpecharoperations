package ai

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestMergeWorkspaceAndPropertyCards(t *testing.T) {
	wsWifi := LeonCard{ID: 1, Kind: "wifi", Steps: "workspace wifi"}
	propWifi := LeonCard{ID: 10, Kind: "wifi", Steps: "property wifi"}
	wsTrash := LeonCard{ID: 2, Kind: "trash", Steps: "bins on Monday"}
	propParking := LeonCard{ID: 11, Kind: "custom", Title: "Parking Tips", Steps: "street spots"}
	wsParking := LeonCard{ID: 3, Kind: "custom", Title: " parking tips ", Steps: "garage"}

	got := MergeWorkspaceAndPropertyCards([]LeonCard{wsWifi, wsTrash}, []LeonCard{propWifi})
	if len(got) != 2 || got[0].Steps != "property wifi" || got[1].Steps != "bins on Monday" {
		t.Fatalf("kind override: got %+v", got)
	}
	got = MergeWorkspaceAndPropertyCards([]LeonCard{wsParking}, []LeonCard{propParking})
	if len(got) != 1 || got[0].Steps != "street spots" {
		t.Fatalf("title override (case and trim): got %+v", got)
	}
	got = MergeWorkspaceAndPropertyCards([]LeonCard{{ID: 4, Kind: "trash"}}, []LeonCard{{ID: 5, Kind: "wifi"}})
	if len(got) != 2 {
		t.Fatalf("empty titles on built-in kinds must not conflict: got %+v", got)
	}
	if got := MergeWorkspaceAndPropertyCards([]LeonCard{wsTrash}, nil); len(got) != 1 || got[0].ID != 2 {
		t.Fatalf("workspace default inherited with no property cards: got %+v", got)
	}
}

func TestLeonInboxSystemBlocks(t *testing.T) {
	stay := InboxStayContext{
		Channel: "airbnb", CheckInDate: "2026-12-10", CheckOutDate: "2026-12-13",
		Nights: 3, GuestCount: 2, CheckInFormStatus: "submitted",
		PermanentCheckInURL: "https://ubyhost.example/c/token-4321", DoorCodeState: "4821",
		SameDayCheckoutBefore: true,
	}
	tone := WorkspaceLeonTone{Tone: "formal", CzechAddressing: "tykani", AutoReplyLevel: 1}
	blocks := LeonInboxSystemBlocks([]LeonCard{{ID: 1, Kind: "trash", Steps: "bins"}}, []LeonCard{{ID: 2, Kind: "wifi", Steps: "router"}}, "Flat A", stay, tone)
	if len(blocks) != 4 || blocks[0] != leonCharacterLive() {
		t.Fatalf("want character block first and 4 blocks, got %d", len(blocks))
	}
	if !strings.Contains(blocks[1], `<guide property="Flat A">`) || !strings.Contains(blocks[1], "[c1]") || !strings.Contains(blocks[1], "[c2]") {
		t.Fatalf("guide block missing merged cards: %s", blocks[1])
	}
	for _, want := range []string{"<stay_context>", "nights: 3", "same_day_checkout_before_checkin: true", "permanent_check_in_link: yes", "door_code: unknown"} {
		if !strings.Contains(blocks[2], want) {
			t.Errorf("stay block missing %q: %s", want, blocks[2])
		}
	}
	all := strings.Join(blocks[1:], "\n")
	for _, leak := range []string{"4821", "4321", "token-", "https://", "passport"} {
		if strings.Contains(all, leak) {
			t.Errorf("prompt leaks %q", leak)
		}
	}
	if !strings.Contains(blocks[3], `czech_addressing="tykani"`) || !strings.Contains(blocks[3], `tone="formal"`) {
		t.Errorf("tone block wrong: %s", blocks[3])
	}
	def := LeonInboxSystemBlocks(nil, nil, "Flat", InboxStayContext{}, WorkspaceLeonTone{})
	if !strings.Contains(def[3], `czech_addressing="vykani"`) || !strings.Contains(def[3], `tone="friendly"`) {
		t.Errorf("default tone block wrong: %s", def[3])
	}
	if !strings.Contains(def[2], "permanent_check_in_link: no") {
		t.Errorf("empty check-in URL must read no: %s", def[2])
	}
}

var (
	l2WifiCard     = LeonCard{ID: 1, Kind: "wifi", Steps: "Router is on the shelf"}
	l2RulesCard    = LeonCard{ID: 2, Kind: "house_rules", Steps: "No parties"}
	l2EmergencyCrd = LeonCard{ID: 3, Kind: "emergency", Steps: "Call 112"}
	l2ArrivalCode  = LeonCard{ID: 4, Kind: "checkin", Steps: "Keypad code 4821"}
	l2CustomCard   = LeonCard{ID: 5, Kind: "custom", Title: "Parking", Steps: "Street"}
	l2ArrivalClean = LeonCard{ID: 6, Kind: "parking", Steps: "Park on the street"}
	l2Cards        = []LeonCard{l2WifiCard, l2RulesCard, l2EmergencyCrd, l2ArrivalCode, l2CustomCard, l2ArrivalClean}
	l2Answer       = LeonVerdict{Kind: "answer", Text: "The router is on the shelf."}
)

type l2Case struct {
	name   string
	v      LeonVerdict
	used   []int64
	level  int
	verify func(context.Context, string) (bool, error)
	want   string
}

func TestEvaluateLevel2AutoReply(t *testing.T) {
	approve := func(context.Context, string) (bool, error) { return true, nil }
	veto := func(context.Context, string) (bool, error) { return false, nil }
	boom := func(context.Context, string) (bool, error) { return true, errors.New("model down") }
	upset := l2Answer
	upset.Upset = true
	summary := l2Answer
	summary.Summary = "Guest is asking about a late check-in"
	invalid := l2Answer
	invalid.Reason = "no_source"
	empty := LeonVerdict{Kind: "answer"}
	cases := []l2Case{
		{"level 1 draft only", l2Answer, []int64{1}, 1, approve, "level_1"},
		{"ask_host", LeonVerdict{Kind: "ask_host", Text: "x"}, []int64{1}, 2, approve, "not_answer"},
		{"refuse", LeonVerdict{Kind: "refuse", Text: "x"}, []int64{1}, 2, approve, "not_answer"},
		{"emergency kind", LeonVerdict{Kind: "emergency", Text: "x", Upset: true}, []int64{3}, 2, approve, "not_answer"},
		{"upset", upset, []int64{1}, 2, approve, "upset"},
		{"host summary", summary, []int64{1}, 2, approve, "host_summary"},
		{"validation failed", invalid, []int64{1}, 2, approve, "validation"},
		{"empty text", empty, []int64{1}, 2, approve, "validation"},
		{"no cited card", l2Answer, nil, 2, approve, "no_source"},
		{"rules topic", l2Answer, []int64{2}, 2, approve, "topic_not_safe"},
		{"emergency topic", l2Answer, []int64{3}, 2, approve, "topic_not_safe"},
		{"custom card", l2Answer, []int64{5}, 2, approve, "topic_not_safe"},
		{"unknown card id", l2Answer, []int64{99}, 2, approve, "unknown_card"},
		{"arrival with PIN", LeonVerdict{Kind: "answer", Text: "Use the keypad."}, []int64{4}, 2, approve, "arrival_code"},
		{"no verifier", l2Answer, []int64{1}, 2, nil, "no_verifier"},
		{"verifier vetoes", l2Answer, []int64{1}, 2, veto, "verifier_veto"},
		{"verifier errors", l2Answer, []int64{1}, 2, boom, "verifier_error"},
		{"wifi approved", l2Answer, []int64{1}, 2, approve, "approved"},
		{"clean arrival approved", LeonVerdict{Kind: "answer", Text: "Park on the street."}, []int64{6}, 2, approve, "approved"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			var verify func(context.Context, string) (bool, error)
			if tc.verify != nil {
				verify = func(ctx context.Context, s string) (bool, error) { calls++; return tc.verify(ctx, s) }
			}
			got := EvaluateLevel2AutoReply(context.Background(), tc.v, l2Cards, tc.used, LegacyAutonomyPolicy(tc.level), verify)
			if got.Reason != tc.want {
				t.Fatalf("reason = %q, want %q", got.Reason, tc.want)
			}
			if wantAllowed := tc.want == "approved"; got.Allowed != wantAllowed {
				t.Fatalf("allowed = %v, want %v", got.Allowed, wantAllowed)
			}
			reached := tc.want == "approved" || strings.HasPrefix(tc.want, "verifier_")
			if tc.verify != nil && (calls > 0) != reached {
				t.Fatalf("verifier calls = %d, want reached=%v", calls, reached)
			}
		})
	}
}

func TestParseDistillGuideCard(t *testing.T) {
	valid := `{"scope":"all_flats","topic":"wifi","title":"Wi-Fi password","location":"Router","steps":"Open the box\nCopy the key","watch_out":"Reset if slow"}`
	p, err := ParseDistillGuideCard([]byte(valid))
	if err != nil || p.Scope != "all_flats" || p.Topic != "wifi" || p.Title != "Wi-Fi password" || p.WatchOut != "Reset if slow" {
		t.Fatalf("valid card: %+v, %v", p, err)
	}
	bad := map[string]string{
		"malformed json": `{"scope":`,
		"bad scope":      `{"scope":"everyone","topic":"wifi","title":"t","steps":"s"}`,
		"unknown topic":  `{"scope":"this_flat","topic":"pool","title":"t","steps":"s"}`,
		"empty title":    `{"scope":"this_flat","topic":"wifi","title":"  ","steps":"s"}`,
		"empty steps":    `{"scope":"this_flat","topic":"wifi","title":"t","steps":""}`,
		"missing scope":  `{"topic":"wifi","title":"t","steps":"s"}`,
	}
	for name, raw := range bad {
		if _, err := ParseDistillGuideCard([]byte(raw)); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}
