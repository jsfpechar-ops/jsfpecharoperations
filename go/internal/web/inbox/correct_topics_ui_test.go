package inbox

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

func TestCorrectTopicLabelsLocalized(t *testing.T) {
	var cat map[string]map[string]string
	if err := json.Unmarshal(inboxI18nJSON, &cat); err != nil {
		t.Fatalf("i18n json: %v", err)
	}
	for _, lang := range []string{"cs", "en"} {
		for _, topic := range ai.LeonCorrectableGuideTopics() {
			key := "inbox.correct.topic." + topic
			label, ok := cat[lang][key]
			if !ok || label == "" || label == key {
				t.Fatalf("%s: no localized label for %s", lang, key)
			}
		}
	}
}

func TestCorrectSuggestFollowsCanSuggest(t *testing.T) {
	msgs := []Message{{Sender: "leon", State: "sent", Body: "Wi-Fi is UbyGuest."}}
	for _, canSuggest := range []bool{false, true} {
		v := withSuggestRights(buildThreadView(Thread{ID: 1}, msgs), canSuggest)
		var correct *msgView
		for i := range v.Messages {
			if v.Messages[i].CorrectPath != "" {
				correct = &v.Messages[i]
				break
			}
		}
		if correct == nil {
			t.Fatal("no correctable Leon message in view")
		}
		if correct.CanSuggest != canSuggest {
			t.Fatalf("CanSuggest = %v, want %v", correct.CanSuggest, canSuggest)
		}
		if len(correct.Topics) != len(ai.LeonCorrectableGuideTopics()) {
			t.Fatalf("correct topics = %v, want every correctable guide topic", correct.Topics)
		}
	}
}

func TestCorrectTemplateLocalizesTopicsAndGatesSuggest(t *testing.T) {
	src, err := inboxTemplateFS.ReadFile("templates/inbox.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	if !strings.Contains(s, `<option value="{{.}}">{{t (printf "inbox.correct.topic.%s" .)}}</option>`) {
		t.Fatal("correct topic option must keep the raw key as value and localize the label")
	}
	suggest := `{{if .CanSuggest}}<button class="ui-btn ui-btn-secondary" type="submit" name="action" value="suggest" formnovalidate>{{t "inbox.correct.suggest"}}</button>{{end}}`
	if !strings.Contains(s, suggest) {
		t.Fatal("Suggest button must render only when CanSuggest is true")
	}
	if !strings.Contains(s, `name="action" value="guide">`) {
		t.Fatal("Guide submit button must stay unconditional")
	}
}
