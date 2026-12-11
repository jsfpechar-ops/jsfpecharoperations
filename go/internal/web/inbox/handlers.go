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
	"unicode/utf8"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/team"
)

const maxReplyRunes = 4000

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

// renderThread draws the thread page with its messages, thread list, and live
// 5-step Czech compliance rail.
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
	threads = filterThreadsForHost(threads, h)
	sd, err := d.loadStay(r.Context(), owner, t, at)
	if err != nil {
		log.Printf("inbox stay details: %v", err)
	}
	data := pageData{
		Notice:                 noticeKey(notice),
		Filter:                 "all",
		Filters:                filterLinks("all"),
		Threads:                threadRows(threads, t.ID),
		Active:                 withSuggestRights(buildThreadView(t, msgs), team.Can(h.RoleOrOwner(), team.PermPricingWrite)),
		TopicOptions:           guideTopicOptions(hostweb.Lang(r)),
		Stay:                   stayRailFromDetails(sd),
		Rail:                   railStepsForStay(sd),
		SettingsHref:           "/inbox/settings",
		EventsURL:              "/inbox/events",
		CanWriteWorkspaceGuide: canWriteWorkspaceGuide(h),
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
		threads = filterThreadsForHost(threads, h)
		data := pageData{
			Notice:       noticeKey(r.URL.Query().Get("notice")),
			Filter:       filter,
			Filters:      filterLinks(filter),
			Threads:      threadRows(threads, 0),
			Rail:         railSteps(),
			SettingsHref: "/inbox/settings",
			EventsURL:    "/inbox/events",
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
		t, ok := deps.loadThreadForHost(w, r, h, id)
		if !ok {
			return
		}
		deps.renderThread(w, r, h, t, at, r.URL.Query().Get("notice"))
	}
}

func (d InboxDeps) hasUnresolvedSend(ctx context.Context, owner, tid int64) (bool, error) {
	if chk, ok := d.store().(UnresolvedSendChecker); ok {
		return chk.HasUnresolvedSend(ctx, owner, tid)
	}
	msgs, err := d.store().ListMessages(ctx, owner, tid)
	if err != nil {
		return false, err
	}
	for _, m := range msgs {
		if m.State == "sending" || m.State == "unknown_outcome" {
			return true, nil
		}
	}
	return false, nil
}

func (d InboxDeps) deliverToProvider(ctx context.Context, owner int64, t Thread, msgID int64, body string, at time.Time) (string, error) {
	// Persist outbound outcome on a detached context so a cancelled browser
	// request right after provider acceptance cannot strand state='sending'.
	outcomeCtx, cancelOutcome := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancelOutcome()

	var extMsgID string
	var sendErr error
	type idSender interface {
		SendThreadMessageWithID(ctx context.Context, threadID, body string) (string, error)
	}
	if s, ok := d.Sender.(idSender); ok {
		extMsgID, sendErr = s.SendThreadMessageWithID(ctx, t.ExternalID, body)
	} else {
		sendErr = d.Sender.SendThreadMessage(ctx, t.ExternalID, body)
	}
	if sendErr != nil {
		log.Printf("inbox send: provider error on thread %d", t.ID)
		nextState := "unknown_outcome"
		if errors.Is(sendErr, pms.ErrForbidden) || errors.Is(sendErr, pms.ErrNotFound) {
			nextState = "failed"
		}
		if _, terr := d.store().TransitionMessageState(outcomeCtx, owner, msgID, "sending", nextState, stamp(at)); terr != nil {
			return "", terr
		}
		d.publish(outcomeCtx, owner, t.ID, threadApartmentID(t), "thread_updated")
		return "failed", nil
	}
	var markErr error
	if rec, ok := d.store().(MessageSentRecorder); ok && extMsgID != "" {
		_, markErr = rec.MarkMessageSentWithID(outcomeCtx, owner, msgID, extMsgID, stamp(at))
	} else {
		_, markErr = d.store().TransitionMessageState(outcomeCtx, owner, msgID, "sending", "sent", stamp(at))
	}
	if markErr != nil {
		return "", markErr
	}
	if clearer, ok := d.store().(NeedsHostClearer); ok {
		_ = clearer.ClearNeedsHost(outcomeCtx, owner, t.ID, stamp(at))
	}
	d.publish(outcomeCtx, owner, t.ID, threadApartmentID(t), "message_sent")
	return "sent", nil
}

// InboxSendHandler handles POST /inbox/{id}/send. Supports sending a Leon draft
// as-is OR with inline host edits (`body` form field). The draft moves to
// sending through an atomic compare-and-set before the provider call, so a
// duplicate submit or an unresolved prior send can never double-send.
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
		t, ok := deps.loadThreadForHost(w, r, h, id)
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

		// Optional inline edit: if the host submitted a body field, validate it
		// and persist the edited text atomically as part of claiming the draft.
		bodyToSend := m.Body
		editedBody := ""
		if r.PostForm.Has("body") {
			trimmed := strings.TrimSpace(r.PostFormValue("body"))
			if trimmed == "" || utf8.RuneCountInString(trimmed) > maxReplyRunes {
				redirectNotice(w, r, t.ID, "reply_invalid")
				return
			}
			bodyToSend = trimmed
			editedBody = trimmed
		}

		locked, err := deps.hasUnresolvedSend(r.Context(), owner, t.ID)
		if err != nil {
			serverError(w, "send lock check", err)
			return
		}
		if locked {
			redirectNotice(w, r, t.ID, "conflict")
			return
		}

		var won bool
		if claimer, ok := deps.store().(DraftEditClaimer); ok {
			won, err = claimer.ClaimDraftForSend(r.Context(), owner, t.ID, m.ID, m.State, editedBody, HostSendActor(editedBody), stamp(at))
		} else {
			won, err = deps.store().TransitionMessageState(r.Context(), owner, m.ID, m.State, "sending", stamp(at))
		}
		if err != nil {
			serverError(w, "send claim", err)
			return
		}
		if !won {
			redirectNotice(w, r, t.ID, "conflict")
			return
		}

		notice, err := deps.deliverToProvider(r.Context(), owner, t, m.ID, bodyToSend, at)
		if err != nil {
			serverError(w, "send mark outcome", err)
			return
		}
		redirectNotice(w, r, t.ID, notice)
	}
}

// InboxReplyHandler handles POST /inbox/{id}/reply for free-text custom host
// replies. Enforces the unresolved-send lock, doNoRetry provider delivery,
// provider message ID persistence, and detached outcome persistence.
func InboxReplyHandler(deps InboxDeps) http.HandlerFunc {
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
		t, ok := deps.loadThreadForHost(w, r, h, id)
		if !ok {
			return
		}
		if deps.Sender == nil {
			http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
			return
		}
		body := strings.TrimSpace(r.PostFormValue("body"))
		if body == "" || utf8.RuneCountInString(body) > maxReplyRunes {
			redirectNotice(w, r, t.ID, "reply_invalid")
			return
		}
		creator, ok := deps.store().(HostReplyCreator)
		if !ok {
			http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
			return
		}
		msgID, won, err := creator.InsertHostReplySending(r.Context(), owner, t.ID, body, stamp(at))
		if err != nil {
			serverError(w, "reply insert", err)
			return
		}
		if !won {
			redirectNotice(w, r, t.ID, "conflict")
			return
		}
		notice, err := deps.deliverToProvider(r.Context(), owner, t, msgID, body, at)
		if err != nil {
			serverError(w, "reply mark outcome", err)
			return
		}
		redirectNotice(w, r, t.ID, notice)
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
		t, ok := deps.loadThreadForHost(w, r, h, id)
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
		deps.publish(r.Context(), owner, t.ID, threadApartmentID(t), "draft_ready")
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
