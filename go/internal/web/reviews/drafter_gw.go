package reviews

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/aigateway"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

// GatewayDrafter generates calm, polite review replies through the Go AI Gateway.
type GatewayDrafter struct {
	GW *aigateway.Gateway
}

const reviewReplySystemPrompt = `You draft short, polite, authentic host replies to short-term rental guest reviews.
Rules:
- Reply in the same language as the guest's review (if empty, use the requested fallback language).
- Keep it under 60 words, warm and composed, no clichés, no emojis, no em dashes, plain text only.
- Thank the guest sincerely; if they raised a specific issue, acknowledge it calmly without arguing or promising refunds.
- Never invent facts, names, discounts, or policies not present in the review.`

// DraftReply asks the AI Gateway to draft a reply for rev.
func (d GatewayDrafter) DraftReply(ctx context.Context, rev Review, lang string) (string, error) {
	if d.GW == nil || !d.GW.Enabled(ai.LeonFeature) {
		return "", ErrDraftUnavailable
	}
	key := "review:" + strconv.FormatInt(rev.OwnerUserID, 10)
	user := fmt.Sprintf("Fallback language: %s\nChannel: %s\nScore: %.1f/%.0f\nGuest review:\n%s",
		lang, rev.OTAName, rev.OverallScore, rev.ScoreScale, strings.TrimSpace(rev.Content))
	resp, err := d.GW.RunTurn(ctx, aigateway.TurnRequest{
		Feature: ai.LeonFeature,
		Key:     &key,
		System:  []string{reviewReplySystemPrompt},
		Messages: []aigateway.Message{
			{Role: "user", Content: user},
		},
		MaxTokens: 200,
	})
	if err != nil {
		return "", err
	}
	out := strings.TrimSpace(resp.Text)
	if out == "" {
		return "", ErrDraftUnavailable
	}
	return out, nil
}
