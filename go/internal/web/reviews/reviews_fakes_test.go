package reviews

import (
	"context"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/exceptions"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

type fakeStore struct {
	rows   map[int64]Review
	nextID int64
	events []string
}

func newFakeStore() *fakeStore {
	return &fakeStore{rows: map[int64]Review{}, nextID: 1}
}

func (s *fakeStore) add(rv Review) int64 {
	rv.ID = s.nextID
	s.nextID++
	s.rows[rv.ID] = rv
	return rv.ID
}

func (s *fakeStore) Upsert(_ context.Context, in ReviewInput, _ time.Time) (int64, error) {
	for id, rv := range s.rows {
		if rv.OwnerUserID == in.OwnerUserID && rv.Provider == in.Provider && rv.ExternalID == in.ExternalID {
			rv.OverallScore, rv.ScoreScale, rv.Content = in.OverallScore, in.ScoreScale, in.Content
			s.rows[id] = rv
			return id, nil
		}
	}
	return s.add(Review{OwnerUserID: in.OwnerUserID, Provider: in.Provider, ExternalID: in.ExternalID,
		OTAName: in.OTAName, OverallScore: in.OverallScore, ScoreScale: in.ScoreScale, Content: in.Content}), nil
}

func (s *fakeStore) List(_ context.Context, owner int64, replied bool) ([]Review, error) {
	var out []Review
	for _, rv := range s.rows {
		if rv.OwnerUserID == owner && rv.IsReplied == replied {
			out = append(out, rv)
		}
	}
	return out, nil
}

func (s *fakeStore) Get(_ context.Context, owner, id int64) (Review, error) {
	rv, ok := s.rows[id]
	if !ok || rv.OwnerUserID != owner {
		return Review{}, ErrNotFound
	}
	return rv, nil
}

func (s *fakeStore) SaveDraft(ctx context.Context, owner, id int64, draft string, _ time.Time) error {
	rv, err := s.Get(ctx, owner, id)
	if err != nil {
		return err
	}
	rv.DraftReply = draft
	s.rows[id] = rv
	return nil
}

func (s *fakeStore) MarkReplied(ctx context.Context, owner, id int64, reply string, _ time.Time) error {
	rv, err := s.Get(ctx, owner, id)
	if err != nil {
		return err
	}
	rv.IsReplied, rv.ReplyText = true, reply
	s.rows[id] = rv
	s.events = append(s.events, "mark")
	return nil
}

// fakeProvider embeds the interface so only ReplyReview is implemented; any other call panics.
type fakeProvider struct {
	pms.Provider
	store   *fakeStore
	replies []string
	err     error
}

func (p *fakeProvider) ReplyReview(_ context.Context, reviewID, body string) error {
	p.store.events = append(p.store.events, "reply")
	if p.err != nil {
		return p.err
	}
	p.replies = append(p.replies, reviewID+"|"+body)
	return nil
}

type fakeDrafter struct {
	err error
}

func (d *fakeDrafter) DraftReply(_ context.Context, _ Review, _ string) (string, error) {
	if d.err != nil {
		return "", d.err
	}
	return "Děkujeme za hodnocení.", nil
}

type fakeRaise struct {
	inputs []exceptions.RaiseInput
}

func (f *fakeRaise) raise(_ context.Context, in exceptions.RaiseInput, _ time.Time) (int64, error) {
	f.inputs = append(f.inputs, in)
	return 1, nil
}
