package ai

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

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

const confirmBodyLimit = 32 << 10

// readConfirmInput parses the confirm body as strict JSON or a form under confirmBodyLimit.
// It returns the raw overrides and the optional revision, or the status and code to reject with.
func readConfirmInput(r *http.Request, raw []byte, readErr error) (map[string]string, int64, int, string) {
	if readErr != nil {
		status, code := confirmReadError(readErr)
		return nil, 0, status, code
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	r.Form, r.PostForm, r.MultipartForm = nil, nil, nil
	overrides := map[string]string{}
	mediaType := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	switch mediaType {
	case "application/json":
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		var payload struct {
			Overrides map[string]string `json:"overrides"`
			Revision  *int64            `json:"revision"`
		}
		if err := dec.Decode(&payload); err != nil {
			if errors.Is(err, io.EOF) {
				return overrides, 0, 0, ""
			}
			status, code := confirmReadError(err)
			return nil, 0, status, code
		}
		if _, err := dec.Token(); err != io.EOF {
			if err == nil {
				return nil, 0, http.StatusBadRequest, "bad_request"
			}
			status, code := confirmReadError(err)
			return nil, 0, status, code
		}
		if payload.Overrides != nil {
			overrides = payload.Overrides
		}
		var revision int64
		if payload.Revision != nil {
			if *payload.Revision <= 0 {
				return nil, 0, http.StatusBadRequest, "bad_request"
			}
			revision = *payload.Revision
		}
		return overrides, revision, 0, ""
	case "application/x-www-form-urlencoded":
		if err := r.ParseForm(); err != nil {
			status, code := confirmReadError(err)
			return nil, 0, status, code
		}
	case "multipart/form-data":
		if err := r.ParseMultipartForm(confirmBodyLimit); err != nil {
			status, code := confirmReadError(err)
			return nil, 0, status, code
		}
	default:
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			status, code := confirmReadError(err)
			return nil, 0, status, code
		}
		if len(strings.TrimSpace(string(raw))) > 0 {
			return nil, 0, http.StatusUnsupportedMediaType, "unsupported_media_type"
		}
		return overrides, 0, 0, ""
	}
	var revision int64
	if rv := strings.TrimSpace(r.PostForm.Get("revision")); rv != "" {
		n, err := strconv.ParseInt(rv, 10, 64)
		if err != nil || n <= 0 {
			return nil, 0, http.StatusBadRequest, "bad_request"
		}
		revision = n
	}
	for k, vals := range r.PostForm {
		if k == "_csrf" || k == "revision" || len(vals) == 0 {
			continue
		}
		overrides[k] = vals[0]
	}
	return overrides, revision, 0, ""
}

func confirmReadError(err error) (int, string) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return http.StatusRequestEntityTooLarge, "body_too_large"
	}
	return http.StatusBadRequest, "bad_request"
}

// confirmActionHandler is the only browser path that executes an Action Plan. Every
// rejection happens before ClaimApprovedProposal, so the proposal stays pending.
func (h copilotHandlers) confirmActionHandler(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, confirmBodyLimit)
	raw, readErr := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(raw))
	c := h.deps.enter(w, r)
	if c == nil {
		return
	}
	on, err := c.on(r.Context())
	if err != nil {
		h.writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "server_error"})
		return
	}
	if !on {
		h.writeJSON(w, http.StatusForbidden, map[string]any{"error": "havel_disabled"})
		return
	}
	pid := strings.TrimSpace(r.PathValue("id"))
	if pid == "" {
		h.writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_id"})
		return
	}
	overrides, revision, status, code := readConfirmInput(r, raw, readErr)
	if code != "" {
		h.writeJSON(w, status, map[string]any{"error": code})
		return
	}

	store := CopilotStore{Pool: h.deps.Pool}
	proposal, err := store.GetProposal(r.Context(), c.h.Account.ID, pid)
	if err != nil {
		h.writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "claim_failed"})
		return
	}
	if proposal == nil {
		h.writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	owner := c.h.Account.ID
	if revision != 0 && revision != proposal.Revision {
		h.writeJSON(w, http.StatusConflict, map[string]any{"error": "revision_mismatch"})
		return
	}
	mergedSteps, err := ValidateAndMergeOverrides(proposal.Steps, overrides)
	if err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_override"})
		return
	}
	approvalDigest, err := CanonicalProposalDigest(owner, proposal.Revision, mergedSteps)
	if err != nil {
		h.writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "approval_failed"})
		return
	}

	finish := func(p *HavelActionProposal) {
		results, navTo, allOK := ExecuteActionProposal(
			r.Context(), h.deps.Pool, owner, p, nil,
			hostweb.PublicBase(c.env.Getenv), c.at,
		)
		finalStatus := "confirmed"
		if !allOK {
			finalStatus = "failed"
		}
		if err := store.FinishProposal(r.Context(), owner, pid, finalStatus, results, navTo); err != nil {
			h.writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "finish_failed", "proposal_id": pid})
			return
		}
		h.writeJSON(w, http.StatusOK, map[string]any{
			"ok":          allOK,
			"status":      finalStatus,
			"proposal_id": pid,
			"results":     results,
			"navigate_to": navTo,
		})
	}

	switch proposal.Status {
	case "pending":
		expiresAt, perr := time.Parse(time.RFC3339, proposal.ExpiresAt)
		if perr != nil || c.at.After(expiresAt) {
			h.writeJSON(w, http.StatusConflict, map[string]any{"error": "proposal_expired_or_used"})
			return
		}
		claimed, err := store.ClaimApprovedProposal(r.Context(), owner, owner, pid, proposal.Revision, mergedSteps, approvalDigest, c.at)
		if err != nil {
			h.writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "claim_failed"})
			return
		}
		if claimed == nil {
			h.writeJSON(w, http.StatusConflict, map[string]any{"error": "proposal_expired_or_used"})
			return
		}
		finish(claimed)
	case "executing":
		if approvalDigest != proposal.ApprovalDigest {
			h.writeJSON(w, http.StatusConflict, map[string]any{"error": "approval_mismatch"})
			return
		}
		if proposal.ExecutionLeaseUntil >= copilotTS(c.at) {
			h.writeJSON(w, http.StatusConflict, map[string]any{"error": "proposal_in_progress"})
			return
		}
		claimed, err := store.ReclaimStaleExecution(r.Context(), owner, pid, proposal.Revision, proposal.ApprovalDigest, c.at)
		if err != nil {
			h.writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "claim_failed"})
			return
		}
		if claimed == nil {
			h.writeJSON(w, http.StatusConflict, map[string]any{"error": "proposal_in_progress"})
			return
		}
		finish(claimed)
	case "confirmed", "failed":
		if approvalDigest != proposal.ApprovalDigest {
			h.writeJSON(w, http.StatusConflict, map[string]any{"error": "approval_mismatch"})
			return
		}
		h.writeJSON(w, http.StatusOK, map[string]any{
			"ok":          proposal.Status == "confirmed",
			"status":      proposal.Status,
			"proposal_id": pid,
			"results":     proposal.Results,
			"navigate_to": proposal.NavigateTo,
			"recovered":   true,
		})
	default:
		h.writeJSON(w, http.StatusConflict, map[string]any{"error": "proposal_expired_or_used"})
	}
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
