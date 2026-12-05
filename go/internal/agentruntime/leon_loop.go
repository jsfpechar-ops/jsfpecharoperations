package agentruntime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type GuideCardDraft struct {
	CardID       int64  `json:"card_id"`
	ApartmentID  int64  `json:"apartment_id"`
	PropertyName string `json:"property_name"`
	QuestionID   int64  `json:"question_id"`
	Topic        string `json:"topic"`
	Kind         string `json:"kind"`
	Title        string `json:"title"`
	Steps        string `json:"steps"`
	State        string `json:"state"`
	Source       string `json:"source"`
	URL          string `json:"url"`
}

func BuildGuideCardDraft(questionSummary, answerHint string) GuideCardDraft {
	summary := strings.TrimSpace(questionSummary)
	hint := strings.TrimSpace(answerHint)
	topic := inferGuideTopic(strings.ToLower(summary))

	title := truncateRunes(summary, 80)
	if title == "" {
		title = "Guest question"
	}
	steps := truncateRunes(hint, 800)
	if steps == "" {
		steps = "Host to confirm answer for: " + title
	}
	return GuideCardDraft{
		Topic:  topic,
		Kind:   topic,
		Title:  title,
		Steps:  steps,
		State:  "check",
		Source: "guest_question",
	}
}

func inferGuideTopic(lower string) string {
	switch {
	case containsAnyKeyword(lower, "wifi", "wi-fi", "internet", "heslo"):
		return "wifi"
	case containsAnyKeyword(lower, "check-in", "checkin", "key", "lock", "code", "pin", "klíč", "zámek"):
		return "checkin"
	case containsAnyKeyword(lower, "park", "garage", "car", "auto"):
		return "parking"
	case containsAnyKeyword(lower, "check-out", "checkout", "odjezd", "luggage", "bag"):
		return "checkout"
	case containsAnyKeyword(lower, "quiet", "smoke", "pet", "trash", "rule", "odpad", "pravidl"):
		return "house_rules"
	default:
		return "custom"
	}
}

func containsAnyKeyword(s string, keywords ...string) bool {
	for _, k := range keywords {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}

func DraftGuideCardFromQuestion(ctx context.Context, pool *pgxpool.Pool, ownerID, questionID int64, answerHint string, now time.Time) (GuideCardDraft, error) {
	if pool == nil {
		return GuideCardDraft{}, errors.New("database pool is required")
	}
	if ownerID <= 0 || questionID <= 0 {
		return GuideCardDraft{}, errors.New("owner and question id are required")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	var aptID int64
	var aptName, summary, answer string
	err := pool.QueryRow(ctx, `SELECT q.apartment_id, a.internal_name, COALESCE(q.summary, ''), COALESCE(q.answer, '')
FROM guest_question q
JOIN apartment a ON a.id = q.apartment_id
WHERE q.id = $1 AND a.owner_user_id = $2`, questionID, ownerID).Scan(&aptID, &aptName, &summary, &answer)
	if errors.Is(err, pgx.ErrNoRows) {
		return GuideCardDraft{}, errors.New("guest question not found")
	}
	if err != nil {
		return GuideCardDraft{}, err
	}

	if strings.TrimSpace(answerHint) == "" && answer != "" {
		answerHint = answer
	}
	draft := BuildGuideCardDraft(summary, answerHint)

	ts := now.UTC().Format("2006-01-02T15:04:05+00:00")
	var cardID int64
	err = pool.QueryRow(ctx, `INSERT INTO guide_item (
    apartment_id, topic, kind, title, location, steps, watch_out, video_url,
    visibility, state, source, sort_order, created_at, updated_at
) VALUES ($1, $2, $3, $4, '', $5, '', '', 'booked', 'check', 'guest_question', 900, $6, $6)
RETURNING id`, aptID, draft.Topic, draft.Kind, draft.Title, draft.Steps, ts).Scan(&cardID)
	if err != nil {
		return GuideCardDraft{}, err
	}

	_, err = pool.Exec(ctx, `INSERT INTO audit (at, actor, action, detail, owner_user_id)
VALUES ($1, 'havel', 'leon_guide_card_drafted', $2, $3)`,
		ts, fmt.Sprintf("question=%d card=%d property=%d", questionID, cardID, aptID), ownerID)
	if err != nil {
		return GuideCardDraft{}, err
	}

	draft.CardID = cardID
	draft.ApartmentID = aptID
	draft.PropertyName = aptName
	draft.QuestionID = questionID
	draft.URL = fmt.Sprintf("/apartments/%d/leon", aptID)
	return draft, nil
}
