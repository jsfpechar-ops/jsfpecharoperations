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

const threadColumns = `id, apartment_id, reservation_id, provider, external_thread_id, channel_name,
guest_display_name, is_inquiry, needs_host, last_message_at`

// threadFilters maps a validated filter name to its WHERE suffix. Callers never
// pass SQL text; they pass one of these keys.
var threadFilters = map[string]string{
	"needs_me":  ` AND needs_host = true`,
	"all":       ``,
	"inquiries": ` AND is_inquiry = true`,
}

var (
	sqlListThreadsPrefix = `SELECT ` + threadColumns + ` FROM inbox_thread WHERE owner_user_id = $1 AND is_closed = false`
	sqlListThreadsSuffix = ` ORDER BY last_message_at DESC, id DESC LIMIT 200`
	sqlGetThread         = `SELECT ` + threadColumns + ` FROM inbox_thread WHERE owner_user_id = $1 AND id = $2`
	sqlListMessages      = `SELECT id, thread_id, sender, body, state, leon_kind, leon_sources_json, leon_upset, leon_host_summary
FROM (
	SELECT id, thread_id, sender, body, state, leon_kind, leon_sources_json, leon_upset, leon_host_summary, created_at
	FROM inbox_message WHERE owner_user_id = $1 AND thread_id = $2
	ORDER BY created_at DESC, id DESC LIMIT 200
) recent ORDER BY created_at ASC, id ASC`
	sqlGetMessage = `SELECT id, thread_id, sender, body, state, leon_kind, leon_sources_json, leon_upset, leon_host_summary
FROM inbox_message WHERE owner_user_id = $1 AND thread_id = $2 AND id = $3`
	sqlLinkThread = `UPDATE inbox_thread SET reservation_id = $3, is_inquiry = false, updated_at = $4
WHERE owner_user_id = $1 AND id = $2 AND reservation_id IS NULL
AND EXISTS (SELECT 1 FROM public.reservation r JOIN public.apartment a ON a.id = r.apartment_id WHERE r.id = $3 AND a.owner_user_id = $1)`
	sqlTransition = `UPDATE inbox_message SET state = $4::text,
sent_at = CASE WHEN $4::text = 'sent' THEN $5::text ELSE sent_at END
WHERE owner_user_id = $1 AND id = $2 AND state = $3`
	sqlInsertDraft = `INSERT INTO inbox_message (thread_id, owner_user_id, external_message_id, sender, body, state,
leon_kind, leon_sources_json, leon_upset, leon_host_summary, last_error, created_at, sent_at)
SELECT t.id, t.owner_user_id, '', 'leon', $3::text, 'draft', $4::text, $5::text, false, '', '', $6::text, NULL
FROM inbox_thread t WHERE t.owner_user_id = $1 AND t.id = $2
RETURNING id`
	sqlSaveGuideCard = `INSERT INTO guide_item (apartment_id, owner_user_id, topic, kind, title, location, steps, watch_out,
video_url, visibility, state, source, sort_order, created_at, updated_at)
SELECT $1::bigint, $2::bigint, $3::text, 'custom', $4::text, $5::text, $6::text, $7::text,
'', 'booked', 'done', 'host', 900, $8::text, $8::text
WHERE $1::bigint IS NULL OR EXISTS (SELECT 1 FROM public.apartment a WHERE a.id = $1::bigint AND a.owner_user_id = $2::bigint)
RETURNING id`
)

// MessageGetter looks up a single message directly without capping at the displayed page.
type MessageGetter interface {
	GetMessage(ctx context.Context, ownerID, threadID, messageID int64) (Message, bool, error)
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

// MessageSentRecorder persists Channex's returned external_message_id when
// marking an outbound message sent.
type MessageSentRecorder interface {
	MarkMessageSentWithID(ctx context.Context, ownerID, messageID int64, externalMessageID, at string) (bool, error)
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

// PGStore is the Postgres implementation of InboxStore.
type PGStore struct {
	Pool *pgxpool.Pool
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
			&t.Guest, &t.IsInquiry, &t.NeedsHost, &t.LastMessageAt); err != nil {
			return nil, fmt.Errorf("inbox scan thread: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *PGStore) GetThread(ctx context.Context, ownerID, threadID int64) (Thread, error) {
	var t Thread
	err := s.Pool.QueryRow(ctx, sqlGetThread, ownerID, threadID).Scan(&t.ID, &t.ApartmentID, &t.ReservationID,
		&t.Provider, &t.ExternalID, &t.Channel, &t.Guest, &t.IsInquiry, &t.NeedsHost, &t.LastMessageAt)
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
			&m.Upset, &m.HostSummary); err != nil {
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

// decodeSources reads leon_sources_json, such as ["c12","c3"]. A bad value yields no chips.
func decodeSources(raw string) []string {
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}
