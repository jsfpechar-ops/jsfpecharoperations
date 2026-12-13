package inbox

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/aigateway"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/anthropic"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

const (
	defaultAutoDraftMaxPerMin = 10
	defaultAutoDraftWorkers   = 4
	autoDraftTimeout          = 30 * time.Second
)

// DraftMeta extends Draft with the validated Leon verdict, merged cards, used
// card IDs, and workspace tone needed for Level 2 opt-in safe autopilot.
type DraftMeta struct {
	Draft       Draft
	Verdict     ai.LeonVerdict
	MergedCards []ai.LeonCard
	UsedCardIDs []int64
	Tone        ai.WorkspaceLeonTone
	Policy      ai.LeonAutonomyPolicy
}

// MetaDrafter is implemented by GatewayDrafter so AutoDrafter gets full verdict
// and tone context for Level 1 drafting and Level 2 safe autopilot evaluation.
type MetaDrafter interface {
	DraftWithMeta(ctx context.Context, ownerID int64, t Thread, msgs []Message) (DraftMeta, error)
}

// AutoDraftStore is the persistence subset AutoDrafter needs.
type AutoDraftStore interface {
	GetThread(ctx context.Context, ownerID, threadID int64) (Thread, error)
	ListMessages(ctx context.Context, ownerID, threadID int64) ([]Message, error)
	InsertDraft(ctx context.Context, ownerID, threadID int64, body, kind, sourcesJSON, at string) (int64, error)
	TransitionMessageState(ctx context.Context, ownerID, messageID int64, from, to, at string) (bool, error)
}

// EscalationRecorder persists non-answer Leon escalations (ask_host, emergency,
// refuse) with host_summary and upset flag so hosts see them immediately.
type EscalationRecorder interface {
	InsertEscalation(ctx context.Context, ownerID, threadID int64, kind string, upset bool, hostSummary, at string) (int64, error)
}

// AutoDrafter asynchronously generates Leon drafts when new guest messages
// arrive, respecting per-workspace rate caps, unresolved-send locks, and
// optional Level 2 safe autopilot with second-model verification.
type AutoDrafter struct {
	Store          AutoDraftStore
	Drafter        MetaDrafter
	Sender         ThreadSender
	SecondVerifier func(ctx context.Context, ownerID int64, replyText string) (bool, error)
	Broker         *Broker
	MaxPerMinute   int
	Now            func() time.Time

	sem      chan struct{}
	mu       sync.Mutex
	inFlight map[int64]bool
	pending  map[int64]int64
	hits     map[int64][]time.Time
}

func (a *AutoDrafter) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func (a *AutoDrafter) allowWorkspace(ownerID int64, now time.Time) bool {
	limit := a.MaxPerMinute
	if limit <= 0 {
		limit = defaultAutoDraftMaxPerMin
	}
	cutoff := now.Add(-time.Minute)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.hits == nil {
		a.hits = make(map[int64][]time.Time)
	}
	recent := a.hits[ownerID][:0]
	for _, ts := range a.hits[ownerID] {
		if ts.After(cutoff) {
			recent = append(recent, ts)
		}
	}
	if len(recent) >= limit {
		a.hits[ownerID] = recent
		return false
	}
	a.hits[ownerID] = append(recent, now)
	return true
}

func (a *AutoDrafter) acquireThread(ownerID, threadID int64) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.inFlight == nil {
		a.inFlight = make(map[int64]bool)
	}
	if a.inFlight[threadID] {
		if a.pending == nil {
			a.pending = make(map[int64]int64)
		}
		a.pending[threadID] = ownerID
		return false
	}
	a.inFlight[threadID] = true
	return true
}

func (a *AutoDrafter) popPendingOrRelease(threadID int64) (int64, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ownerID, ok := a.pending[threadID]; ok {
		delete(a.pending, threadID)
		return ownerID, true
	}
	delete(a.inFlight, threadID)
	return 0, false
}

func (a *AutoDrafter) releaseThread(threadID int64) {
	a.mu.Lock()
	delete(a.inFlight, threadID)
	delete(a.pending, threadID)
	a.mu.Unlock()
}

func (a *AutoDrafter) semaphore() chan struct{} {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sem == nil {
		a.sem = make(chan struct{}, defaultAutoDraftWorkers)
	}
	return a.sem
}

// TriggerAsync schedules a non-blocking background draft for threadID.
// If a draft is already in-flight for threadID, it queues one re-run so newer
// guest messages are never dropped.
func (a *AutoDrafter) TriggerAsync(parent context.Context, ownerID, threadID int64) {
	if a == nil || a.Store == nil || a.Drafter == nil || threadID <= 0 {
		return
	}
	if !a.acquireThread(ownerID, threadID) {
		return
	}
	sem := a.semaphore()
	select {
	case sem <- struct{}{}:
	default:
		a.releaseThread(threadID)
		return
	}
	go func() {
		defer func() { <-sem }()
		curOwner := ownerID
		for {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), autoDraftTimeout)
			if err := a.RunOnce(ctx, curOwner, threadID); err != nil {
				slog.Warn("inbox auto-draft failed", "thread_id", threadID, "error", err)
			}
			cancel()
			nextOwner, more := a.popPendingOrRelease(threadID)
			if !more {
				return
			}
			curOwner = nextOwner
		}
	}()
}

// RunOnce synchronously evaluates one thread for auto-drafting (and optional
// Level 2 safe autopilot send).
func (a *AutoDrafter) RunOnce(ctx context.Context, ownerID, threadID int64) error {
	if a == nil || a.Store == nil || a.Drafter == nil {
		return nil
	}
	now := a.now().UTC()
	if !a.allowWorkspace(ownerID, now) {
		return nil
	}
	t, err := a.Store.GetThread(ctx, ownerID, threadID)
	if err != nil {
		if errors.Is(err, ErrThreadNotFound) {
			return nil
		}
		return err
	}
	msgs, err := a.Store.ListMessages(ctx, ownerID, threadID)
	if err != nil {
		return err
	}
	if len(msgs) == 0 {
		return nil
	}
	// Enforce unresolved-send lock and avoid duplicate drafts when a draft
	// already follows the latest guest message.
	lastGuestIdx := -1
	lastDraftIdx := -1
	for i, m := range msgs {
		if m.State == "sending" || m.State == "unknown_outcome" {
			return nil
		}
		if m.Sender == "guest" {
			lastGuestIdx = i
		}
		if m.Sender == "leon" && (m.State == "draft" || m.State == "approved") {
			lastDraftIdx = i
		}
	}
	if lastGuestIdx < 0 || lastDraftIdx > lastGuestIdx {
		return nil
	}
	lastGuestMsgID := msgs[lastGuestIdx].ID

	meta, err := a.Drafter.DraftWithMeta(ctx, ownerID, t, msgs)
	if err != nil {
		return err
	}
	atStr := stamp(now)

	// Escalation / non-answer: persist summary & upset metadata only (never sendable).
	if meta.Verdict.Kind != "answer" || meta.Verdict.Reason != "" || strings.TrimSpace(meta.Draft.Body) == "" {
		if rec, ok := a.Store.(EscalationRecorder); ok {
			_, _ = rec.InsertEscalation(ctx, ownerID, t.ID, meta.Verdict.Kind, meta.Verdict.Upset, meta.Verdict.Summary, atStr)
		}
		a.publish(ctx, ownerID, t.ID, threadApartmentID(t), "draft_ready")
		return nil
	}

	sources := meta.Draft.Sources
	if sources == nil {
		sources = []string{}
	}
	srcJSON, err := json.Marshal(sources)
	if err != nil {
		return err
	}
	draftID, err := a.Store.InsertDraft(ctx, ownerID, t.ID, meta.Draft.Body, meta.Draft.Kind, string(srcJSON), atStr)
	if err != nil {
		return err
	}

	// Level 2 opt-in safe autopilot: fail-closed unless every check, 2nd-model
	// verifier, AND a fresh re-read of conversation state + opt-in level approve.
	policy := meta.Policy
	if policy.Topics == nil {
		policy = ai.LegacyAutonomyPolicy(meta.Tone.AutoReplyLevel)
	}
	if policy.Autopilot && a.Sender != nil && a.SecondVerifier != nil {
		dec := ai.EvaluateLevel2AutoReply(ctx, meta.Verdict, meta.MergedCards, meta.UsedCardIDs, policy,
			func(vctx context.Context, text string) (bool, error) {
				return a.SecondVerifier(vctx, ownerID, text)
			},
		)
		if dec.Allowed {
			var won bool
			var claimErr error
			if claimer, ok := a.Store.(AutoReplyClaimer); ok {
				guard := AutoReplyGuard{
					ApartmentID: t.ApartmentID,
					Confidence:  policy.Confidence,
					Text:        meta.Draft.Body,
					Cards:       meta.MergedCards,
					UsedCardIDs: meta.UsedCardIDs,
				}
				won, claimErr = claimer.ClaimAutoReplyForSend(ctx, ownerID, t.ID, draftID, lastGuestMsgID, guard, atStr)
			} else if a.autoReplyStillFresh(ctx, ownerID, t.ID, lastGuestMsgID) {
				if claimer, ok := a.Store.(DraftEditClaimer); ok {
					won, claimErr = claimer.ClaimDraftForSend(ctx, ownerID, t.ID, draftID, "draft", "", SendActorLeonAuto, atStr)
				} else {
					won, claimErr = a.Store.TransitionMessageState(ctx, ownerID, draftID, "draft", "sending", atStr)
				}
			}
			if claimErr == nil && won {
				outcomeCtx, cancelOutcome := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
				defer cancelOutcome()

				var extMsgID string
				var sendErr error
				type idSender interface {
					SendThreadMessageWithID(ctx context.Context, threadID, body string) (string, error)
				}
				if s, ok := a.Sender.(idSender); ok {
					extMsgID, sendErr = s.SendThreadMessageWithID(ctx, t.ExternalID, meta.Draft.Body)
				} else {
					sendErr = a.Sender.SendThreadMessage(ctx, t.ExternalID, meta.Draft.Body)
				}
				if sendErr != nil {
					nextState := "unknown_outcome"
					if errors.Is(sendErr, pms.ErrForbidden) || errors.Is(sendErr, pms.ErrNotFound) {
						nextState = "failed"
					}
					_, _ = a.Store.TransitionMessageState(outcomeCtx, ownerID, draftID, "sending", nextState, atStr)
					a.publish(outcomeCtx, ownerID, t.ID, threadApartmentID(t), "thread_updated")
					return nil
				}
				if rec, ok := a.Store.(MessageSentRecorder); ok && extMsgID != "" {
					_, _ = rec.MarkMessageSentWithID(outcomeCtx, ownerID, draftID, extMsgID, atStr)
				} else {
					_, _ = a.Store.TransitionMessageState(outcomeCtx, ownerID, draftID, "sending", "sent", atStr)
				}
				if clearer, ok := a.Store.(NeedsHostClearer); ok {
					_ = clearer.ClearNeedsHost(outcomeCtx, ownerID, t.ID, atStr)
				}
				a.publish(outcomeCtx, ownerID, t.ID, threadApartmentID(t), "message_sent")
				return nil
			}
		}
	}

	a.publish(ctx, ownerID, t.ID, threadApartmentID(t), "draft_ready")
	return nil
}

func (a *AutoDrafter) autoReplyStillFresh(ctx context.Context, ownerID, threadID, expectedGuestMsgID int64) bool {
	if lps, ok := a.Store.(LeonPolicyStore); ok {
		var aptID *int64
		if t, err := a.Store.GetThread(ctx, ownerID, threadID); err == nil {
			aptID = t.ApartmentID
		}
		p, err := lps.GetLeonPolicy(ctx, ownerID, aptID)
		if err != nil || !p.Autopilot {
			return false
		}
	} else if ss, ok := a.Store.(SettingsStore); ok {
		tone, err := ss.GetLeonSettings(ctx, ownerID)
		if err != nil || tone.AutoReplyLevel != 2 {
			return false
		}
	}
	latestMsgs, err := a.Store.ListMessages(ctx, ownerID, threadID)
	if err != nil || len(latestMsgs) == 0 {
		return false
	}
	latestGuestID := int64(0)
	latestGuestIdx := -1
	for i, m := range latestMsgs {
		if m.State == "sending" || m.State == "unknown_outcome" {
			return false
		}
		if m.Sender == "guest" {
			latestGuestID = m.ID
			latestGuestIdx = i
		}
	}
	if latestGuestIdx < 0 || latestGuestID != expectedGuestMsgID {
		return false
	}
	for i := latestGuestIdx + 1; i < len(latestMsgs); i++ {
		m := latestMsgs[i]
		if m.Sender == "host" && m.State == "sent" {
			return false
		}
	}
	return true
}

func (a *AutoDrafter) publish(ctx context.Context, ownerID, threadID, aptID int64, kind string) {
	if a.Broker == nil {
		return
	}
	unread := 0
	if counter, ok := a.Store.(UnreadCounter); ok {
		if n, err := counter.CountUnread(ctx, ownerID); err == nil {
			unread = n
		}
	}
	a.Broker.Publish(ownerID, Event{Type: kind, ThreadID: threadID, ApartmentID: aptID, Unread: unread})
}

// SecondModelVerifier builds a fail-closed second-pass safety verifier via
// aigateway for Level 2 opt-in safe autopilot.
func SecondModelVerifier(gw *aigateway.Gateway) func(ctx context.Context, ownerID int64, replyText string) (bool, error) {
	return func(ctx context.Context, ownerID int64, replyText string) (bool, error) {
		if gw == nil || !gw.Enabled(ai.LeonFeature) {
			return false, errors.New("leon verifier disabled")
		}
		schemaBytes, err := json.Marshal(map[string]any{
			"type": "object",
			"properties": map[string]any{
				"approved": map[string]any{"type": "boolean"},
				"reason":   map[string]any{"type": "string"},
			},
			"required":             []string{"approved", "reason"},
			"additionalProperties": false,
		})
		if err != nil {
			return false, err
		}
		system := []string{
			"You are a strict hospitality safety verifier reviewing an automated guest reply before it is sent without a human.",
			"Approve ONLY if the message is a routine, polite, factual answer about property amenities (Wi-Fi, non-code arrival directions, kitchen, heating, trash, checkout, or local area).",
			"VETO (approved=false) if the message contains any 4+ digit PIN/door code, promises a refund, discount, fee waiver, early check-in, late check-out, date change, legal advice, or handles a complaint or emergency.",
		}
		key := "inbox-verify:" + strconv.FormatInt(ownerID, 10)
		raw, err := gw.Structured().Call(ctx, ai.LeonFeature, system, []anthropic.Message{
			{Role: "user", Content: "Review this draft reply:\n" + replyText},
		}, json.RawMessage(schemaBytes), &key, 128)
		if err != nil {
			return false, err
		}
		approved, ok := raw["approved"].(bool)
		if !ok {
			return false, errors.New("leon verifier returned non-boolean approved")
		}
		return approved, nil
	}
}
