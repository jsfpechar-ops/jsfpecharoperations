package inbox

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

func stamp(at time.Time) string {
	return at.UTC().Format(time.RFC3339)
}

func redirectNotice(w http.ResponseWriter, r *http.Request, id int64, notice string) {
	http.Redirect(w, r, threadPath(id)+"?notice="+notice, http.StatusSeeOther)
}

func serverError(w http.ResponseWriter, what string, err error) {
	log.Printf("inbox %s: %v", what, err)
	http.Error(w, "Internal Server Error", http.StatusInternalServerError)
}

// renderThread draws the thread page with its messages and the thread list.
func (d InboxDeps) renderThread(w http.ResponseWriter, r *http.Request, h *session.Host, t Thread, at time.Time, notice string) {
	owner := h.Workspace.ID
	msgs, err := d.store().ListMessages(r.Context(), owner, t.ID)
	if err != nil {
		serverError(w, "messages", err)
		return
	}
	threads, err := d.store().ListThreads(r.Context(), owner, "all")
	if err != nil {
		serverError(w, "list", err)
		return
	}
	data := pageData{
		Notice:  noticeKey(notice),
		Filter:  "all",
		Filters: filterLinks("all"),
		Threads: threadRows(threads, t.ID),
		Active:  buildThreadView(t, msgs),
		Topics:  ai.GuideTopics(),
		Rail:    railSteps(),
	}
	d.respond(w, r, h, data, at)
}

// InboxListHandler handles GET /inbox.
func InboxListHandler(deps InboxDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		h, ok := deps.scope(w, r, at)
		if !ok {
			return
		}
		filter := normalizeFilter(r.URL.Query().Get("filter"))
		threads, err := deps.store().ListThreads(r.Context(), h.Workspace.ID, filter)
		if err != nil {
			serverError(w, "list", err)
			return
		}
		data := pageData{
			Notice:  noticeKey(r.URL.Query().Get("notice")),
			Filter:  filter,
			Filters: filterLinks(filter),
			Threads: threadRows(threads, 0),
			Rail:    railSteps(),
		}
		deps.respond(w, r, h, data, at)
	}
}

// InboxThreadHandler handles GET /inbox/{id}.
func InboxThreadHandler(deps InboxDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		h, ok := deps.scope(w, r, at)
		if !ok {
			return
		}
		id, ok := threadID(r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		t, ok := deps.loadThread(w, r, h.Workspace.ID, id)
		if !ok {
			return
		}
		deps.renderThread(w, r, h, t, at, r.URL.Query().Get("notice"))
	}
}

// InboxSendHandler handles POST /inbox/{id}/send. The draft moves to sending
// through a compare-and-set before the provider call, so a duplicate submit
// finds the row already sending and never reaches the provider.
func InboxSendHandler(deps InboxDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		h, ok := deps.scope(w, r, at)
		if !ok || !deps.csrfOK(w, r, at) {
			return
		}
		owner := h.Workspace.ID
		id, ok := threadID(r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		t, ok := deps.loadThread(w, r, owner, id)
		if !ok {
			return
		}
		msgID, err := strconv.ParseInt(strings.TrimSpace(r.PostFormValue("message_id")), 10, 64)
		if err != nil || msgID <= 0 {
			http.NotFound(w, r)
			return
		}
		var (
			m     Message
			found bool
		)
		if getter, ok := deps.store().(MessageGetter); ok {
			m, found, err = getter.GetMessage(r.Context(), owner, t.ID, msgID)
			if err != nil {
				serverError(w, "send message lookup", err)
				return
			}
		} else {
			msgs, err := deps.store().ListMessages(r.Context(), owner, t.ID)
			if err != nil {
				serverError(w, "send messages", err)
				return
			}
			m, found = findMessage(msgs, msgID)
		}
		if !found {
			http.NotFound(w, r)
			return
		}
		if deps.Sender == nil {
			http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
			return
		}
		if m.State != "draft" && m.State != "approved" {
			redirectNotice(w, r, t.ID, "conflict")
			return
		}
		if (m.LeonKind != "" && m.LeonKind != "answer") || strings.TrimSpace(m.Body) == "" {
			redirectNotice(w, r, t.ID, "conflict")
			return
		}
		won, err := deps.store().TransitionMessageState(r.Context(), owner, m.ID, m.State, "sending", stamp(at))
		if err != nil {
			serverError(w, "send claim", err)
			return
		}
		if !won {
			redirectNotice(w, r, t.ID, "conflict")
			return
		}
		// Persist outbound outcome on a detached context so a cancelled browser
		// request right after provider acceptance cannot strand state='sending'.
		outcomeCtx, cancelOutcome := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
		defer cancelOutcome()

		var extMsgID string
		var sendErr error
		type idSender interface {
			SendThreadMessageWithID(ctx context.Context, threadID, body string) (string, error)
		}
		if s, ok := deps.Sender.(idSender); ok {
			extMsgID, sendErr = s.SendThreadMessageWithID(r.Context(), t.ExternalID, m.Body)
		} else {
			sendErr = deps.Sender.SendThreadMessage(r.Context(), t.ExternalID, m.Body)
		}
		if sendErr != nil {
			log.Printf("inbox send: provider error on thread %d", t.ID)
			nextState := "unknown_outcome"
			if errors.Is(sendErr, pms.ErrForbidden) || errors.Is(sendErr, pms.ErrNotFound) {
				nextState = "failed"
			}
			if _, terr := deps.store().TransitionMessageState(outcomeCtx, owner, m.ID, "sending", nextState, stamp(at)); terr != nil {
				serverError(w, "send mark outcome", terr)
				return
			}
			redirectNotice(w, r, t.ID, "failed")
			return
		}
		var markErr error
		if rec, ok := deps.store().(MessageSentRecorder); ok && extMsgID != "" {
			_, markErr = rec.MarkMessageSentWithID(outcomeCtx, owner, m.ID, extMsgID, stamp(at))
		} else {
			_, markErr = deps.store().TransitionMessageState(outcomeCtx, owner, m.ID, "sending", "sent", stamp(at))
		}
		if markErr != nil {
			serverError(w, "send mark sent", markErr)
			return
		}
		redirectNotice(w, r, t.ID, "sent")
	}
}

// InboxDraftHandler handles POST /inbox/{id}/draft.
func InboxDraftHandler(deps InboxDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		h, ok := deps.scope(w, r, at)
		if !ok || !deps.csrfOK(w, r, at) {
			return
		}
		owner := h.Workspace.ID
		id, ok := threadID(r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		t, ok := deps.loadThread(w, r, owner, id)
		if !ok {
			return
		}
		if deps.Drafter == nil {
			redirectNotice(w, r, t.ID, "unavailable")
			return
		}
		msgs, err := deps.store().ListMessages(r.Context(), owner, t.ID)
		if err != nil {
			serverError(w, "draft messages", err)
			return
		}
		// Never generate a new draft while a previous outbound send is still
		// in-flight or has an unresolved unknown_outcome.
		for _, existing := range msgs {
			if existing.State == "sending" || existing.State == "unknown_outcome" {
				redirectNotice(w, r, t.ID, "conflict")
				return
			}
		}
		d, err := deps.Drafter.Draft(r.Context(), owner, t, msgs)
		if err != nil || strings.TrimSpace(d.Body) == "" {
			log.Printf("inbox draft unavailable for thread %d", t.ID)
			redirectNotice(w, r, t.ID, "unavailable")
			return
		}
		if d.Sources == nil {
			d.Sources = []string{}
		}
		src, err := json.Marshal(d.Sources)
		if err != nil {
			serverError(w, "draft sources", err)
			return
		}
		if _, err := deps.store().InsertDraft(r.Context(), owner, t.ID, d.Body, d.Kind, string(src), stamp(at)); err != nil {
			if errors.Is(err, ErrThreadNotFound) {
				http.NotFound(w, r)
				return
			}
			serverError(w, "insert draft", err)
			return
		}
		redirectNotice(w, r, t.ID, "drafted")
	}
}

func findMessage(msgs []Message, id int64) (Message, bool) {
	for _, m := range msgs {
		if m.ID == id {
			return m, true
		}
	}
	return Message{}, false
}
