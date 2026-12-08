package inbox

import "strconv"

// pageData matches the fields read by templates/inbox.tmpl. Labels are i18n keys.
type pageData struct {
	Notice  string
	Filter  string
	Filters []filterLink
	Threads []threadRow
	Active  *threadView
	Topics  []string
	Rail    []railStep
}

type filterLink struct {
	Key     string
	Href    string
	Current bool
}

type threadRow struct {
	Href      string
	Guest     string
	Channel   string
	Inquiry   bool
	NeedsHost bool
	Current   bool
}

type threadView struct {
	Guest     string
	Messages  []msgView
	Draft     *draftView
	DraftPath string
	TeachPath string
}

type msgView struct {
	Sender    string
	SenderKey string
	Body      string
	Pills     []pillView
}

type pillView struct {
	Key   string
	Upset bool
}

type draftView struct {
	ID       int64
	Body     string
	Sources  []sourceChip
	SendPath string
}

type sourceChip struct {
	ID   string
	Href string
}

type railStep struct {
	Key      string
	State    string
	StateKey string
}

var noticeKeys = map[string]string{
	"sent":         "inbox.notice.sent",
	"saved":        "inbox.notice.saved",
	"drafted":      "inbox.notice.drafted",
	"failed":       "inbox.notice.failed",
	"unavailable":  "inbox.draft.unavailable",
	"invalid":      "inbox.save.invalid",
	"conflict":     "inbox.send.conflict",
	"no_apartment": "inbox.save.no_apartment",
}

var filterKeys = []struct{ Name, Label string }{
	{"needs_me", "inbox.filter.needs_me"},
	{"all", "inbox.filter.all"},
	{"inquiries", "inbox.filter.inquiries"},
}

var senderKeys = map[string]string{
	"guest": "inbox.msg.guest",
	"host":  "inbox.msg.host",
	"leon":  "inbox.msg.leon",
}

// normalizeFilter keeps only the three known filters and defaults to needs_me.
func normalizeFilter(raw string) string {
	for _, f := range filterKeys {
		if raw == f.Name {
			return raw
		}
	}
	return "needs_me"
}

func noticeKey(raw string) string {
	return noticeKeys[raw]
}

func filterLinks(current string) []filterLink {
	out := make([]filterLink, 0, len(filterKeys))
	for _, f := range filterKeys {
		out = append(out, filterLink{
			Key:     f.Label,
			Href:    "/inbox?filter=" + f.Name,
			Current: f.Name == current,
		})
	}
	return out
}

func threadRows(threads []Thread, currentID int64) []threadRow {
	out := make([]threadRow, 0, len(threads))
	for _, t := range threads {
		out = append(out, threadRow{
			Href:      threadPath(t.ID),
			Guest:     t.Guest,
			Channel:   t.Channel,
			Inquiry:   t.IsInquiry,
			NeedsHost: t.NeedsHost,
			Current:   t.ID == currentID,
		})
	}
	return out
}

// buildThreadView shapes one thread for the page. The Leon draft is the newest
// leon message still in draft or approved.
func buildThreadView(t Thread, msgs []Message) *threadView {
	base := threadPath(t.ID)
	v := &threadView{
		Guest:     t.Guest,
		DraftPath: base + "/draft",
		TeachPath: base + "/teach",
	}
	for _, m := range msgs {
		v.Messages = append(v.Messages, msgViewOf(m))
		if isSendableDraft(m) {
			v.Draft = &draftView{
				ID:       m.ID,
				Body:     m.Body,
				Sources:  sourceChips(m.SourcesJSON),
				SendPath: base + "/send",
			}
		}
	}
	return v
}

// isSendableDraft ensures only grounded Leon answers (never internal ask_host,
// emergency, refuse, or empty escalation rows) are offered for guest sending.
func isSendableDraft(m Message) bool {
	if m.Sender != "leon" || (m.State != "draft" && m.State != "approved") {
		return false
	}
	if m.LeonKind != "" && m.LeonKind != "answer" {
		return false
	}
	return len(m.Body) > 0
}

func msgViewOf(m Message) msgView {
	v := msgView{Sender: m.Sender, SenderKey: senderKeys[m.Sender], Body: m.Body}
	if m.Sender == "" {
		v.Sender = "guest"
		v.SenderKey = senderKeys["guest"]
	}
	if m.Upset {
		v.Pills = append(v.Pills, pillView{Key: "inbox.pill.upset", Upset: true})
	}
	return v
}

func sourceChips(raw string) []sourceChip {
	ids := decodeSources(raw)
	out := make([]sourceChip, 0, len(ids))
	for _, id := range ids {
		if !validSourceID(id) {
			continue
		}
		out = append(out, sourceChip{ID: id, Href: "/guide#" + id})
	}
	return out
}

// validSourceID accepts only short alphanumeric card ids such as c12.
func validSourceID(id string) bool {
	if len(id) < 2 || len(id) > 16 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z') && !(c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// railSteps is the Stay and UbyPort compliance rail. Step states are not yet
// derived from stay data, so every step shows as waiting.
func railSteps() []railStep {
	keys := []string{"inbox.rail.step1", "inbox.rail.step2", "inbox.rail.step3", "inbox.rail.step4", "inbox.rail.step5"}
	out := make([]railStep, 0, len(keys))
	for _, k := range keys {
		out = append(out, railStep{Key: k, State: "todo", StateKey: "inbox.rail.todo"})
	}
	return out
}

func threadPath(id int64) string {
	return "/inbox/" + strconv.FormatInt(id, 10)
}
