// Package team holds property-scoped team membership for Ultra workspaces.
package team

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
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	RoleOwner     = "owner"
	RoleManager   = "manager"
	RoleReception = "reception"
	RoleCleaner   = "cleaner"
	RoleReadOnly  = "read_only"
)

const (
	PermTeamManage     = "team.manage"
	PermBillingManage  = "billing.manage"
	PermPricingWrite   = "pricing.write"
	PermInboxWrite     = "inbox.write"
	PermStaysWrite     = "stays.write"
	PermCleaningWrite  = "cleaning.write"
	PermStatementsRead = "statements.read"
	PermCalendarRead   = "calendar.read"
)

var matrix = map[string]map[string]bool{
	RoleOwner: perms(PermTeamManage, PermBillingManage, PermPricingWrite, PermInboxWrite,
		PermStaysWrite, PermCleaningWrite, PermStatementsRead, PermCalendarRead),
	RoleManager:   perms(PermPricingWrite, PermInboxWrite, PermStaysWrite, PermCleaningWrite, PermStatementsRead, PermCalendarRead),
	RoleReception: perms(PermInboxWrite, PermStaysWrite, PermCalendarRead),
	RoleCleaner:   perms(PermCleaningWrite, PermCalendarRead),
	RoleReadOnly:  perms(PermStatementsRead, PermCalendarRead),
}

func perms(list ...string) map[string]bool {
	out := make(map[string]bool, len(list))
	for _, p := range list {
		out[p] = true
	}
	return out
}

const InviteTTL = 7 * 24 * time.Hour

var (
	ErrInvalidRole        = errors.New("team: invalid role")
	ErrInvalidEmail       = errors.New("team: invalid email")
	ErrApartmentNotOwned  = errors.New("team: apartment not owned by workspace")
	ErrInviteInvalid      = errors.New("team: invite invalid or already used")
	ErrInviteExpired      = errors.New("team: invite expired")
	ErrInviteWrongAccount = errors.New("team: invite belongs to a different account")
	ErrMemberNotFound     = errors.New("team: member not found")
	ErrMemberExists       = errors.New("team: member already invited")
	ErrNotMember          = errors.New("team: actor is not an active member")
)

// CanAccessApartment reports whether apartmentID is within allowed (empty means all properties).
func CanAccessApartment(allowed []int64, apartmentID int64) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, id := range allowed {
		if id == apartmentID {
			return true
		}
	}
	return false
}

// Can reports whether role may perform perm. Unknown roles get nothing.
func Can(role, perm string) bool {
	return matrix[role][perm]
}

// ValidRole reports whether role is one of the five known roles.
func ValidRole(role string) bool {
	_, ok := matrix[role]
	return ok
}

// Member is one row of workspace_member. MemberUserID is 0 until the invite is accepted.
type Member struct {
	ID           int64
	OwnerUserID  int64
	MemberUserID int64
	Email        string
	DisplayName  string
	Role         string
	ApartmentIDs []int64
	Status       string
	InvitedAt    string
	AcceptedAt   string
	RevokedAt    string
}

// PGStore reads and writes workspace_member.
type PGStore struct {
	Pool *pgxpool.Pool
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

type scanner interface {
	Scan(dest ...any) error
}

const memberColumns = `id, owner_user_id, COALESCE(member_user_id, 0), email, display_name, role,
	property_scope_json, status, invited_at, COALESCE(accepted_at, ''), COALESCE(revoked_at, '')`

func scanMember(s scanner) (Member, error) {
	var m Member
	var scope string
	if err := s.Scan(&m.ID, &m.OwnerUserID, &m.MemberUserID, &m.Email, &m.DisplayName, &m.Role,
		&scope, &m.Status, &m.InvitedAt, &m.AcceptedAt, &m.RevokedAt); err != nil {
		return Member{}, err
	}
	ids, err := parseScope(scope)
	if err != nil {
		return Member{}, err
	}
	m.ApartmentIDs = ids
	return m, nil
}

func parseScope(raw string) ([]int64, error) {
	ids := []int64{}
	if strings.TrimSpace(raw) == "" {
		return ids, nil
	}
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil, fmt.Errorf("team: bad property scope: %w", err)
	}
	if ids == nil {
		ids = []int64{}
	}
	return ids, nil
}

func uniqueIDs(in []int64) []int64 {
	seen := make(map[int64]bool, len(in))
	out := make([]int64, 0, len(in))
	for _, id := range in {
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func checkApartments(ctx context.Context, q querier, ownerID int64, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	var n int
	if err := q.QueryRow(ctx,
		`SELECT COUNT(*) FROM apartment WHERE owner_user_id = $1 AND id = ANY($2)`, ownerID, ids,
	).Scan(&n); err != nil {
		return err
	}
	if n != len(ids) {
		return ErrApartmentNotOwned
	}
	return nil
}

func newToken() (raw, hash string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	raw = base64.RawURLEncoding.EncodeToString(b)
	return raw, HashToken(raw), nil
}

// HashToken returns the SHA-256 hex digest stored in invite_token_hash.
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func stamp(at time.Time) string {
	return at.UTC().Format(time.RFC3339)
}

func writeAudit(ctx context.Context, q execer, ownerID, actorUserID int64, actorUsername, action, detail, at string) error {
	_, err := q.Exec(ctx,
		`INSERT INTO audit (at, actor, action, detail, owner_user_id, actor_user_id) VALUES ($1, $2, $3, $4, $5, NULLIF($6::bigint, 0))`,
		at, actorUsername, action, detail, ownerID, actorUserID)
	return err
}

// Invite creates an invited member and returns the one-time raw token. Only its hash is stored.
func (s *PGStore) Invite(ctx context.Context, ownerID, actorUserID int64, actorUsername, email, displayName, role string, apartmentIDs []int64, now time.Time) (int64, string, error) {
	if !ValidRole(role) || role == RoleOwner {
		return 0, "", ErrInvalidRole
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || !strings.Contains(email, "@") {
		return 0, "", ErrInvalidEmail
	}
	ids := uniqueIDs(apartmentIDs)
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, "", err
	}
	defer tx.Rollback(ctx)
	if err := checkApartments(ctx, tx, ownerID, ids); err != nil {
		return 0, "", err
	}
	raw, hash, err := newToken()
	if err != nil {
		return 0, "", err
	}
	scope, err := json.Marshal(ids)
	if err != nil {
		return 0, "", err
	}
	ts := stamp(now)
	exp := stamp(now.Add(InviteTTL))
	var memberID int64
	err = tx.QueryRow(ctx, `INSERT INTO workspace_member
		(owner_user_id, email, display_name, role, property_scope_json, invite_token_hash, invite_expires_at, status,
		 invited_by_user_id, invited_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 'invited', $8, $9, $9) RETURNING id`,
		ownerID, email, strings.TrimSpace(displayName), role, string(scope), hash, exp, actorUserID, ts,
	).Scan(&memberID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return 0, "", ErrMemberExists
		}
		return 0, "", err
	}
	if err := writeAudit(ctx, tx, ownerID, actorUserID, actorUsername, "team_member_invited",
		fmt.Sprintf("member_id=%d role=%s apartments=%d", memberID, role, len(ids)), ts); err != nil {
		return 0, "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, "", err
	}
	return memberID, raw, nil
}

// AcceptInvite activates the invite behind rawToken for memberUserID.
// Enforces single-use token, 7-day expiry, intended account email match, and
// one active membership per (owner_user_id, member_user_id).
func (s *PGStore) AcceptInvite(ctx context.Context, rawToken string, memberUserID int64, actorUsername string, now time.Time) (Member, error) {
	if rawToken == "" || memberUserID <= 0 {
		return Member{}, ErrInviteInvalid
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Member{}, err
	}
	defer tx.Rollback(ctx)

	var accUsername, accEmail string
	err = tx.QueryRow(ctx, `SELECT username, COALESCE(email, '') FROM user_account WHERE id = $1 AND active = 1`, memberUserID).Scan(&accUsername, &accEmail)
	if errors.Is(err, pgx.ErrNoRows) {
		return Member{}, ErrInviteWrongAccount
	}
	if err != nil {
		return Member{}, err
	}

	var invID, invOwner int64
	var invEmail, invExpires string
	err = tx.QueryRow(ctx, `SELECT id, owner_user_id, email, COALESCE(invite_expires_at, '')
		FROM workspace_member
		WHERE invite_token_hash = $1 AND status = 'invited'
		FOR UPDATE`, HashToken(rawToken)).Scan(&invID, &invOwner, &invEmail, &invExpires)
	if errors.Is(err, pgx.ErrNoRows) {
		return Member{}, ErrInviteInvalid
	}
	if err != nil {
		return Member{}, err
	}

	ts := stamp(now)
	if invExpires != "" && invExpires <= ts {
		return Member{}, ErrInviteExpired
	}
	if invOwner == memberUserID {
		return Member{}, ErrInviteWrongAccount
	}
	wantEmail := strings.ToLower(strings.TrimSpace(invEmail))
	candEmail := strings.ToLower(strings.TrimSpace(accEmail))
	candUser := strings.ToLower(strings.TrimSpace(accUsername))
	if wantEmail != candEmail && wantEmail != candUser {
		return Member{}, ErrInviteWrongAccount
	}

	m, err := scanMember(tx.QueryRow(ctx, `UPDATE workspace_member
		SET status = 'active', member_user_id = $2, invite_token_hash = '', accepted_at = $3, updated_at = $3
		WHERE id = $1 AND status = 'invited'
		RETURNING `+memberColumns, invID, memberUserID, ts))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return Member{}, ErrMemberExists
		}
		return Member{}, err
	}
	if err := writeAudit(ctx, tx, m.OwnerUserID, memberUserID, actorUsername, "team_member_accepted",
		fmt.Sprintf("member_id=%d role=%s", m.ID, m.Role), ts); err != nil {
		return Member{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Member{}, err
	}
	return m, nil
}

// ListMembers returns every member row of the workspace, newest last.
func (s *PGStore) ListMembers(ctx context.Context, ownerID int64) ([]Member, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+memberColumns+` FROM workspace_member
		WHERE owner_user_id = $1 ORDER BY id`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Member{}
	for rows.Next() {
		m, err := scanMember(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// UpdateRoleAndScope changes a live member's role and property list.
func (s *PGStore) UpdateRoleAndScope(ctx context.Context, ownerID, memberID int64, role string, apartmentIDs []int64, actorUsername string, now time.Time) error {
	return s.UpdateRoleAndScopeByActor(ctx, ownerID, memberID, role, apartmentIDs, 0, actorUsername, now)
}

// UpdateRoleAndScopeByActor updates role and scope while recording actorUserID in audit.
func (s *PGStore) UpdateRoleAndScopeByActor(ctx context.Context, ownerID, memberID int64, role string, apartmentIDs []int64, actorUserID int64, actorUsername string, now time.Time) error {
	if !ValidRole(role) || role == RoleOwner {
		return ErrInvalidRole
	}
	ids := uniqueIDs(apartmentIDs)
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := checkApartments(ctx, tx, ownerID, ids); err != nil {
		return err
	}
	scope, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	ts := stamp(now)
	tag, err := tx.Exec(ctx, `UPDATE workspace_member SET role = $3, property_scope_json = $4, updated_at = $5
		WHERE id = $1 AND owner_user_id = $2 AND status <> 'revoked'`,
		memberID, ownerID, role, string(scope), ts)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrMemberNotFound
	}
	if err := writeAudit(ctx, tx, ownerID, actorUserID, actorUsername, "team_member_updated",
		fmt.Sprintf("member_id=%d role=%s apartments=%d", memberID, role, len(ids)), ts); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Revoke ends a member's access and drops any pending invite token. It reports whether a row changed.
func (s *PGStore) Revoke(ctx context.Context, ownerID, memberID int64, actorUsername string, now time.Time) (bool, error) {
	return s.RevokeByActor(ctx, ownerID, memberID, 0, actorUsername, now)
}

// RevokeByActor revokes access while recording actorUserID in audit.
func (s *PGStore) RevokeByActor(ctx context.Context, ownerID, memberID, actorUserID int64, actorUsername string, now time.Time) (bool, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	ts := stamp(now)
	tag, err := tx.Exec(ctx, `UPDATE workspace_member
		SET status = 'revoked', invite_token_hash = '', revoked_at = $3, updated_at = $3
		WHERE id = $1 AND owner_user_id = $2 AND status <> 'revoked'`, memberID, ownerID, ts)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if err := writeAudit(ctx, tx, ownerID, actorUserID, actorUsername, "team_member_revoked",
		fmt.Sprintf("member_id=%d", memberID), ts); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// MemberWorkspace describes one team workspace an account may switch into.
type MemberWorkspace struct {
	OwnerUserID   int64
	WorkspaceName string
	Role          string
}

// ListMemberWorkspaces returns active team workspaces that memberUserID belongs to.
func (s *PGStore) ListMemberWorkspaces(ctx context.Context, memberUserID int64) ([]MemberWorkspace, error) {
	rows, err := s.Pool.Query(ctx, `SELECT wm.owner_user_id, COALESCE(NULLIF(u.display_name, ''), u.username), wm.role
		FROM workspace_member wm
		JOIN user_account u ON u.id = wm.owner_user_id AND u.active = 1
		WHERE wm.member_user_id = $1 AND wm.status = 'active'
		ORDER BY wm.owner_user_id`, memberUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MemberWorkspace{}
	for rows.Next() {
		var w MemberWorkspace
		if err := rows.Scan(&w.OwnerUserID, &w.WorkspaceName, &w.Role); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// ActorRole resolves what actorUserID may do in workspaceOwnerID's workspace.
// The owner gets all properties. Other actors need an active member row.
func (s *PGStore) ActorRole(ctx context.Context, workspaceOwnerID, actorUserID int64) (string, []int64, bool, error) {
	if actorUserID == workspaceOwnerID {
		return RoleOwner, nil, true, nil
	}
	if actorUserID <= 0 {
		return "", nil, false, ErrNotMember
	}
	var role, scope string
	err := s.Pool.QueryRow(ctx, `SELECT role, property_scope_json FROM workspace_member
		WHERE owner_user_id = $1 AND member_user_id = $2 AND status = 'active'`,
		workspaceOwnerID, actorUserID).Scan(&role, &scope)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, false, ErrNotMember
	}
	if err != nil {
		return "", nil, false, err
	}
	ids, err := parseScope(scope)
	if err != nil {
		return "", nil, false, err
	}
	return role, ids, false, nil
}
