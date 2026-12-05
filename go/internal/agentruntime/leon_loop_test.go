package agentruntime

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestBuildGuideCardDraftTopics(t *testing.T) {
	cases := []struct {
		summary string
		want    string
	}{
		{"Where is the WiFi password?", "wifi"},
		{"Jak zjistím heslo?", "wifi"},
		{"How do I get the key code?", "checkin"},
		{"Where can I park?", "parking"},
		{"What time is checkout?", "checkout"},
		{"Are pets allowed?", "house_rules"},
		{"How far is the beach?", "custom"},
		{"wifi and key together", "wifi"},
	}
	for _, c := range cases {
		got := BuildGuideCardDraft(c.summary, "answer")
		if got.Topic != c.want || got.Kind != c.want {
			t.Errorf("summary %q: topic=%q kind=%q, want %q", c.summary, got.Topic, got.Kind, c.want)
		}
		if got.State != "check" || got.Source != "guest_question" {
			t.Errorf("summary %q: state=%q source=%q", c.summary, got.State, got.Source)
		}
	}
}

func TestBuildGuideCardDraftTitleTruncation(t *testing.T) {
	long := strings.Repeat("a", 100)
	got := BuildGuideCardDraft(long, "")
	if n := utf8.RuneCountInString(got.Title); n != 80 {
		t.Fatalf("title rune count = %d, want 80", n)
	}
	if !strings.HasSuffix(got.Title, "…") {
		t.Errorf("truncated title should end with ellipsis: %q", got.Title)
	}
}

func TestBuildGuideCardDraftStepsPlaceholder(t *testing.T) {
	got := BuildGuideCardDraft("", "   ")
	if got.Title != "Guest question" {
		t.Errorf("empty summary title = %q", got.Title)
	}
	want := "Host to confirm answer for: Guest question"
	if got.Steps != want {
		t.Errorf("steps = %q, want %q", got.Steps, want)
	}
}

func TestDraftGuideCardFromQuestionRequiresPool(t *testing.T) {
	_, err := DraftGuideCardFromQuestion(context.Background(), nil, 1, 1, "", time.Time{})
	if err == nil {
		t.Fatal("expected error for nil pool")
	}
}
