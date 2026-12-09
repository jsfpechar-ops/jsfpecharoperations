package ai

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/aigateway"
)

const (
	// HavelThreadRetentionDays is the automatic expiry window for saved Copilot threads.
	HavelThreadRetentionDays = 30
	// HavelProposalTTL is how long an unconfirmed Action Plan remains valid.
	HavelProposalTTL = 2 * time.Hour
	// HavelApprovalTTL is how long a host's recorded approval stays valid before execution.
	HavelApprovalTTL = 5 * time.Minute
	// HavelMaxThreadList is how many recent threads appear in the drawer switcher.
	HavelMaxThreadList = 25
)

// HavelThread is one persistent host Copilot conversation.
type HavelThread struct {
	ID          int64  `json:"id"`
	OwnerUserID int64  `json:"-"`
	Title       string `json:"title"`
	PageContext string `json:"page_context"`
	EntityKind  string `json:"entity_kind,omitempty"`
	EntityID    *int64 `json:"entity_id,omitempty"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
	ExpiresAt   string `json:"expires_at"`
}

// HavelThreadMessage is one persisted turn inside a HavelThread.
type HavelThreadMessage struct {
	ID        int64          `json:"id"`
	ThreadID  int64          `json:"thread_id"`
	Role      string         `json:"role"` // "host" | "havel" | "tool"
	Content   string         `json:"content"`
	Meta      map[string]any `json:"meta,omitempty"`
	CreatedAt string         `json:"created_at"`
}

// HavelProposalStep is one executable step inside a HavelActionProposal.
type HavelProposalStep struct {
	Type     string         `json:"type"`
	Tier     int            `json:"tier"` // 1 or 2
	Title    string         `json:"title"`
	Detail   string         `json:"detail,omitempty"`
	Warning  string         `json:"warning,omitempty"`
	Danger   bool           `json:"danger,omitempty"`
	Overlap  bool           `json:"overlap,omitempty"`
	Params   map[string]any `json:"params"`
	Editable []HavelField   `json:"editable,omitempty"`
}

// HavelStepResult records the verified outcome of one executed proposal step.
type HavelStepResult struct {
	Type       string         `json:"type"`
	OK         bool           `json:"ok"`
	Label      string         `json:"label"`
	Detail     string         `json:"detail,omitempty"`
	URL        string         `json:"url,omitempty"`
	NavigateTo string         `json:"navigate_to,omitempty"`
	Data       map[string]any `json:"data,omitempty"`
	Error      string         `json:"error,omitempty"`
}

// HavelActionProposal is a server-stored, owner-scoped, single-use action plan.
type HavelActionProposal struct {
	ID                  string              `json:"id"`
	ThreadID            *int64              `json:"thread_id,omitempty"`
	OwnerUserID         int64               `json:"-"`
	Tier                int                 `json:"tier"`
	Status              string              `json:"status"` // pending | confirmed | cancelled | expired | failed
	Summary             string              `json:"summary"`
	Steps               []HavelProposalStep `json:"steps"`
	Results             []HavelStepResult   `json:"results,omitempty"`
	NavigateTo          string              `json:"navigate_to,omitempty"`
	CreatedAt           string              `json:"created_at"`
	ExpiresAt           string              `json:"expires_at"`
	ExecutedAt          string              `json:"executed_at,omitempty"`
	Revision            int64               `json:"revision"`
	CanonicalDigest     string              `json:"-"`
	ApprovedByUserID    int64               `json:"-"`
	ApprovedAt          string              `json:"approved_at,omitempty"`
	ApprovalExpiresAt   string              `json:"-"`
	ApprovalDigest      string              `json:"-"`
	ExecutionLeaseUntil string              `json:"-"`
}

// CopilotStore wraps Postgres persistence for Havel Copilot threads and proposals.
type CopilotStore struct {
	Pool *pgxpool.Pool
}

func copilotTS(t time.Time) string {
	return t.UTC().Truncate(time.Second).Format(time.RFC3339)
}

func randomProposalID() string {
	var b [18]byte
	_, _ = rand.Read(b[:])
	return "hp_" + base64.RawURLEncoding.EncodeToString(b[:])
}

// Available reports whether migration 00030 tables exist in Postgres.
func (s CopilotStore) Available(ctx context.Context) bool {
	if s.Pool == nil {
		return false
	}
	var reg *string
	if err := s.Pool.QueryRow(ctx, `SELECT to_regclass('public.havel_thread')::text`).Scan(&reg); err != nil {
		return false
	}
	return reg != nil
}

// PurgeExpired removes threads past their 30-day retention window and marks
// stale unconfirmed proposals expired.
func (s CopilotStore) PurgeExpired(ctx context.Context, now time.Time) error {
	if !s.Available(ctx) {
		return nil
	}
	ts := copilotTS(now)
	if _, err := s.Pool.Exec(ctx, `DELETE FROM havel_thread WHERE expires_at < $1`, ts); err != nil {
		return err
	}
	if _, err := s.Pool.Exec(ctx, `UPDATE havel_action_proposal SET status = 'expired' WHERE status = 'pending' AND expires_at < $1`, ts); err != nil {
		return err
	}
	oldProposalCutoff := copilotTS(now.AddDate(0, 0, -7))
	_, err := s.Pool.Exec(ctx, `DELETE FROM havel_action_proposal WHERE thread_id IS NULL AND expires_at < $1`, oldProposalCutoff)
	return err
}

// CreateThread starts a new thread scoped to ownerID with 30-day expiry.
func (s CopilotStore) CreateThread(ctx context.Context, ownerID int64, title, pageCtx, entityKind string, entityID *int64, now time.Time) (HavelThread, error) {
	cleanTitle := clipRunes(strings.TrimSpace(aigateway.ScrubOutbound(title)), 90)
	if cleanTitle == "" {
		cleanTitle = "New conversation"
	}
	ts := copilotTS(now)
	exp := copilotTS(now.AddDate(0, 0, HavelThreadRetentionDays))
	var id int64
	err := s.Pool.QueryRow(ctx,
		`INSERT INTO havel_thread (owner_user_id, title, page_context, entity_kind, entity_id, created_at, updated_at, expires_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $6, $7) RETURNING id`,
		ownerID, cleanTitle, pageCtx, entityKind, entityID, ts, exp,
	).Scan(&id)
	if err != nil {
		return HavelThread{}, err
	}
	return HavelThread{
		ID: id, OwnerUserID: ownerID, Title: cleanTitle, PageContext: pageCtx,
		EntityKind: entityKind, EntityID: entityID, CreatedAt: ts, UpdatedAt: ts, ExpiresAt: exp,
	}, nil
}

// ListThreads returns recent non-expired threads for ownerID.
func (s CopilotStore) ListThreads(ctx context.Context, ownerID int64, now time.Time) ([]HavelThread, error) {
	if !s.Available(ctx) {
		return []HavelThread{}, nil
	}
	_ = s.PurgeExpired(ctx, now)
	rows, err := s.Pool.Query(ctx,
		`SELECT id, title, page_context, entity_kind, entity_id, created_at, updated_at, expires_at
		 FROM havel_thread WHERE owner_user_id = $1 AND expires_at >= $2
		 ORDER BY updated_at DESC, id DESC LIMIT $3`,
		ownerID, copilotTS(now), HavelMaxThreadList,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HavelThread{}
	for rows.Next() {
		var th HavelThread
		th.OwnerUserID = ownerID
		if err := rows.Scan(&th.ID, &th.Title, &th.PageContext, &th.EntityKind, &th.EntityID, &th.CreatedAt, &th.UpdatedAt, &th.ExpiresAt); err != nil {
			return nil, err
		}
		out = append(out, th)
	}
	return out, rows.Err()
}

// GetThread loads one thread verifying owner_user_id.
func (s CopilotStore) GetThread(ctx context.Context, ownerID, threadID int64, now time.Time) (*HavelThread, error) {
	if !s.Available(ctx) {
		return nil, nil
	}
	var th HavelThread
	th.OwnerUserID = ownerID
	err := s.Pool.QueryRow(ctx,
		`SELECT id, title, page_context, entity_kind, entity_id, created_at, updated_at, expires_at
		 FROM havel_thread WHERE id = $1 AND owner_user_id = $2 AND expires_at >= $3`,
		threadID, ownerID, copilotTS(now),
	).Scan(&th.ID, &th.Title, &th.PageContext, &th.EntityKind, &th.EntityID, &th.CreatedAt, &th.UpdatedAt, &th.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &th, nil
}

// DeleteThread immediately deletes a host's thread (cascade deletes messages & proposals).
func (s CopilotStore) DeleteThread(ctx context.Context, ownerID, threadID int64) (bool, error) {
	if !s.Available(ctx) {
		return false, nil
	}
	tag, err := s.Pool.Exec(ctx, `DELETE FROM havel_thread WHERE id = $1 AND owner_user_id = $2`, threadID, ownerID)
	return tag.RowsAffected() > 0, err
}

// AppendMessage persists one DLP-scrubbed turn and refreshes the thread expiry.
func (s CopilotStore) AppendMessage(ctx context.Context, ownerID, threadID int64, role, content string, meta map[string]any, now time.Time) (int64, error) {
	clean := aigateway.ScrubOutbound(strings.TrimSpace(content))
	metaBytes := []byte("{}")
	if len(meta) > 0 {
		if b, err := json.Marshal(meta); err == nil {
			metaBytes = b
		}
	}
	ts := copilotTS(now)
	exp := copilotTS(now.AddDate(0, 0, HavelThreadRetentionDays))
	var id int64
	if err := s.Pool.QueryRow(ctx,
		`INSERT INTO havel_message (thread_id, owner_user_id, role, content, meta_json, created_at)
		 VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		threadID, ownerID, role, clean, string(metaBytes), ts,
	).Scan(&id); err != nil {
		return 0, err
	}
	_, _ = s.Pool.Exec(ctx, `UPDATE havel_thread SET updated_at = $1, expires_at = $2 WHERE id = $3 AND owner_user_id = $4`, ts, exp, threadID, ownerID)
	return id, nil
}

// ListMessages loads chronological messages for one owned thread.
func (s CopilotStore) ListMessages(ctx context.Context, ownerID, threadID int64, limit int) ([]HavelThreadMessage, error) {
	if !s.Available(ctx) {
		return []HavelThreadMessage{}, nil
	}
	if limit <= 0 || limit > 80 {
		limit = 40
	}
	rows, err := s.Pool.Query(ctx,
		`SELECT id, role, content, meta_json, created_at FROM (
		   SELECT id, role, content, meta_json, created_at
		   FROM havel_message WHERE thread_id = $1 AND owner_user_id = $2
		   ORDER BY id DESC LIMIT $3
		 ) sub ORDER BY id ASC`,
		threadID, ownerID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HavelThreadMessage{}
	for rows.Next() {
		var m HavelThreadMessage
		var rawMeta string
		m.ThreadID = threadID
		if err := rows.Scan(&m.ID, &m.Role, &m.Content, &rawMeta, &m.CreatedAt); err != nil {
			return nil, err
		}
		if rawMeta != "" && rawMeta != "{}" {
			_ = json.Unmarshal([]byte(rawMeta), &m.Meta)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SaveProposal stores a new server-side Action Plan Proposal with 2-hour TTL.
func (s CopilotStore) SaveProposal(ctx context.Context, p HavelActionProposal, now time.Time) (HavelActionProposal, error) {
	if p.ID == "" {
		p.ID = randomProposalID()
	}
	p.Status = "pending"
	p.Revision = 1
	digest, err := CanonicalProposalDigest(p.OwnerUserID, p.Revision, p.Steps)
	if err != nil {
		return HavelActionProposal{}, err
	}
	p.CanonicalDigest = digest
	p.CreatedAt = copilotTS(now)
	p.ExpiresAt = copilotTS(now.Add(HavelProposalTTL))
	stepsRaw, err := json.Marshal(p.Steps)
	if err != nil {
		return HavelActionProposal{}, err
	}
	if s.Available(ctx) {
		_, err = s.Pool.Exec(ctx,
			`INSERT INTO havel_action_proposal (id, thread_id, owner_user_id, tier, status, summary, steps_json, result_json, created_at, expires_at, revision, canonical_digest)
			 VALUES ($1, $2, $3, $4, 'pending', $5, $6, '{}', $7, $8, $9, $10)`,
			p.ID, p.ThreadID, p.OwnerUserID, p.Tier, p.Summary, string(stepsRaw), p.CreatedAt, p.ExpiresAt, p.Revision, p.CanonicalDigest,
		)
		if err != nil {
			return HavelActionProposal{}, err
		}
	}
	return p, nil
}

// GetProposal loads one proposal verifying owner_user_id.
func (s CopilotStore) GetProposal(ctx context.Context, ownerID int64, proposalID string) (*HavelActionProposal, error) {
	if !s.Available(ctx) || proposalID == "" {
		return nil, nil
	}
	var p HavelActionProposal
	var stepsRaw, resRaw string
	var execAt *string
	p.OwnerUserID = ownerID
	err := s.Pool.QueryRow(ctx,
		`SELECT id, thread_id, tier, status, summary, steps_json, result_json, created_at, expires_at, executed_at, revision, canonical_digest, COALESCE(approved_by_user_id, 0), COALESCE(approved_at, ''), COALESCE(approval_expires_at, ''), COALESCE(approval_digest, ''), COALESCE(execution_lease_until, '')
		 FROM havel_action_proposal WHERE id = $1 AND owner_user_id = $2`,
		proposalID, ownerID,
	).Scan(&p.ID, &p.ThreadID, &p.Tier, &p.Status, &p.Summary, &stepsRaw, &resRaw, &p.CreatedAt, &p.ExpiresAt, &execAt,
		&p.Revision, &p.CanonicalDigest, &p.ApprovedByUserID, &p.ApprovedAt, &p.ApprovalExpiresAt, &p.ApprovalDigest, &p.ExecutionLeaseUntil)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if execAt != nil {
		p.ExecutedAt = *execAt
	}
	_ = json.Unmarshal([]byte(stepsRaw), &p.Steps)
	if resRaw != "" && resRaw != "{}" {
		var wrapper struct {
			Results    []HavelStepResult `json:"results"`
			NavigateTo string            `json:"navigate_to"`
		}
		if json.Unmarshal([]byte(resRaw), &wrapper) == nil {
			p.Results = wrapper.Results
			p.NavigateTo = wrapper.NavigateTo
		}
	}
	return &p, nil
}

// ClaimApprovedProposal records the host's approval of the merged steps and moves a
// pending, non-expired proposal at the expected revision to confirmed in one statement.
// It returns nil when nothing matched (wrong owner, stale revision, or already claimed).
func (s CopilotStore) ClaimApprovedProposal(ctx context.Context, ownerID, approvingUserID int64, proposalID string, expectedRevision int64, mergedSteps []HavelProposalStep, approvalDigest string, now time.Time) (*HavelActionProposal, error) {
	if !s.Available(ctx) {
		return nil, errors.New("proposals unavailable")
	}
	if approvingUserID <= 0 {
		return nil, errors.New("approval_missing")
	}
	digest, err := CanonicalProposalDigest(ownerID, expectedRevision, mergedSteps)
	if err != nil {
		return nil, err
	}
	if digest != approvalDigest {
		return nil, errors.New("approval_mismatch")
	}
	stepsRaw, err := json.Marshal(mergedSteps)
	if err != nil {
		return nil, err
	}
	ts := copilotTS(now)
	approvalExpiresAt := copilotTS(now.Add(HavelApprovalTTL))
	leaseUntil := copilotTS(now.Add(HavelExecutionLeaseTTL))
	var p HavelActionProposal
	err = s.Pool.QueryRow(ctx,
		`UPDATE havel_action_proposal
		 SET status = 'executing', executed_at = $4, steps_json = $5, canonical_digest = $6,
		     approved_by_user_id = $7, approved_at = $4, approval_expires_at = $8, approval_digest = $6,
		     execution_lease_until = $9
		 WHERE id = $1 AND owner_user_id = $2 AND status = 'pending' AND revision = $3 AND expires_at >= $4
		 RETURNING thread_id, tier, summary, created_at, expires_at`,
		proposalID, ownerID, expectedRevision, ts, string(stepsRaw), digest, approvingUserID, approvalExpiresAt, leaseUntil,
	).Scan(&p.ThreadID, &p.Tier, &p.Summary, &p.CreatedAt, &p.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.ID = proposalID
	p.OwnerUserID = ownerID
	p.Status = "executing"
	p.ExecutionLeaseUntil = leaseUntil
	p.Revision = expectedRevision
	p.Steps = mergedSteps
	p.ExecutedAt = ts
	p.CanonicalDigest = digest
	p.ApprovedByUserID = approvingUserID
	p.ApprovedAt = ts
	p.ApprovalExpiresAt = approvalExpiresAt
	p.ApprovalDigest = digest
	return &p, nil
}

// CanonicalProposalDigest binds an approval to owner, revision and the ordered
// step types and params; any later change to them yields a different digest.
func CanonicalProposalDigest(ownerID int64, revision int64, steps []HavelProposalStep) (string, error) {
	type canonStep struct {
		Type   string         `json:"type"`
		Params map[string]any `json:"params"`
	}
	cs := make([]canonStep, 0, len(steps))
	for _, s := range steps {
		cs = append(cs, canonStep{Type: s.Type, Params: s.Params})
	}
	raw, err := json.Marshal(struct {
		Owner    int64       `json:"owner_user_id"`
		Revision int64       `json:"revision"`
		Steps    []canonStep `json:"steps"`
	}{ownerID, revision, cs})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// FinishProposal records execution outcomes (and status "failed" if any step failed).
func (s CopilotStore) FinishProposal(ctx context.Context, ownerID int64, proposalID, status string, results []HavelStepResult, navigateTo string) error {
	if !s.Available(ctx) {
		return errors.New("proposals unavailable")
	}
	payload, err := json.Marshal(map[string]any{"results": results, "navigate_to": navigateTo})
	if err != nil {
		return err
	}
	tag, err := s.Pool.Exec(ctx,
		`UPDATE havel_action_proposal SET status = $3, result_json = $4, execution_lease_until = NULL
		 WHERE id = $1 AND owner_user_id = $2 AND status = 'executing'`,
		proposalID, ownerID, status, string(payload),
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errors.New("proposal_not_executing")
	}
	return nil
}

// ReclaimStaleExecution renews the lease of an executing proposal whose lease has expired.
// It returns nil when the proposal is not executing, its lease is still live, or the
// revision or approval digest no longer matches (another worker reclaimed it first).
func (s CopilotStore) ReclaimStaleExecution(ctx context.Context, ownerID int64, proposalID string, expectedRevision int64, approvalDigest string, now time.Time) (*HavelActionProposal, error) {
	if !s.Available(ctx) {
		return nil, errors.New("proposals unavailable")
	}
	tag, err := s.Pool.Exec(ctx,
		`UPDATE havel_action_proposal SET execution_lease_until = $5
		 WHERE id = $1 AND owner_user_id = $2 AND status = 'executing' AND revision = $3
		   AND approval_digest = $4 AND COALESCE(execution_lease_until, '') < $6`,
		proposalID, ownerID, expectedRevision, approvalDigest, copilotTS(now.Add(HavelExecutionLeaseTTL)), copilotTS(now),
	)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, nil
	}
	return s.GetProposal(ctx, ownerID, proposalID)
}

// HavelExecutionLeaseTTL bounds how long a crashed executor can hold a proposal in 'executing'.
const HavelExecutionLeaseTTL = 60 * time.Second

// ProposalStepOperationKey is the deterministic key for one step of one approved revision.
// Retries of the same approval reuse it, so side effects keyed by it are not repeated.
func ProposalStepOperationKey(proposalID string, revision int64, stepIndex int) string {
	return fmt.Sprintf("havel:%s:r%d:s%d", proposalID, revision, stepIndex)
}

// HavelStepOutcome is the durable record of one executed step of an approved revision.
type HavelStepOutcome struct {
	StepIndex    int
	OperationKey string
	StepType     string
	Status       string
	Result       HavelStepResult
	Error        string
}

func (s CopilotStore) LoadStepOutcomes(ctx context.Context, proposalID string, revision int64) (map[int]HavelStepOutcome, error) {
	out := map[int]HavelStepOutcome{}
	if !s.Available(ctx) {
		return nil, errors.New("proposals unavailable")
	}
	rows, err := s.Pool.Query(ctx,
		`SELECT step_index, operation_key, step_type, status, result_json, error_text
		 FROM havel_proposal_step_outcome WHERE proposal_id = $1 AND revision = $2`,
		proposalID, revision,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var o HavelStepOutcome
		var resRaw string
		if err := rows.Scan(&o.StepIndex, &o.OperationKey, &o.StepType, &o.Status, &resRaw, &o.Error); err != nil {
			return nil, err
		}
		if resRaw != "" && resRaw != "{}" {
			if err := json.Unmarshal([]byte(resRaw), &o.Result); err != nil {
				return nil, err
			}
		}
		out[o.StepIndex] = o
	}
	return out, rows.Err()
}

// BeginStepOutcome records that a step is about to run. An earlier 'executing' row from an
// interrupted attempt is reset; succeeded and failed rows are never overwritten.
func (s CopilotStore) BeginStepOutcome(ctx context.Context, proposalID string, revision int64, stepIndex int, opKey, stepType string, now time.Time) error {
	if !s.Available(ctx) {
		return errors.New("proposals unavailable")
	}
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO havel_proposal_step_outcome (proposal_id, revision, step_index, operation_key, step_type, status, started_at)
		 VALUES ($1, $2, $3, $4, $5, 'executing', $6)
		 ON CONFLICT (proposal_id, revision, step_index) DO UPDATE SET
		   status = 'executing', started_at = EXCLUDED.started_at, finished_at = NULL, error_text = ''
		 WHERE havel_proposal_step_outcome.status = 'executing'`,
		proposalID, revision, stepIndex, opKey, stepType, copilotTS(now),
	)
	return err
}

// FinishStepOutcome persists the terminal outcome of a step that BeginStepOutcome started.
func (s CopilotStore) FinishStepOutcome(ctx context.Context, proposalID string, revision int64, stepIndex int, status string, res HavelStepResult, errText string, now time.Time) error {
	if !s.Available(ctx) {
		return errors.New("proposals unavailable")
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return err
	}
	tag, err := s.Pool.Exec(ctx,
		`UPDATE havel_proposal_step_outcome SET status = $4, result_json = $5, error_text = $6, finished_at = $7
		 WHERE proposal_id = $1 AND revision = $2 AND step_index = $3 AND status = 'executing'`,
		proposalID, revision, stepIndex, status, string(raw), errText, copilotTS(now),
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errors.New("step_outcome_not_executing")
	}
	return nil
}

// CancelProposal marks a pending proposal cancelled.
func (s CopilotStore) CancelProposal(ctx context.Context, ownerID int64, proposalID string) (bool, error) {
	if !s.Available(ctx) {
		return false, nil
	}
	tag, err := s.Pool.Exec(ctx,
		`UPDATE havel_action_proposal SET status = 'cancelled' WHERE id = $1 AND owner_user_id = $2 AND status = 'pending'`,
		proposalID, ownerID,
	)
	return tag.RowsAffected() > 0, err
}

func clipRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}
