package ai

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/aigateway"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
)

// HavelCopilotRoutes returns the streaming, thread-management, and action-plan
// execution endpoints for Havel Copilot.
func HavelCopilotRoutes(d HavelDeps, gw CopilotGateway) []HavelRoute {
	h := copilotHandlers{deps: d, gw: gw}
	return []HavelRoute{
		{"POST /havel/stream", "/havel/stream", h.streamHandler},
		{"GET /havel/threads", "/havel/threads", h.listThreadsHandler},
		{"GET /havel/threads/{id}", "/havel/threads/{id}", h.getThreadHandler},
		{"DELETE /havel/threads/{id}", "/havel/threads/{id}", h.deleteThreadHandler},
		{"POST /havel/actions/{id}/confirm", "/havel/actions/{id}/confirm", h.confirmActionHandler},
		{"POST /havel/actions/{id}/cancel", "/havel/actions/{id}/cancel", h.cancelActionHandler},
	}
}

type copilotHandlers struct {
	deps HavelDeps
	gw   CopilotGateway
}

func (h copilotHandlers) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (h copilotHandlers) streamHandler(w http.ResponseWriter, r *http.Request) {
	c := h.deps.enter(w, r)
	if c == nil {
		return
	}
	ctx := r.Context()
	uid := c.h.Account.ID

	var body struct {
		Message    string `json:"message"`
		ThreadID   int64  `json:"thread_id"`
		Page       string `json:"page"`
		Path       string `json:"path"`
		Device     string `json:"device"`
		EntityKind string `json:"entity_kind"`
		EntityID   *int64 `json:"entity_id"`
	}
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "application/json") {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
			h.writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
			return
		}
	} else {
		body.Message = c.form("message")
		body.Page = c.form("page")
		body.Path = c.form("return_to")
		body.Device = c.form("device")
		if tid, err := strconv.ParseInt(c.form("thread_id"), 10, 64); err == nil {
			body.ThreadID = tid
		}
	}

	msg := strings.TrimSpace(body.Message)
	if msg == "" {
		h.writeJSON(w, http.StatusBadRequest, map[string]any{"error": "empty_message"})
		return
	}
	if len([]rune(msg)) > havelCopilotMaxInputChars {
		h.writeJSON(w, http.StatusBadRequest, map[string]any{"error": "message_too_long"})
		return
	}

	// Feature + rate-limit gate.
	state, err := c.state(ctx)
	if err != nil {
		h.writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "server_error"})
		return
	}
	if state != "" || h.gw == nil || !h.gw.Enabled(HavelFeature) {
		msgKey := "havel.off"
		if state != "" {
			msgKey = "havel." + state
		}
		h.writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": state, "message": c.t(msgKey, nil)})
		return
	}

	// Infer entity from current URL path if client did not send explicit entity.
	entityKind, entityID := body.EntityKind, body.EntityID
	if entityKind == "" && body.Path != "" {
		entityKind, entityID = ParsePathEntity(body.Path)
	}

	store := CopilotStore{Pool: h.deps.Pool}
	var threadID int64
	var threadTitle string
	var history []HavelThreadMessage

	if store.Available(ctx) {
		_ = store.PurgeExpired(ctx, c.at)
		if body.ThreadID > 0 {
			if th, err := store.GetThread(ctx, uid, body.ThreadID, c.at); err == nil && th != nil {
				threadID = th.ID
				threadTitle = th.Title
				history, _ = store.ListMessages(ctx, uid, th.ID, 24)
			}
		}
		if threadID == 0 {
			th, err := store.CreateThread(ctx, uid, msg, body.Page, entityKind, entityID, c.at)
			if err == nil {
				threadID = th.ID
				threadTitle = th.Title
			}
		}
		if threadID > 0 {
			_, _ = store.AppendMessage(ctx, uid, threadID, "host", msg, nil, c.at)
		}
	}

	props, _ := c.properties(ctx)
	var threadPtr *int64
	if threadID > 0 {
		threadPtr = &threadID
	}

	tc := &CopilotToolContext{
		Pool:       h.deps.Pool,
		OwnerID:    uid,
		Lang:       c.lang,
		Today:      c.today(),
		Now:        c.at,
		PublicBase: hostweb.PublicBase(c.env.Getenv),
		ThreadID:   threadPtr,
		Store:      store,
	}
	hc := CopilotContext{
		Lang:       c.lang,
		Device:     body.Device,
		Page:       body.Page,
		Path:       HavelSafeLocalPath(body.Path, "/"),
		EntityKind: entityKind,
		EntityID:   entityID,
		Properties: props,
		Today:      c.today(),
	}

	// Start SSE response.
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	flusher, _ := w.(http.Flusher)

	sendSSE := func(ev CopilotEvent) error {
		raw, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", raw); err != nil {
			return err
		}
		if flusher != nil {
			flusher.Flush()
		}
		return nil
	}

	if threadID > 0 {
		_ = sendSSE(CopilotEvent{Type: "thread", ThreadID: threadID, Title: threadTitle})
	}

	replyText, proposal, prov, model, err := RunCopilotTurn(ctx, h.gw, tc, hc, history, msg, sendSSE)
	if err != nil {
		ge := aigateway.AsError(err)
		errMsg := c.t("havel.error", nil)
		if ge != nil && ge.Budget {
			if ge.Reason == "month" {
				errMsg = c.t("havel.off", nil)
			} else {
				errMsg = c.t("havel.resting", nil)
			}
		} else if ge != nil && ge.Disabled {
			errMsg = c.t("havel.off", nil)
		}
		_ = sendSSE(CopilotEvent{Type: "error", Error: errMsg})
		return
	}

	_ = c.store.RecordMessage(ctx, uid, c.at)
	_ = c.store.RecordStat(ctx, "answer", c.today())

	if store.Available(ctx) && threadID > 0 && (strings.TrimSpace(replyText) != "" || proposal != nil) {
		meta := map[string]any{"provider": prov, "model": model}
		if proposal != nil {
			meta["proposal_id"] = proposal.ID
		}
		_, _ = store.AppendMessage(ctx, uid, threadID, "havel", replyText, meta, c.at)
	}

	_ = sendSSE(CopilotEvent{
		Type:      "done",
		ThreadID:  threadID,
		ReplyText: replyText,
		ReplyHTML: RenderHavelMarkdown(replyText),
		Proposal:  proposal,
		Provider:  prov,
		Model:     model,
	})
}

func (h copilotHandlers) listThreadsHandler(w http.ResponseWriter, r *http.Request) {
	c := h.deps.enter(w, r)
	if c == nil {
		return
	}
	store := CopilotStore{Pool: h.deps.Pool}
	threads, err := store.ListThreads(r.Context(), c.h.Account.ID, c.at)
	if err != nil {
		h.writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"threads": threads})
}

func (h copilotHandlers) getThreadHandler(w http.ResponseWriter, r *http.Request) {
	c := h.deps.enter(w, r)
	if c == nil {
		return
	}
	tid, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || tid <= 0 {
		h.writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_id"})
		return
	}
	store := CopilotStore{Pool: h.deps.Pool}
	th, err := store.GetThread(r.Context(), c.h.Account.ID, tid, c.at)
	if err != nil {
		h.writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	if th == nil {
		h.writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	msgs, err := store.ListMessages(r.Context(), c.h.Account.ID, tid, 60)
	if err != nil {
		h.writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	// Attach HTML + any linked proposals for rich rendering.
	outMsgs := make([]map[string]any, 0, len(msgs))
	for _, m := range msgs {
		item := map[string]any{
			"id":         m.ID,
			"role":       m.Role,
			"content":    m.Content,
			"html":       RenderHavelMarkdown(m.Content),
			"created_at": m.CreatedAt,
		}
		if pid, ok := m.Meta["proposal_id"].(string); ok && pid != "" {
			if prop, _ := store.GetProposal(r.Context(), c.h.Account.ID, pid); prop != nil {
				item["proposal"] = prop
			}
		}
		outMsgs = append(outMsgs, item)
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"thread": th, "messages": outMsgs})
}

func (h copilotHandlers) deleteThreadHandler(w http.ResponseWriter, r *http.Request) {
	c := h.deps.enter(w, r)
	if c == nil {
		return
	}
	tid, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || tid <= 0 {
		h.writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_id"})
		return
	}
	store := CopilotStore{Pool: h.deps.Pool}
	deleted, err := store.DeleteThread(r.Context(), c.h.Account.ID, tid)
	if err != nil {
		h.writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}

func (h copilotHandlers) confirmActionHandler(w http.ResponseWriter, r *http.Request) {
	c := h.deps.enter(w, r)
	if c == nil {
		return
	}
	pid := strings.TrimSpace(r.PathValue("id"))
	if pid == "" {
		h.writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_id"})
		return
	}
	overrides := map[string]string{}
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "application/json") {
		var payload struct {
			Overrides map[string]string `json:"overrides"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&payload)
		if payload.Overrides != nil {
			overrides = payload.Overrides
		}
	} else {
		_ = r.ParseForm()
		for k, vals := range r.PostForm {
			if len(vals) > 0 {
				overrides[k] = vals[0]
			}
		}
	}

	store := CopilotStore{Pool: h.deps.Pool}
	proposal, err := store.ClaimProposal(r.Context(), c.h.Account.ID, pid, c.at)
	if err != nil {
		h.writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "claim_failed"})
		return
	}
	if proposal == nil {
		h.writeJSON(w, http.StatusConflict, map[string]any{"error": "proposal_expired_or_used"})
		return
	}

	results, navTo, allOK := ExecuteActionProposal(
		r.Context(), h.deps.Pool, c.h.Account.ID, proposal, overrides,
		hostweb.PublicBase(c.env.Getenv), c.at,
	)
	finalStatus := "confirmed"
	if !allOK {
		finalStatus = "failed"
	}
	_ = store.FinishProposal(r.Context(), c.h.Account.ID, pid, finalStatus, results, navTo)

	h.writeJSON(w, http.StatusOK, map[string]any{
		"ok":          allOK,
		"status":      finalStatus,
		"proposal_id": pid,
		"results":     results,
		"navigate_to": navTo,
	})
}

func (h copilotHandlers) cancelActionHandler(w http.ResponseWriter, r *http.Request) {
	c := h.deps.enter(w, r)
	if c == nil {
		return
	}
	pid := strings.TrimSpace(r.PathValue("id"))
	store := CopilotStore{Pool: h.deps.Pool}
	cancelled, err := store.CancelProposal(r.Context(), c.h.Account.ID, pid)
	if err != nil {
		h.writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "cancel_failed"})
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"cancelled": cancelled})
}
