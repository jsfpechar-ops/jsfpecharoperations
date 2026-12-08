package reviews

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

type pageData struct {
	Tab           string
	Notice        string
	NeedsPath     string
	PublishedPath string
	Items         []itemView
}

type itemView struct {
	ID         int64
	Channel    string
	Reviewer   string
	Score      string
	ReceivedAt string
	Content    string
	Low        bool
	Scores     []scoreView
	StayPath   string
	IsReplied  bool
	DraftReply string
	ReplyText  string
	DraftPath  string
	ReplyPath  string
}

type scoreView struct {
	Label string
	Value string
}

func toView(rv Review) itemView {
	v := itemView{
		ID:         rv.ID,
		Channel:    rv.OTAName,
		Reviewer:   rv.ReviewerName,
		Score:      formatScore(rv.OverallScore, rv.ScoreScale),
		ReceivedAt: displayStamp(rv.ReceivedAt),
		Content:    rv.Content,
		Low:        IsLowReview(rv.OverallScore, rv.ScoreScale),
		Scores:     scoreViews(rv.ScoresJSON),
		IsReplied:  rv.IsReplied,
		DraftReply: rv.DraftReply,
		ReplyText:  rv.ReplyText,
		DraftPath:  fmt.Sprintf("/reviews/%d/draft", rv.ID),
		ReplyPath:  fmt.Sprintf("/reviews/%d/reply", rv.ID),
	}
	if rv.ReservationID > 0 {
		v.StayPath = fmt.Sprintf("/reservations/%d", rv.ReservationID)
	}
	return v
}

func formatScore(score, scale float64) string {
	return strconv.FormatFloat(score, 'f', 1, 64) + " / " + strconv.FormatFloat(scale, 'f', 0, 64)
}

func displayStamp(s string) string {
	s = strings.Replace(s, "T", " ", 1)
	if len(s) > 16 {
		s = s[:16]
	}
	return s
}

// scoreViews turns the stored category map into a sorted list. Bad JSON yields no rows.
func scoreViews(raw string) []scoreView {
	var m map[string]float64
	if err := json.Unmarshal([]byte(raw), &m); err != nil || len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]scoreView, 0, len(keys))
	for _, k := range keys {
		out = append(out, scoreView{Label: k, Value: strconv.FormatFloat(m[k], 'f', 1, 64)})
	}
	return out
}
