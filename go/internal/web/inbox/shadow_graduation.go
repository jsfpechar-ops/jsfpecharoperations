package inbox

import "context"

const shadowGraduationMinApprovals = 5

// LeonApprovalCounter is optional. A store that can count host-approved Leon
// drafts implements it; the graduation card stays hidden otherwise.
type LeonApprovalCounter interface {
	CountLeonApprovedDrafts(ctx context.Context, ownerID int64) (int, error)
}

// shadowGraduationCard is the quiet "turn on autopilot" card on the Leon tab.
// Its form posts every current Leon setting back, so the existing save path
// accepts it unchanged.
type shadowGraduationCard struct {
	Show            bool
	Approvals       int
	Tone            string
	CzechAddressing string
	Policy          leonPolicyForm
}

// shadowGraduationEligible shows the card only in suggest mode after the host
// approved enough Leon drafts to trust the replies.
func shadowGraduationEligible(autopilot bool, approvals int) bool {
	return !autopilot && approvals >= shadowGraduationMinApprovals
}

// CountLeonApprovedDrafts counts Leon replies the host approved to send.
func (s *PGStore) CountLeonApprovedDrafts(ctx context.Context, ownerID int64) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM inbox_message
		WHERE owner_user_id = $1 AND sender = 'leon' AND state = 'sent'
		AND send_actor IN ('host_manual_approve', 'host_manual_send')`, ownerID).Scan(&n)
	return n, err
}
