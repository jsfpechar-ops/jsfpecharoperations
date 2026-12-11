package inbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/statemachine"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

// ErrThreadNotFound means the thread does not exist or belongs to another owner.
var ErrThreadNotFound = errors.New("inbox: thread not found")

// Thread is one OTA conversation as the inbox shows it.
type Thread struct {
	ID            int64
	ApartmentID   *int64
	ReservationID *int64
	Provider      string
	ExternalID    string
	Channel       string
	Guest         string
	IsInquiry     bool
	NeedsHost     bool
	LastMessageAt string
	ApartmentName string
	LastPreview   string
}

// Message is one turn in a thread. Leon's kind, sources and host summary ride along.
type Message struct {
	ID          int64
	ThreadID    int64
	Sender      string
	Body        string
	State       string
	LeonKind    string
	SourcesJSON string
	Upset       bool
	HostSummary string
	CreatedAt   string
}

// WorkspaceGuideCard is a workspace-default Guide card (apartment_id IS NULL).
type WorkspaceGuideCard struct {
	ID         int64
	Topic      string
	Title      string
	Location   string
	Steps      string
	WatchOut   string
	Visibility string
}

// PropertyJourneySetting represents one connected PMS property's automated OTA
// guest check-in journey toggles.
type PropertyJourneySetting struct {
	ApartmentID         int64
	ApartmentName       string
	ChatEnabled         bool
	AutoWelcomeEnabled  bool
	AutoReminderEnabled bool
}

// InboxStore is the narrow persistence surface the inbox handlers need. Every
// method takes the owner first and only reads or writes that owner's rows.
type InboxStore interface {
	ListThreads(ctx context.Context, ownerID int64, filter string) ([]Thread, error)
	GetThread(ctx context.Context, ownerID, threadID int64) (Thread, error)
	ListMessages(ctx context.Context, ownerID, threadID int64) ([]Message, error)
	LinkThreadToBooking(ctx context.Context, ownerID, threadID, reservationID int64, at string) (bool, error)
	TransitionMessageState(ctx context.Context, ownerID, messageID int64, from, to, at string) (bool, error)
	InsertDraft(ctx context.Context, ownerID, threadID int64, body, kind, sourcesJSON, at string) (int64, error)
	SaveGuideCard(ctx context.Context, ownerID int64, apartmentID *int64, card ai.DistillGuideProposal, at string) (int64, error)
}

// Optional M1 extension interfaces so existing minimal fake stores keep compiling
// while PGStore and M1 fakes implement full atomic composer, settings & SSE support.

type MessageGetter interface {
	GetMessage(ctx context.Context, ownerID, threadID, messageID int64) (Message, bool, error)
}

type MessageSentRecorder interface {
	MarkMessageSentWithID(ctx context.Context, ownerID, messageID int64, externalMessageID, at string) (bool, error)
}

type UnresolvedSendChecker interface {
	HasUnresolvedSend(ctx context.Context, ownerID, threadID int64) (bool, error)
}

type DraftEditClaimer interface {
	ClaimDraftForSend(ctx context.Context, ownerID, threadID, messageID int64, from, editedBody, actor, at string) (bool, error)
}

// Send actors written to inbox_message.send_actor when a Leon draft is claimed for send.
const (
	SendActorLeonAuto          = "leon_auto"
	SendActorHostManualApprove = "host_manual_approve"
	SendActorHostManualSend    = "host_manual_send"
)

// HostSendActor is the actor of a host-initiated send: an edited body is a manual
// send, and a draft sent as written is an approval.
func HostSendActor(editedBody string) string {
	if editedBody != "" {
		return SendActorHostManualSend
	}
	return SendActorHostManualApprove
}

// AutoReplyGuard is what the drafter saw. The claim re-checks it against current state.
type AutoReplyGuard struct {
	ApartmentID *int64
	Confidence  string
	Text        string
	Cards       []ai.LeonCard
	UsedCardIDs []int64
}

type AutoReplyClaimer interface {
	ClaimAutoReplyForSend(ctx context.Context, ownerID, threadID, messageID, expectedGuestMsgID int64, guard AutoReplyGuard, at string) (bool, error)
}

type HostReplyCreator interface {
	InsertHostReplySending(ctx context.Context, ownerID, threadID int64, body, at string) (int64, bool, error)
}

type NeedsHostClearer interface {
	ClearNeedsHost(ctx context.Context, ownerID, threadID int64, at string) error
}

type UnreadCounter interface {
	CountUnread(ctx context.Context, ownerID int64) (int, error)
}

type ScopedUnreadCounter interface {
	CountUnreadScoped(ctx context.Context, ownerID int64, allowedAptIDs []int64) (int, error)
}

type SettingsStore interface {
	GetLeonSettings(ctx context.Context, ownerID int64) (ai.WorkspaceLeonTone, error)
	SaveLeonSettings(ctx context.Context, ownerID int64, s ai.WorkspaceLeonTone, at string) error
	ListWorkspaceGuideCards(ctx context.Context, ownerID int64) ([]WorkspaceGuideCard, error)
	UpsertWorkspaceGuideCard(ctx context.Context, ownerID int64, card WorkspaceGuideCard, at string) (int64, error)
	DeleteWorkspaceGuideCard(ctx context.Context, ownerID, cardID int64) (bool, error)
	ListPropertyJourneySettings(ctx context.Context, ownerID int64) ([]PropertyJourneySetting, error)
	SavePropertyJourneySettings(ctx context.Context, ownerID int64, items []PropertyJourneySetting, at string) error
}

const effectiveThreadApartmentExpr = `CASE
	WHEN t.reservation_id IS NOT NULL THEN
		CASE WHEN r.unit_assignment_state = 'assigned' THEN r.apartment_id ELSE NULL END
	ELSE t.apartment_id
END`

const threadColumns = `t.id, ` + effectiveThreadApartmentExpr + `, t.reservation_id, t.provider, t.external_thread_id, t.channel_name,
t.guest_display_name, t.is_inquiry, t.needs_host, t.last_message_at,
COALESCE(ap.internal_name, ''), COALESCE((SELECT m.body FROM inbox_message m WHERE m.owner_user_id = t.owner_user_id AND m.thread_id = t.id AND m.body <> '' ORDER BY m.id DESC LIMIT 1), '')`

// threadJoins adds the reservation and the effective apartment name to thread reads.
const threadJoins = ` LEFT JOIN public.reservation r ON r.id = t.reservation_id LEFT JOIN public.apartment ap ON ap.id = (` + effectiveThreadApartmentExpr + `)`

// threadFilters maps a validated filter name to its WHERE suffix. Callers never
// pass SQL text; they pass one of these keys.
var threadFilters = map[string]string{
	"needs_me":  ` AND t.needs_host = true`,
	"all":       ``,
	"inquiries": ` AND t.is_inquiry = true`,
}

var (
	sqlListThreadsPrefix = `SELECT ` + threadColumns + ` FROM inbox_thread t` + threadJoins + ` WHERE t.owner_user_id = $1 AND t.is_closed = false`
	sqlListThreadsSuffix = ` ORDER BY t.last_message_at DESC, t.id DESC LIMIT 200`
	sqlGetThread         = `SELECT ` + threadColumns + ` FROM inbox_thread t` + threadJoins + ` WHERE t.owner_user_id = $1 AND t.id = $2`
	sqlListMessages      = `SELECT id, thread_id, sender, body, state, leon_kind, leon_sources_json, leon_upset, leon_host_summary, created_at
FROM (
	SELECT id, thread_id, sender, body, state, leon_kind, leon_sources_json, leon_upset, leon_host_summary, created_at
	FROM inbox_message WHERE owner_user_id = $1 AND thread_id = $2
	ORDER BY created_at DESC, id DESC LIMIT 200
) recent ORDER BY created_at ASC, id ASC`
	sqlGetMessage = `SELECT id, thread_id, sender, body, state, leon_kind, leon_sources_json, leon_upset, leon_host_summary
FROM inbox_message WHERE owner_user_id = $1 AND thread_id = $2 AND id = $3`
	sqlLinkThread = `UPDATE inbox_thread t
SET reservation_id = r.id,
    apartment_id = CASE WHEN r.unit_assignment_state = 'assigned' THEN r.apartment_id ELSE NULL END,
    is_inquiry = false,
    updated_at = $4
FROM public.reservation r
JOIN public.apartment a ON a.id = r.apartment_id
WHERE t.owner_user_id = $1 AND t.id = $2 AND t.reservation_id IS NULL
  AND r.id = $3 AND a.owner_user_id = $1`
	sqlTransition = `UPDATE inbox_message SET state = $4::text,
sent_at = CASE WHEN $4::text = 'sent' THEN $5::text ELSE sent_at END
WHERE owner_user_id = $1 AND id = $2 AND state = $3`
	sqlInsertDraft = `INSERT INTO inbox_message (thread_id, owner_user_id, external_message_id, sender, body, state,
leon_kind, leon_sources_json, leon_upset, leon_host_summary, last_error, created_at, sent_at)
SELECT t.id, t.owner_user_id, '', 'leon', $3::text, 'draft', $4::text, $5::text, false, '', '', $6::text, NULL
FROM inbox_thread t WHERE t.owner_user_id = $1 AND t.id = $2
RETURNING id`
	sqlInsertEscalation = `INSERT INTO inbox_message (thread_id, owner_user_id, external_message_id, sender, body, state,
leon_kind, leon_sources_json, leon_upset, leon_host_summary, last_error, created_at, sent_at)
SELECT t.id, t.owner_user_id, '', 'leon', '', 'draft', $3::text, '[]', $4::boolean, $5::text, '', $6::text, NULL
FROM inbox_thread t WHERE t.owner_user_id = $1 AND t.id = $2
RETURNING id`
	sqlSaveGuideCard = `INSERT INTO guide_item (apartment_id, owner_user_id, topic, kind, title, location, steps, watch_out,
video_url, visibility, state, source, sort_order, created_at, updated_at)
SELECT $1::bigint, $2::bigint, $3::text, 'custom', $4::text, $5::text, $6::text, $7::text,
'', 'booked', 'done', 'host', 900, $8::text, $8::text
WHERE $1::bigint IS NULL OR EXISTS (SELECT 1 FROM public.apartment a WHERE a.id = $1::bigint AND a.owner_user_id = $2::bigint)
RETURNING id`
)

// PGStore is the Postgres implementation of InboxStore and all M1 extensions.
type PGStore struct {
	Pool *pgxpool.Pool
}

func (s *PGStore) GetMessage(ctx context.Context, ownerID, threadID, messageID int64) (Message, bool, error) {
	var m Message
	err := s.Pool.QueryRow(ctx, sqlGetMessage, ownerID, threadID, messageID).Scan(
		&m.ID, &m.ThreadID, &m.Sender, &m.Body, &m.State, &m.LeonKind, &m.SourcesJSON, &m.Upset, &m.HostSummary,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Message{}, false, nil
	}
	if err != nil {
		return Message{}, false, err
	}
	return m, true, nil
}

func (s *PGStore) MarkMessageSentWithID(ctx context.Context, ownerID, messageID int64, externalMessageID, at string) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `UPDATE inbox_message SET state = 'sent',
		external_message_id = COALESCE(NULLIF($4::text, ''), external_message_id),
		sent_at = $3::text
		WHERE owner_user_id = $1 AND id = $2 AND state = 'sending'`,
		ownerID, messageID, at, externalMessageID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

func (s *PGStore) HasUnresolvedSend(ctx context.Context, ownerID, threadID int64) (bool, error) {
	var has bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM inbox_message
		WHERE owner_user_id = $1 AND thread_id = $2 AND state IN ('sending', 'unknown_outcome')
	)`, ownerID, threadID).Scan(&has)
	return has, err
}

// ClaimAutoReplyForSend re-checks inside the per-thread inbox_send advisory lock
// that the effective Leon policy still permits this draft: workspace and flat
// autopilot on, the confidence floor and apartment the drafter captured, and every
// cited topic still auto_send. It also checks that expectedGuestMsgID is still the
// latest guest message with no later sent host reply, and that no
// sending/unknown_outcome send exists, before moving messageID from 'draft' to 'sending'.
func (s *PGStore) ClaimAutoReplyForSend(ctx context.Context, ownerID, threadID, messageID, expectedGuestMsgID int64, guard AutoReplyGuard, at string) (bool, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('inbox_send'), $1::int4)`, int32(threadID)); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `SELECT id FROM user_account WHERE id = $1 FOR UPDATE`, ownerID); err != nil {
		return false, err
	}
	var threadApartment *int64
	if err := tx.QueryRow(ctx, `SELECT `+effectiveThreadApartmentExpr+` FROM inbox_thread t
		LEFT JOIN public.reservation r ON r.id = t.reservation_id
		WHERE t.id = $1 AND t.owner_user_id = $2`, threadID, ownerID).Scan(&threadApartment); err != nil {
		return false, nil
	}
	workspace, err := loadEffectiveLeonPolicy(ctx, tx, ownerID, nil)
	if err != nil {
		return false, err
	}
	var flat ai.LeonAutonomyPolicy
	hasFlat := false
	if threadApartment != nil {
		flat, hasFlat, err = readLeonPolicyRow(ctx, tx, ownerID, threadApartment)
		if err != nil {
			return false, err
		}
	}
	policy := EffectiveLeonPolicy(workspace, flat, hasFlat)
	if !policy.Autopilot || policy.Confidence != guard.Confidence ||
		!sameApartment(threadApartment, guard.ApartmentID) ||
		policy.TopicReason(guard.Text, guard.Cards, guard.UsedCardIDs) != "" {
		return false, nil
	}
	var latestGuestID int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE((
		SELECT id FROM inbox_message
		WHERE owner_user_id = $1 AND thread_id = $2 AND sender = 'guest'
		ORDER BY created_at DESC, id DESC LIMIT 1
	), 0)`, ownerID, threadID).Scan(&latestGuestID); err != nil {
		return false, err
	}
	if latestGuestID == 0 || latestGuestID != expectedGuestMsgID {
		return false, nil
	}
	var hostRepliedAfter bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM inbox_message
		WHERE owner_user_id = $1 AND thread_id = $2 AND sender = 'host' AND state = 'sent'
		  AND id > $3
	)`, ownerID, threadID, expectedGuestMsgID).Scan(&hostRepliedAfter); err != nil {
		return false, err
	}
	if hostRepliedAfter {
		return false, nil
	}
	tag, err := tx.Exec(ctx, `UPDATE inbox_message
		SET state = 'sending', created_at = $4::text, send_actor = 'leon_auto'
		WHERE owner_user_id = $1 AND thread_id = $2 AND id = $3 AND state = 'draft'
		  AND NOT EXISTS (
		      SELECT 1 FROM inbox_message other
		      WHERE other.owner_user_id = $1 AND other.thread_id = $2
		        AND other.state IN ('sending', 'unknown_outcome')
		  )`, ownerID, threadID, messageID, at)
	if err != nil {
		return false, fmt.Errorf("inbox claim auto-reply for send: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return false, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// ClaimDraftForSend atomically updates the edited draft body (when non-empty)
// and transitions the draft from->sending ONLY when no other message in the
// thread is currently in sending or unknown_outcome. Serializes per-thread
// sends with the same advisory transaction lock as InsertHostReplySending.
func (s *PGStore) ClaimDraftForSend(ctx context.Context, ownerID, threadID, messageID int64, from, editedBody, actor, at string) (bool, error) {
	if !statemachine.Allowed("inbox_message.state", from, "sending") {
		return false, nil
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('inbox_send'), $1::int4)`, int32(threadID)); err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `UPDATE inbox_message
		SET state = 'sending',
		    body = CASE WHEN $5::text <> '' THEN $5::text ELSE body END,
		    created_at = $6::text,
		    send_actor = $7::text
		WHERE owner_user_id = $1 AND thread_id = $2 AND id = $3 AND state = $4
		  AND NOT EXISTS (
		      SELECT 1 FROM inbox_message other
		      WHERE other.owner_user_id = $1 AND other.thread_id = $2
		        AND other.state IN ('sending', 'unknown_outcome')
		  )`,
		ownerID, threadID, messageID, from, editedBody, at, actor)
	if err != nil {
		return false, fmt.Errorf("inbox claim draft for send: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return false, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// InsertHostReplySending atomically inserts a new custom host message directly
// in state='sending' ONLY if the thread belongs to ownerID AND has no existing
// sending or unknown_outcome message. Serializes per-thread sends with an
// advisory transaction lock to prevent concurrent double-submits.
func (s *PGStore) InsertHostReplySending(ctx context.Context, ownerID, threadID int64, body, at string) (int64, bool, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('inbox_send'), $1::int4)`, int32(threadID)); err != nil {
		return 0, false, err
	}
	var id int64
	err = tx.QueryRow(ctx, `INSERT INTO inbox_message (
		thread_id, owner_user_id, external_message_id, sender, body, state,
		leon_kind, leon_sources_json, leon_upset, leon_host_summary, last_error, created_at, sent_at
	)
	SELECT t.id, t.owner_user_id, '', 'host', $3::text, 'sending', '', '[]', false, '', '', $4::text, NULL
	FROM inbox_thread t
	WHERE t.owner_user_id = $1 AND t.id = $2
	  AND NOT EXISTS (
	      SELECT 1 FROM inbox_message other
	      WHERE other.owner_user_id = $1 AND other.thread_id = $2
	        AND other.state IN ('sending', 'unknown_outcome')
	  )
	RETURNING id`, ownerID, threadID, body, at).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("inbox insert host reply: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, false, err
	}
	return id, true, nil
}

func (s *PGStore) InsertEscalation(ctx context.Context, ownerID, threadID int64, kind string, upset bool, hostSummary, at string) (int64, error) {
	var id int64
	err := s.Pool.QueryRow(ctx, sqlInsertEscalation, ownerID, threadID, kind, upset, hostSummary, at).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrThreadNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("inbox insert escalation: %w", err)
	}
	return id, nil
}

func (s *PGStore) ClearNeedsHost(ctx context.Context, ownerID, threadID int64, at string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE inbox_thread
		SET needs_host = false,
		    last_message_at = GREATEST(last_message_at, $3::text),
		    updated_at = $3::text
		WHERE owner_user_id = $1 AND id = $2`,
		ownerID, threadID, at)
	return err
}

func (s *PGStore) CountUnread(ctx context.Context, ownerID int64) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM inbox_thread WHERE owner_user_id = $1 AND is_closed = false AND needs_host = true`,
		ownerID,
	).Scan(&n)
	return n, err
}

func (s *PGStore) CountUnreadScoped(ctx context.Context, ownerID int64, allowedAptIDs []int64) (int, error) {
	if len(allowedAptIDs) == 0 {
		return s.CountUnread(ctx, ownerID)
	}
	var n int
	err := s.Pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM inbox_thread t
		 LEFT JOIN public.reservation r ON r.id = t.reservation_id
		 WHERE t.owner_user_id = $1 AND t.is_closed = false AND t.needs_host = true
		   AND (`+effectiveThreadApartmentExpr+`) = ANY($2)`,
		ownerID, allowedAptIDs,
	).Scan(&n)
	return n, err
}

func (s *PGStore) ListThreads(ctx context.Context, ownerID int64, filter string) ([]Thread, error) {
	clause, ok := threadFilters[filter]
	if !ok {
		clause = threadFilters["all"]
	}
	rows, err := s.Pool.Query(ctx, sqlListThreadsPrefix+clause+sqlListThreadsSuffix, ownerID)
	if err != nil {
		return nil, fmt.Errorf("inbox list threads: %w", err)
	}
	defer rows.Close()
	var out []Thread
	for rows.Next() {
		var t Thread
		if err := rows.Scan(&t.ID, &t.ApartmentID, &t.ReservationID, &t.Provider, &t.ExternalID, &t.Channel,
			&t.Guest, &t.IsInquiry, &t.NeedsHost, &t.LastMessageAt, &t.ApartmentName, &t.LastPreview); err != nil {
			return nil, fmt.Errorf("inbox scan thread: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *PGStore) GetThread(ctx context.Context, ownerID, threadID int64) (Thread, error) {
	var t Thread
	err := s.Pool.QueryRow(ctx, sqlGetThread, ownerID, threadID).Scan(&t.ID, &t.ApartmentID, &t.ReservationID,
		&t.Provider, &t.ExternalID, &t.Channel, &t.Guest, &t.IsInquiry, &t.NeedsHost, &t.LastMessageAt, &t.ApartmentName, &t.LastPreview)
	if errors.Is(err, pgx.ErrNoRows) {
		return Thread{}, ErrThreadNotFound
	}
	if err != nil {
		return Thread{}, fmt.Errorf("inbox get thread: %w", err)
	}
	return t, nil
}

func (s *PGStore) ListMessages(ctx context.Context, ownerID, threadID int64) ([]Message, error) {
	rows, err := s.Pool.Query(ctx, sqlListMessages, ownerID, threadID)
	if err != nil {
		return nil, fmt.Errorf("inbox list messages: %w", err)
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.ThreadID, &m.Sender, &m.Body, &m.State, &m.LeonKind, &m.SourcesJSON,
			&m.Upset, &m.HostSummary, &m.CreatedAt); err != nil {
			return nil, fmt.Errorf("inbox scan message: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// LinkThreadToBooking attaches a pre-booking Airbnb inquiry to its reservation.
// It returns false when the thread is already linked or belongs to another owner.
func (s *PGStore) LinkThreadToBooking(ctx context.Context, ownerID, threadID, reservationID int64, at string) (bool, error) {
	tag, err := s.Pool.Exec(ctx, sqlLinkThread, ownerID, threadID, reservationID, at)
	if err != nil {
		return false, fmt.Errorf("inbox link thread: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// TransitionMessageState moves one message from→to only when the state machine
// allows it and the row still holds from. The compare-and-set makes a duplicate
// submit lose the race instead of sending twice.
func (s *PGStore) TransitionMessageState(ctx context.Context, ownerID, messageID int64, from, to, at string) (bool, error) {
	if !statemachine.Allowed("inbox_message.state", from, to) {
		return false, nil
	}
	tag, err := s.Pool.Exec(ctx, sqlTransition, ownerID, messageID, from, to, at)
	if err != nil {
		return false, fmt.Errorf("inbox transition message: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// InsertDraft stores a Leon draft in the thread. It returns ErrThreadNotFound
// when the thread is not the owner's.
func (s *PGStore) InsertDraft(ctx context.Context, ownerID, threadID int64, body, kind, sourcesJSON, at string) (int64, error) {
	var id int64
	err := s.Pool.QueryRow(ctx, sqlInsertDraft, ownerID, threadID, body, kind, sourcesJSON, at).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrThreadNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("inbox insert draft: %w", err)
	}
	return id, nil
}

// SaveGuideCard writes a host-confirmed card. A nil apartmentID makes it the
// workspace default for every flat. A non-nil one must belong to the owner or
// the insert affects no rows.
func (s *PGStore) SaveGuideCard(ctx context.Context, ownerID int64, apartmentID *int64, card ai.DistillGuideProposal, at string) (int64, error) {
	var aptArg any
	if apartmentID != nil {
		aptArg = *apartmentID
	}
	var id int64
	err := s.Pool.QueryRow(ctx, sqlSaveGuideCard, aptArg, ownerID, card.Topic, card.Title, card.Location,
		card.Steps, card.WatchOut, at).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrThreadNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("inbox save guide card: %w", err)
	}
	return id, nil
}

// GetLeonSettings loads workspace_leon_settings with safe defaults when unset.
func (s *PGStore) GetLeonSettings(ctx context.Context, ownerID int64) (ai.WorkspaceLeonTone, error) {
	out := ai.WorkspaceLeonTone{Tone: "friendly", CzechAddressing: "vykani", AutoReplyLevel: 1}
	err := s.Pool.QueryRow(ctx,
		`SELECT tone, czech_addressing, auto_reply_level FROM workspace_leon_settings WHERE owner_user_id = $1`,
		ownerID,
	).Scan(&out.Tone, &out.CzechAddressing, &out.AutoReplyLevel)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	return out, err
}

// SaveLeonSettings upserts workspace_leon_settings for ownerID.
func (s *PGStore) SaveLeonSettings(ctx context.Context, ownerID int64, cfg ai.WorkspaceLeonTone, at string) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO workspace_leon_settings (owner_user_id, tone, czech_addressing, auto_reply_level, updated_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (owner_user_id) DO UPDATE SET
			tone = excluded.tone,
			czech_addressing = excluded.czech_addressing,
			auto_reply_level = excluded.auto_reply_level,
			updated_at = excluded.updated_at`,
		ownerID, cfg.Tone, cfg.CzechAddressing, cfg.AutoReplyLevel, at)
	return err
}

// ListWorkspaceGuideCards returns all workspace-default Guide cards (apartment_id IS NULL).
func (s *PGStore) ListWorkspaceGuideCards(ctx context.Context, ownerID int64) ([]WorkspaceGuideCard, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, topic, COALESCE(title, ''), COALESCE(location, ''),
		COALESCE(steps, ''), COALESCE(watch_out, ''), COALESCE(visibility, 'booked')
		FROM guide_item
		WHERE owner_user_id = $1 AND apartment_id IS NULL
		ORDER BY sort_order ASC, id ASC`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkspaceGuideCard
	for rows.Next() {
		var c WorkspaceGuideCard
		if err := rows.Scan(&c.ID, &c.Topic, &c.Title, &c.Location, &c.Steps, &c.WatchOut, &c.Visibility); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpsertWorkspaceGuideCard creates or updates a workspace-default Guide card
// (apartment_id IS NULL) strictly scoped to ownerID.
func (s *PGStore) UpsertWorkspaceGuideCard(ctx context.Context, ownerID int64, card WorkspaceGuideCard, at string) (int64, error) {
	if card.ID > 0 {
		var id int64
		err := s.Pool.QueryRow(ctx, `UPDATE guide_item
			SET topic = $3, title = $4, location = $5, steps = $6, watch_out = $7,
			    visibility = $8, state = 'done', updated_at = $9
			WHERE id = $1 AND owner_user_id = $2 AND apartment_id IS NULL
			RETURNING id`,
			card.ID, ownerID, card.Topic, card.Title, card.Location, card.Steps, card.WatchOut, card.Visibility, at,
		).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrThreadNotFound
		}
		return id, err
	}
	var id int64
	err := s.Pool.QueryRow(ctx, `INSERT INTO guide_item (
		apartment_id, owner_user_id, topic, kind, title, location, steps, watch_out,
		video_url, visibility, state, source, sort_order, created_at, updated_at
	) VALUES (NULL, $1, $2, 'custom', $3, $4, $5, $6, '', $7, 'done', 'host', 900, $8, $8)
	RETURNING id`,
		ownerID, card.Topic, card.Title, card.Location, card.Steps, card.WatchOut, card.Visibility, at,
	).Scan(&id)
	return id, err
}

// DeleteWorkspaceGuideCard deletes one workspace-default Guide card owned by ownerID.
func (s *PGStore) DeleteWorkspaceGuideCard(ctx context.Context, ownerID, cardID int64) (bool, error) {
	tag, err := s.Pool.Exec(ctx,
		`DELETE FROM guide_item WHERE id = $1 AND owner_user_id = $2 AND apartment_id IS NULL`,
		cardID, ownerID,
	)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// GuideApartmentOption is one apartment in the Guide tab's picker.
type GuideApartmentOption struct {
	ID   int64
	Name string
}

// ApartmentGuideItem is one guide card of an apartment, as the Guide tab's
// listing import panel reads it.
type ApartmentGuideItem struct {
	ID          int64
	ApartmentID int64
	Kind        string
	Topic       string
	Title       string
	Location    string
	Steps       string
	WatchOut    string
	State       string
	Source      string
}

// GuideImportStore is the optional read and write surface of the listing
// import panel on the Guide tab. PGStore implements it; stores without it
// render the panel without drafts or the checklist.
type GuideImportStore interface {
	ListGuideApartments(ctx context.Context, ownerID int64) ([]GuideApartmentOption, error)
	ListApartmentGuideItems(ctx context.Context, ownerID, apartmentID int64) ([]ApartmentGuideItem, error)
	GetApartmentGuideItem(ctx context.Context, ownerID, itemID int64) (ApartmentGuideItem, bool, error)
}

// ListGuideApartments returns the owner's active apartments, by name.
func (s *PGStore) ListGuideApartments(ctx context.Context, ownerID int64) ([]GuideApartmentOption, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, COALESCE(internal_name, '')
		FROM apartment
		WHERE owner_user_id = $1 AND COALESCE(archived_at, '') = ''
		ORDER BY internal_name ASC, id ASC`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GuideApartmentOption
	for rows.Next() {
		var a GuideApartmentOption
		if err := rows.Scan(&a.ID, &a.Name); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListApartmentGuideItems returns the guide cards of one apartment owned by ownerID.
func (s *PGStore) ListApartmentGuideItems(ctx context.Context, ownerID, apartmentID int64) ([]ApartmentGuideItem, error) {
	rows, err := s.Pool.Query(ctx, `SELECT gi.id, gi.apartment_id, gi.kind, gi.topic, COALESCE(gi.title, ''),
		COALESCE(gi.location, ''), COALESCE(gi.steps, ''), COALESCE(gi.watch_out, ''), gi.state, gi.source
		FROM guide_item gi
		JOIN apartment a ON a.id = gi.apartment_id
		WHERE gi.apartment_id = $2 AND a.owner_user_id = $1
		ORDER BY gi.sort_order ASC, gi.id ASC`, ownerID, apartmentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ApartmentGuideItem
	for rows.Next() {
		var it ApartmentGuideItem
		if err := rows.Scan(&it.ID, &it.ApartmentID, &it.Kind, &it.Topic, &it.Title, &it.Location, &it.Steps, &it.WatchOut, &it.State, &it.Source); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// GetApartmentGuideItem returns one guide card when it belongs to an apartment of ownerID.
func (s *PGStore) GetApartmentGuideItem(ctx context.Context, ownerID, itemID int64) (ApartmentGuideItem, bool, error) {
	var it ApartmentGuideItem
	err := s.Pool.QueryRow(ctx, `SELECT gi.id, gi.apartment_id, gi.kind, gi.topic, COALESCE(gi.title, ''),
		COALESCE(gi.location, ''), COALESCE(gi.steps, ''), COALESCE(gi.watch_out, ''), gi.state, gi.source
		FROM guide_item gi
		JOIN apartment a ON a.id = gi.apartment_id
		WHERE gi.id = $1 AND a.owner_user_id = $2`, itemID, ownerID).Scan(
		&it.ID, &it.ApartmentID, &it.Kind, &it.Topic, &it.Title, &it.Location, &it.Steps, &it.WatchOut, &it.State, &it.Source)
	if errors.Is(err, pgx.ErrNoRows) {
		return ApartmentGuideItem{}, false, nil
	}
	if err != nil {
		return ApartmentGuideItem{}, false, err
	}
	return it, true, nil
}

// ListPropertyJourneySettings returns per-property automated OTA check-in
// journey settings for all connected PMS properties owned by ownerID.
func (s *PGStore) ListPropertyJourneySettings(ctx context.Context, ownerID int64) ([]PropertyJourneySetting, error) {
	rows, err := s.Pool.Query(ctx, `SELECT pm.apartment_id, COALESCE(a.internal_name, ''),
		pm.chat_enabled, pm.auto_welcome_enabled, pm.auto_reminder_enabled
		FROM pms_property_map pm
		JOIN apartment a ON a.id = pm.apartment_id
		WHERE pm.owner_user_id = $1 AND a.owner_user_id = $1 AND a.archived_at IS NULL
		ORDER BY a.internal_name ASC, pm.apartment_id ASC`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PropertyJourneySetting
	for rows.Next() {
		var p PropertyJourneySetting
		if err := rows.Scan(&p.ApartmentID, &p.ApartmentName, &p.ChatEnabled, &p.AutoWelcomeEnabled, &p.AutoReminderEnabled); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SavePropertyJourneySettings updates per-property OTA welcome & reminder flags
// strictly for properties owned by ownerID.
func (s *PGStore) SavePropertyJourneySettings(ctx context.Context, ownerID int64, items []PropertyJourneySetting, at string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, it := range items {
		if _, err := tx.Exec(ctx, `UPDATE pms_property_map
			SET auto_welcome_enabled = $3, auto_reminder_enabled = $4, updated_at = $5
			WHERE owner_user_id = $1 AND apartment_id = $2`,
			ownerID, it.ApartmentID, it.AutoWelcomeEnabled, it.AutoReminderEnabled, at); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// decodeSources reads leon_sources_json, such as ["c12","c3"]. A bad value yields no chips.
func decodeSources(raw string) []string {
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}
