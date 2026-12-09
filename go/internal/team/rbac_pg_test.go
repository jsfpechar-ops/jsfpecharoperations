package team

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
)

var testNow = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

func mkUser(t *testing.T, pool *pgxpool.Pool, name string) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ($1, 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`, name,
	).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func mkApt(t *testing.T, pool *pgxpool.Pool, owner int64, name string) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin,
		 uby_idub, uby_ws_user, uby_ws_password_enc, stay_fee_rate_czk, stay_fee_collect, lock_provider, lock_id, created_at)
		 VALUES ($1, $2, 1, $3, '111111', 'IDUB-' || $3, 'u', 'p', 50, 0, 'ttlock', 'lock-' || $3, '2026-01-01T00:00:00Z')
		 RETURNING id`, owner, name, fmt.Sprintf("tok-%s-%d", name, owner),
	).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestRoleMatrixLeastPrivilege(t *testing.T) {
	cases := map[string][]string{
		RoleOwner:     {PermTeamManage, PermBillingManage, PermPricingWrite, PermInboxWrite, PermStaysWrite, PermCleaningWrite, PermStatementsRead, PermCalendarRead},
		RoleManager:   {PermPricingWrite, PermInboxWrite, PermStaysWrite, PermCleaningWrite, PermStatementsRead, PermCalendarRead},
		RoleReception: {PermInboxWrite, PermStaysWrite, PermCalendarRead},
		RoleCleaner:   {PermCleaningWrite, PermCalendarRead},
		RoleReadOnly:  {PermStatementsRead, PermCalendarRead},
	}
	all := []string{PermTeamManage, PermBillingManage, PermPricingWrite, PermInboxWrite, PermStaysWrite, PermCleaningWrite, PermStatementsRead, PermCalendarRead}
	for role, allowed := range cases {
		want := map[string]bool{}
		for _, p := range allowed {
			want[p] = true
		}
		for _, p := range all {
			if got := Can(role, p); got != want[p] {
				t.Fatalf("Can(%s,%s)=%v want %v", role, p, got, want[p])
			}
		}
	}
	if Can("bogus", PermCalendarRead) || Can("", PermCalendarRead) {
		t.Fatal("unknown role must get nothing")
	}
	if ValidRole("admin") || !ValidRole(RoleReadOnly) {
		t.Fatal("ValidRole wrong")
	}
}

func TestInviteAcceptUpdateRevokeLifecycle(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	s := &PGStore{Pool: pool}
	owner := mkUser(t, pool, "owner-team@example.com")
	invitee := mkUser(t, pool, "reception-team@example.com")
	aptA := mkApt(t, pool, owner, "A")
	aptB := mkApt(t, pool, owner, "B")

	memberID, raw, err := s.Invite(ctx, owner, owner, "owner-team@example.com", " Reception@Example.com ", "Recep", RoleReception, []int64{aptA, aptA}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) < 40 {
		t.Fatalf("token too short: %d", len(raw))
	}
	var stored, status string
	if err := pool.QueryRow(ctx, `SELECT invite_token_hash, status FROM workspace_member WHERE id=$1`, memberID).Scan(&stored, &status); err != nil {
		t.Fatal(err)
	}
	if stored != HashToken(raw) || strings.Contains(stored, raw) || status != "invited" {
		t.Fatal("token must be stored only as its SHA-256 hash")
	}

	if _, _, err := s.Invite(ctx, owner, owner, "owner-team@example.com", "x@example.com", "", RoleManager, []int64{aptB + 999}, testNow); !errors.Is(err, ErrApartmentNotOwned) {
		t.Fatalf("unknown apartment: %v", err)
	}
	if _, _, err := s.Invite(ctx, owner, owner, "owner-team@example.com", "y@example.com", "", RoleOwner, nil, testNow); !errors.Is(err, ErrInvalidRole) {
		t.Fatalf("owner invite: %v", err)
	}
	if _, _, err := s.Invite(ctx, owner, owner, "owner-team@example.com", "not-an-email", "", RoleManager, nil, testNow); !errors.Is(err, ErrInvalidEmail) {
		t.Fatalf("bad email: %v", err)
	}
	if _, _, err := s.Invite(ctx, owner, owner, "owner-team@example.com", "reception@example.com", "", RoleManager, nil, testNow); !errors.Is(err, ErrMemberExists) {
		t.Fatalf("duplicate live invite: %v", err)
	}

	if _, err := s.AcceptInvite(ctx, raw, owner, "owner-team@example.com", testNow); !errors.Is(err, ErrInviteWrongAccount) {
		t.Fatalf("owner must not accept own invite: %v", err)
	}
	wrongUser := mkUser(t, pool, "stranger@example.com")
	if _, err := s.AcceptInvite(ctx, raw, wrongUser, "stranger@example.com", testNow); !errors.Is(err, ErrInviteWrongAccount) {
		t.Fatalf("wrong email account must be rejected: %v", err)
	}
	// Expired invite check (after 7-day InviteTTL).
	if _, err := s.AcceptInvite(ctx, raw, invitee, "reception@example.com", testNow.Add(InviteTTL+time.Second)); !errors.Is(err, ErrInviteExpired) {
		t.Fatalf("expired invite must be rejected: %v", err)
	}
	// Ensure invitee user's email matches the invited address before accepting.
	if _, err := pool.Exec(ctx, `UPDATE user_account SET email = 'reception@example.com' WHERE id = $1`, invitee); err != nil {
		t.Fatal(err)
	}
	m, err := s.AcceptInvite(ctx, raw, invitee, "reception-team@example.com", testNow)
	if err != nil {
		t.Fatal(err)
	}
	if m.Status != "active" || m.MemberUserID != invitee || m.Role != RoleReception || len(m.ApartmentIDs) != 1 || m.ApartmentIDs[0] != aptA {
		t.Fatalf("accepted member wrong: %+v", m)
	}
	if _, err := s.AcceptInvite(ctx, raw, invitee, "reception-team@example.com", testNow); !errors.Is(err, ErrInviteInvalid) {
		t.Fatal("token must be single use")
	}

	role, ids, all, err := s.ActorRole(ctx, owner, invitee)
	if err != nil || role != RoleReception || all || len(ids) != 1 || ids[0] != aptA {
		t.Fatalf("ActorRole member: %s %v %v %v", role, ids, all, err)
	}
	role, ids, all, err = s.ActorRole(ctx, owner, owner)
	if err != nil || role != RoleOwner || !all || ids != nil {
		t.Fatalf("ActorRole owner: %s %v %v %v", role, ids, all, err)
	}
	if _, _, _, err := s.ActorRole(ctx, owner, 999999); !errors.Is(err, ErrNotMember) {
		t.Fatalf("stranger: %v", err)
	}
	other := mkUser(t, pool, "other-owner-team@example.com")
	if _, _, _, err := s.ActorRole(ctx, other, invitee); !errors.Is(err, ErrNotMember) {
		t.Fatalf("cross-tenant membership leaked: %v", err)
	}

	if err := s.UpdateRoleAndScope(ctx, owner, memberID, RoleCleaner, []int64{aptA, aptB}, "owner-team@example.com", testNow); err != nil {
		t.Fatal(err)
	}
	role, ids, _, _ = s.ActorRole(ctx, owner, invitee)
	if role != RoleCleaner || len(ids) != 2 {
		t.Fatalf("role change not applied: %s %v", role, ids)
	}
	if err := s.UpdateRoleAndScope(ctx, other, memberID, RoleManager, nil, "other", testNow); !errors.Is(err, ErrMemberNotFound) {
		t.Fatalf("cross-tenant update: %v", err)
	}
	if err := s.UpdateRoleAndScope(ctx, owner, memberID, RoleOwner, nil, "owner", testNow); !errors.Is(err, ErrInvalidRole) {
		t.Fatalf("promote to owner: %v", err)
	}

	list, err := s.ListMembers(ctx, owner)
	if err != nil || len(list) != 1 || list[0].Role != RoleCleaner {
		t.Fatalf("ListMembers: %+v %v", list, err)
	}
	if other, err := s.ListMembers(ctx, other); err != nil || len(other) != 0 {
		t.Fatalf("tenant isolation in list: %+v %v", other, err)
	}

	if changed, err := s.Revoke(ctx, other, memberID, "other", testNow); err != nil || changed {
		t.Fatalf("cross-tenant revoke changed=%v err=%v", changed, err)
	}
	if changed, err := s.Revoke(ctx, owner, memberID, "owner-team@example.com", testNow); err != nil || !changed {
		t.Fatalf("revoke: %v %v", changed, err)
	}
	if changed, _ := s.Revoke(ctx, owner, memberID, "owner-team@example.com", testNow); changed {
		t.Fatal("second revoke must not change")
	}
	if _, _, _, err := s.ActorRole(ctx, owner, invitee); !errors.Is(err, ErrNotMember) {
		t.Fatal("revoked member must lose access")
	}

	var actions int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM audit WHERE owner_user_id=$1 AND action IN
		('team_member_invited','team_member_accepted','team_member_updated','team_member_revoked')`, owner).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if actions != 4 {
		t.Fatalf("expected 4 audit rows (invite, accept, update, revoke) got %d", actions)
	}
	var detail string
	if err := pool.QueryRow(ctx, `SELECT detail FROM audit WHERE owner_user_id=$1 AND action='team_member_invited'`, owner).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(detail, raw) || strings.Contains(detail, "@") {
		t.Fatal("audit detail must not hold the token or the email")
	}
}

func TestInviteAcceptedTokenRevokedClearsHash(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	s := &PGStore{Pool: pool}
	owner := mkUser(t, pool, "owner-rev@example.com")
	mem := mkUser(t, pool, "member-rev@example.com")
	memberID, raw, err := s.Invite(ctx, owner, owner, "owner-rev@example.com", "rev@example.com", "", RoleReadOnly, nil, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Revoke(ctx, owner, memberID, "owner-rev@example.com", testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AcceptInvite(ctx, raw, mem, "member-rev@example.com", testNow); !errors.Is(err, ErrInviteInvalid) {
		t.Fatalf("revoked invite accepted: %v", err)
	}
	var hash string
	if err := pool.QueryRow(ctx, `SELECT invite_token_hash FROM workspace_member WHERE id=$1`, memberID).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if hash != "" {
		t.Fatal("revoke must clear the token hash")
	}
}
