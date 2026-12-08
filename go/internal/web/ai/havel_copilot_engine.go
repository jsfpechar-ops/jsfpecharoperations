package ai

import (
	"context"
	_ "embed"
	"fmt"
	"html"
	"regexp"
	"strings"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/aigateway"
)

//go:embed havel_copilot_prompt.txt
var havelCopilotPrompt string

const (
	havelCopilotMaxRounds     = 5
	havelCopilotMaxInputChars = 3000
)

// CopilotGateway is the subset of *aigateway.Gateway Havel Copilot calls.
type CopilotGateway interface {
	Enabled(feature string) bool
	RunTurn(ctx context.Context, req aigateway.TurnRequest) (aigateway.TurnResponse, error)
	StreamTurn(ctx context.Context, req aigateway.TurnRequest, onEvent aigateway.StreamCallback) (aigateway.TurnResponse, error)
}

// CopilotEvent is emitted to the browser over SSE during one Copilot turn.
type CopilotEvent struct {
	Type      string               `json:"type"` // thread | tool_start | tool_done | delta | proposal | done | error
	ThreadID  int64                `json:"thread_id,omitempty"`
	Title     string               `json:"title,omitempty"`
	Tool      string               `json:"tool,omitempty"`
	ToolLabel string               `json:"tool_label,omitempty"`
	Delta     string               `json:"delta,omitempty"`
	ReplyHTML string               `json:"reply_html,omitempty"`
	ReplyText string               `json:"reply_text,omitempty"`
	Proposal  *HavelActionProposal `json:"proposal,omitempty"`
	Provider  string               `json:"provider,omitempty"`
	Model     string               `json:"model,omitempty"`
	Error     string               `json:"error,omitempty"`
}

// CopilotContext describes the host's current screen and active workspace entity.
type CopilotContext struct {
	Lang       string
	Device     string
	Page       string
	Path       string
	EntityKind string // "stay" | "property" | "invoice" | ""
	EntityID   *int64
	Properties []HavelProperty
	Today      time.Time
}

// BuildCopilotSystem constructs the system prompt + compact workspace context block.
func BuildCopilotSystem(hc CopilotContext) []string {
	lang := hc.Lang
	if lang != "cs" && lang != "en" && lang != "vi" {
		lang = "en"
	}
	var ctxBuf strings.Builder
	ctxBuf.WriteString("<host_context>\n")
	ctxBuf.WriteString("lang: " + lang + "\n")
	ctxBuf.WriteString("today: " + hc.Today.Format("2006-01-02") + " (" + hc.Today.Weekday().String() + ")\n")
	if hc.Device != "" {
		ctxBuf.WriteString("device: " + hc.Device + "\n")
	}
	if hc.Page != "" {
		ctxBuf.WriteString("page: " + hc.Page + "\n")
	}
	if hc.Path != "" {
		ctxBuf.WriteString("current_path: " + hc.Path + "\n")
	}
	if hc.EntityKind != "" && hc.EntityID != nil && *hc.EntityID > 0 {
		ctxBuf.WriteString(fmt.Sprintf("viewing_entity: %s #%d\n", hc.EntityKind, *hc.EntityID))
	}
	if len(hc.Properties) > 0 {
		parts := make([]string, 0, len(hc.Properties))
		for _, p := range hc.Properties {
			if p.City != "" {
				parts = append(parts, fmt.Sprintf("id %d: %s (%s)", p.ID, p.Name, p.City))
			} else {
				parts = append(parts, fmt.Sprintf("id %d: %s", p.ID, p.Name))
			}
		}
		ctxBuf.WriteString("properties: " + strings.Join(parts, "; ") + "\n")
	}
	ctxBuf.WriteString("</host_context>")
	return []string{havelCopilotPrompt, ctxBuf.String()}
}

// RunCopilotTurn executes the multi-step tool loop and streams progress + text.
func RunCopilotTurn(
	ctx context.Context,
	gw CopilotGateway,
	tc *CopilotToolContext,
	hc CopilotContext,
	history []HavelThreadMessage,
	userMessage string,
	emit func(CopilotEvent) error,
) (string, *HavelActionProposal, string, string, error) {
	if emit == nil {
		emit = func(CopilotEvent) error { return nil }
	}
	system := BuildCopilotSystem(hc)
	tools := append(HavelCopilotTools(), AgenticCopilotTools()...)

	msgs := make([]aigateway.Message, 0, len(history)+2)
	for _, m := range history {
		if strings.TrimSpace(m.Content) == "" {
			continue
		}
		switch m.Role {
		case "host":
			msgs = append(msgs, aigateway.Message{Role: "user", Content: m.Content})
		case "havel":
			msgs = append(msgs, aigateway.Message{Role: "assistant", Content: m.Content})
		}
	}
	msgs = append(msgs, aigateway.Message{Role: "user", Content: userMessage})

	var finalText strings.Builder
	var lastProvider, lastModel string

	for round := 0; round < havelCopilotMaxRounds; round++ {
		roundText := &strings.Builder{}
		req := aigateway.TurnRequest{
			Feature:   HavelFeature,
			System:    system,
			Messages:  msgs,
			Tools:     tools,
			MaxTokens: 4096,
			Stream:    true,
		}
		resp, err := gw.StreamTurn(ctx, req, func(ev aigateway.StreamEvent) error {
			if ev.Type == "delta" && ev.Delta != "" {
				roundText.WriteString(ev.Delta)
				return emit(CopilotEvent{Type: "delta", Delta: ev.Delta})
			}
			return nil
		})
		if err != nil {
			return "", tc.Proposed, lastProvider, lastModel, err
		}
		lastProvider, lastModel = resp.Provider, resp.Model

		if len(resp.ToolCalls) == 0 {
			text := strings.TrimSpace(resp.Text)
			if text == "" {
				text = strings.TrimSpace(roundText.String())
			}
			finalText.WriteString(text)
			break
		}

		// Record the assistant's tool_use turn and execute every tool server-side.
		msgs = append(msgs, aigateway.Message{
			Role:      "assistant",
			Content:   resp.Text,
			ToolCalls: resp.ToolCalls,
		})
		var results []aigateway.ToolResult
		for _, call := range resp.ToolCalls {
			label := copilotToolLabel(hc.Lang, call.Name)
			_ = emit(CopilotEvent{Type: "tool_start", Tool: call.Name, ToolLabel: label})
			res := ExecuteCopilotTool(ctx, tc, call)
			results = append(results, res)
			_ = emit(CopilotEvent{Type: "tool_done", Tool: call.Name, ToolLabel: label})
		}
		msgs = append(msgs, aigateway.Message{Role: "tool", ToolResults: results})
	}

	replyText := strings.TrimSpace(finalText.String())
	if replyText == "" && tc.Proposed != nil {
		replyText = copilotDefaultProposalReply(hc.Lang)
	}
	if replyText == "" {
		wrapText := &strings.Builder{}
		resp, err := gw.StreamTurn(ctx, aigateway.TurnRequest{
			Feature:   HavelFeature,
			System:    system,
			Messages:  msgs,
			MaxTokens: 4096,
			Stream:    true,
		}, func(ev aigateway.StreamEvent) error {
			if ev.Type == "delta" && ev.Delta != "" {
				wrapText.WriteString(ev.Delta)
				return emit(CopilotEvent{Type: "delta", Delta: ev.Delta})
			}
			return nil
		})
		if err == nil {
			lastProvider, lastModel = resp.Provider, resp.Model
			replyText = strings.TrimSpace(resp.Text)
			if replyText == "" {
				replyText = strings.TrimSpace(wrapText.String())
			}
		}
		if replyText == "" {
			replyText = copilotMaxRoundsFallback(hc.Lang)
		}
	}
	if tc.Proposed != nil {
		_ = emit(CopilotEvent{Type: "proposal", Proposal: tc.Proposed})
	}
	return replyText, tc.Proposed, lastProvider, lastModel, nil
}

func copilotDefaultProposalReply(lang string) string {
	switch lang {
	case "cs":
		return "Připravil jsem návrh níže. Zkontrolujte detaily a potvrďte, pokud souhlasí."
	case "vi":
		return "Tôi đã chuẩn bị đề xuất bên dưới. Hãy kiểm tra chi tiết và xác nhận nếu đúng."
	default:
		return "I prepared the plan below. Review the details and confirm when ready."
	}
}

func copilotMaxRoundsFallback(lang string) string {
	switch lang {
	case "cs":
		return "Nepodařilo se mi dokončit tuto žádost v dostupném počtu kroků. Zkuste ji prosím rozdělit na menší části."
	case "vi":
		return "Tôi chưa thể hoàn tất yêu cầu này trong số bước cho phép. Hãy thử chia nhỏ yêu cầu."
	default:
		return "I could not finish this request within the available steps. Please try splitting it into smaller parts."
	}
}

func copilotToolLabel(lang, name string) string {
	cs := map[string]string{
		"list_properties":                "Načítám vaše ubytování",
		"search_stays":                   "Prohledávám pobyty",
		"get_stay_detail":                "Kontroluji detail pobytu",
		"list_invoices":                  "Kontroluji faktury",
		"get_invoice_readiness":          "Ověřuji podklady pro fakturu",
		"list_cleaning":                  "Kontroluji plán úklidu",
		"get_stay_fees_summary":          "Načítám poplatky z pobytu",
		"list_alerts":                    "Kontroluji upozornění",
		"get_calendar_status":            "Kontroluji stav kalendářů",
		"get_door_codes":                 "Kontroluji kódy zámků",
		"search_guide":                   "Hledám v průvodci",
		"propose_action_plan":            "Připravuji návrh akce",
		"list_exceptions":                "Kontroluji výjimky",
		"get_zero_touch_summary":         "Načítám přehled bez zásahu",
		"check_filing_readiness":         "Ověřuji připravenost k hlášení",
		"get_daily_briefing":             "Připravuji denní přehled",
		"parse_booking_email":            "Zpracovávám e-mail s rezervací",
		"draft_guide_card_from_question": "Připravuji kartu průvodce",
		"get_trust_ladder_status":        "Kontroluji stav důvěryhodnosti",
		"list_guest_questions":           "Kontroluji dotazy hostů",
		"list_property_guide_cards":      "Načítám karty průvodce",
	}
	en := map[string]string{
		"list_properties":                "Loading properties",
		"search_stays":                   "Searching stays",
		"get_stay_detail":                "Checking stay details",
		"list_invoices":                  "Checking invoices",
		"get_invoice_readiness":          "Checking invoice readiness",
		"list_cleaning":                  "Checking cleaning schedule",
		"get_stay_fees_summary":          "Checking stay fees",
		"list_alerts":                    "Checking workspace alerts",
		"get_calendar_status":            "Checking calendar sync",
		"get_door_codes":                 "Checking door codes",
		"search_guide":                   "Searching UbyHost guide",
		"propose_action_plan":            "Preparing action plan",
		"list_exceptions":                "Checking exceptions",
		"get_zero_touch_summary":         "Loading zero-touch summary",
		"check_filing_readiness":         "Checking filing readiness",
		"get_daily_briefing":             "Preparing daily briefing",
		"parse_booking_email":            "Parsing booking email",
		"draft_guide_card_from_question": "Drafting guide card",
		"get_trust_ladder_status":        "Checking trust ladder status",
		"list_guest_questions":           "Checking guest questions",
		"list_property_guide_cards":      "Loading property guide cards",
	}
	vi := map[string]string{
		"list_properties":                "Đang tải danh sách chỗ ở",
		"search_stays":                   "Đang tìm lượt ở",
		"get_stay_detail":                "Đang kiểm tra chi tiết lượt ở",
		"list_invoices":                  "Đang kiểm tra hóa đơn",
		"get_invoice_readiness":          "Đang kiểm tra điều kiện tạo hóa đơn",
		"list_cleaning":                  "Đang kiểm tra lịch dọn dẹp",
		"get_stay_fees_summary":          "Đang kiểm tra phí lưu trú",
		"list_alerts":                    "Đang kiểm tra cảnh báo",
		"get_calendar_status":            "Đang kiểm tra đồng bộ lịch",
		"get_door_codes":                 "Đang kiểm tra mã khóa",
		"search_guide":                   "Đang tìm trong hướng dẫn",
		"propose_action_plan":            "Đang chuẩn bị đề xuất hành động",
		"list_exceptions":                "Đang kiểm tra ngoại lệ",
		"get_zero_touch_summary":         "Đang tải tóm tắt tự động",
		"check_filing_readiness":         "Đang kiểm tra điều kiện gửi hồ sơ",
		"get_daily_briefing":             "Đang chuẩn bị bản tóm tắt ngày",
		"parse_booking_email":            "Đang phân tích email đặt phòng",
		"draft_guide_card_from_question": "Đang soạn thẻ hướng dẫn",
		"get_trust_ladder_status":        "Đang kiểm tra mức độ tin cậy",
		"list_guest_questions":           "Đang kiểm tra câu hỏi của khách",
		"list_property_guide_cards":      "Đang tải thẻ hướng dẫn chỗ ở",
	}
	switch lang {
	case "cs":
		if s, ok := cs[name]; ok {
			return s
		}
	case "vi":
		if s, ok := vi[name]; ok {
			return s
		}
	}
	if s, ok := en[name]; ok {
		return s
	}
	return name
}

// ParsePathEntity infers entity kind and ID from a host workspace URL path.
func ParsePathEntity(path string) (string, *int64) {
	p := strings.TrimSpace(path)
	if idx := strings.IndexByte(p, '?'); idx >= 0 {
		p = p[:idx]
	}
	parts := strings.Split(strings.Trim(p, "/"), "/")
	if len(parts) < 2 {
		return "", nil
	}
	var id int64
	if _, err := fmt.Sscanf(parts[1], "%d", &id); err != nil || id <= 0 {
		return "", nil
	}
	switch parts[0] {
	case "reservations", "stays":
		return "stay", &id
	case "apartments", "properties":
		return "property", &id
	case "invoices":
		return "invoice", &id
	}
	return "", nil
}

// --- Safe Markdown Renderer (strictly HTML-escaped, zero raw HTML) ----------

var (
	mdBoldRE = regexp.MustCompile(`\*\*([^*\n]+)\*\*`)
	mdCodeRE = regexp.MustCompile("`([^`\n]+)`")
	mdOLRE   = regexp.MustCompile(`^\d{1,2}\.\s+(.*)$`)
	mdULRE   = regexp.MustCompile(`^[-*]\s+(.*)$`)
)

// RenderHavelMarkdown renders plain text with a tiny safe subset of markdown
// (**bold**, `code`, bullet lists, numbered lists) into escaped HTML.
func RenderHavelMarkdown(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var out strings.Builder
	var listTag string
	closeList := func() {
		if listTag != "" {
			out.WriteString("</" + listTag + ">")
			listTag = ""
		}
	}
	inline := func(s string) string {
		esc := html.EscapeString(s)
		esc = mdCodeRE.ReplaceAllString(esc, "<code>$1</code>")
		esc = mdBoldRE.ReplaceAllString(esc, "<strong>$1</strong>")
		return esc
	}
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			closeList()
			continue
		}
		if m := mdOLRE.FindStringSubmatch(line); m != nil {
			if listTag != "ol" {
				closeList()
				listTag = "ol"
				out.WriteString("<ol>")
			}
			out.WriteString("<li>" + inline(m[1]) + "</li>")
			continue
		}
		if m := mdULRE.FindStringSubmatch(line); m != nil {
			if listTag != "ul" {
				closeList()
				listTag = "ul"
				out.WriteString("<ul>")
			}
			out.WriteString("<li>" + inline(m[1]) + "</li>")
			continue
		}
		closeList()
		out.WriteString("<p>" + inline(line) + "</p>")
	}
	closeList()
	return out.String()
}
