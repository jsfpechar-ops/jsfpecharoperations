package reviews

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PGStore keeps reviews in pms_review. Every query filters by owner_user_id.
type PGStore struct{ Pool *pgxpool.Pool }

const reviewCols = `id, owner_user_id, COALESCE(apartment_id, 0), COALESCE(reservation_id, 0),
	provider, external_review_id, ota_name, overall_score, score_scale, scores_json,
	reviewer_name, content, draft_reply, reply_text, is_replied, received_at, COALESCE(replied_at, '')`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanReview(s rowScanner) (Review, error) {
	var rv Review
	err := s.Scan(&rv.ID, &rv.OwnerUserID, &rv.ApartmentID, &rv.ReservationID,
		&rv.Provider, &rv.ExternalID, &rv.OTAName, &rv.OverallScore, &rv.ScoreScale, &rv.ScoresJSON,
		&rv.ReviewerName, &rv.Content, &rv.DraftReply, &rv.ReplyText, &rv.IsReplied,
		&rv.ReceivedAt, &rv.RepliedAt)
	return rv, err
}

func stamp(at time.Time) string {
	return at.UTC().Format("2006-01-02T15:04:05+00:00")
}

func (s PGStore) Upsert(ctx context.Context, in ReviewInput, at time.Time) (int64, error) {
	var id int64
	err := s.Pool.QueryRow(ctx, `
INSERT INTO pms_review (owner_user_id, apartment_id, reservation_id, provider, external_review_id,
	ota_name, overall_score, score_scale, scores_json, reviewer_name, content,
	received_at, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $13)
ON CONFLICT (owner_user_id, provider, external_review_id) DO UPDATE SET
	apartment_id = EXCLUDED.apartment_id, reservation_id = EXCLUDED.reservation_id,
	ota_name = EXCLUDED.ota_name, overall_score = EXCLUDED.overall_score,
	score_scale = EXCLUDED.score_scale, scores_json = EXCLUDED.scores_json,
	reviewer_name = EXCLUDED.reviewer_name, content = EXCLUDED.content,
	received_at = EXCLUDED.received_at, updated_at = EXCLUDED.updated_at
RETURNING id`,
		in.OwnerUserID, in.ApartmentID, in.ReservationID, in.Provider, in.ExternalID,
		in.OTAName, in.OverallScore, in.ScoreScale, in.ScoresJSON, in.ReviewerName, in.Content,
		in.ReceivedAt, stamp(at)).Scan(&id)
	return id, err
}

func (s PGStore) List(ctx context.Context, ownerID int64, replied bool) ([]Review, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+reviewCols+` FROM pms_review
WHERE owner_user_id = $1 AND is_replied = $2 ORDER BY received_at DESC, id DESC LIMIT 100`, ownerID, replied)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Review
	for rows.Next() {
		rv, err := scanReview(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rv)
	}
	return out, rows.Err()
}

func (s PGStore) Get(ctx context.Context, ownerID, id int64) (Review, error) {
	rv, err := scanReview(s.Pool.QueryRow(ctx,
		`SELECT `+reviewCols+` FROM pms_review WHERE id = $1 AND owner_user_id = $2`, id, ownerID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Review{}, ErrNotFound
	}
	return rv, err
}

func (s PGStore) SaveDraft(ctx context.Context, ownerID, id int64, draft string, at time.Time) error {
	return s.exec(ctx, `UPDATE pms_review SET draft_reply = $3, updated_at = $4
WHERE id = $1 AND owner_user_id = $2`, id, ownerID, draft, stamp(at))
}

// ReplyClaimer atomically claims a review before calling the provider so two
// concurrent reply submissions never double-post to an OTA.
type ReplyClaimer interface {
	ClaimReply(ctx context.Context, ownerID, id int64, at time.Time) (bool, error)
	MarkReplyOutcome(ctx context.Context, ownerID, id int64, state, errMsg string, at time.Time) error
}

func (s PGStore) ClaimReply(ctx context.Context, ownerID, id int64, at time.Time) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `UPDATE pms_review SET reply_state = 'replying', updated_at = $3
WHERE id = $1 AND owner_user_id = $2 AND is_replied = false AND reply_state IN ('pending', 'failed')`,
		id, ownerID, stamp(at))
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

func (s PGStore) MarkReplyOutcome(ctx context.Context, ownerID, id int64, state, errMsg string, at time.Time) error {
	return s.exec(ctx, `UPDATE pms_review SET reply_state = $3, reply_error = $4, updated_at = $5
WHERE id = $1 AND owner_user_id = $2 AND reply_state = 'replying'`,
		id, ownerID, state, errMsg, stamp(at))
}

func (s PGStore) MarkReplied(ctx context.Context, ownerID, id int64, reply string, at time.Time) error {
	return s.exec(ctx, `UPDATE pms_review SET is_replied = true, reply_state = 'replied', reply_error = '', reply_text = $3, replied_at = $4, updated_at = $4
WHERE id = $1 AND owner_user_id = $2`, id, ownerID, reply, stamp(at))
}

func (s PGStore) exec(ctx context.Context, sql string, args ...any) error {
	tag, err := s.Pool.Exec(ctx, sql, args...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
