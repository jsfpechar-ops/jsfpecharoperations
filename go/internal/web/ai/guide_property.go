package ai

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// PropertyGuideStrip is guest-guide progress for the property overview.
type PropertyGuideStrip struct {
	Live     bool
	Answered int
	Cards    int
}

// PropertyGuideProgress loads guide card counts for the property status strip.
func PropertyGuideProgress(ctx context.Context, pool *pgxpool.Pool, aptID int64) (PropertyGuideStrip, error) {
	s := &guideServer{pool: pool}
	rows, err := s.items(ctx, aptID)
	if err != nil {
		return PropertyGuideStrip{}, err
	}
	pub, err := GuidePublished(ctx, pool, aptID)
	if err != nil {
		return PropertyGuideStrip{}, err
	}
	p := guideProgressOfPublished(rows, pub)
	return PropertyGuideStrip{Live: p.Live, Answered: p.Answered, Cards: p.Cards}, nil
}
