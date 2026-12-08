// Package reviews serves the Ultra-only guest reviews feed: Leon draft replies,
// posting replies through the channel manager, and low-rating alerts.
package reviews

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/exceptions"
)

// ErrNotFound is returned when no review of the owner matches the id.
var ErrNotFound = errors.New("reviews: not found")

// Review is one row of pms_review. Zero ApartmentID or ReservationID means no link.
type Review struct {
	ID            int64
	OwnerUserID   int64
	ApartmentID   int64
	ReservationID int64
	Provider      string
	ExternalID    string
	OTAName       string
	OverallScore  float64
	ScoreScale    float64
	ScoresJSON    string
	ReviewerName  string
	Content       string
	DraftReply    string
	ReplyText     string
	IsReplied     bool
	ReceivedAt    string
	RepliedAt     string
}

// ReviewInput is one review as received from the channel manager.
type ReviewInput struct {
	OwnerUserID   int64
	ApartmentID   *int64
	ReservationID *int64
	Provider      string
	ExternalID    string
	OTAName       string
	OverallScore  float64
	ScoreScale    float64
	ScoresJSON    string
	ReviewerName  string
	Content       string
	ReplyText     string
	IsReplied     bool
	ReceivedAt    string
}

// Store is the tenant-scoped persistence for reviews. Every method takes the owner id.
type Store interface {
	Upsert(ctx context.Context, in ReviewInput, at time.Time) (int64, error)
	List(ctx context.Context, ownerID int64, replied bool) ([]Review, error)
	Get(ctx context.Context, ownerID, id int64) (Review, error)
	SaveDraft(ctx context.Context, ownerID, id int64, draft string, at time.Time) error
	MarkReplied(ctx context.Context, ownerID, id int64, reply string, at time.Time) error
}

// RaiseFunc writes one agent exception. exceptions.Raise has this shape.
type RaiseFunc func(ctx context.Context, in exceptions.RaiseInput, at time.Time) (int64, error)

// IsLowReview reports whether a score is below the alert line: under 4 out of 5, or under 8 out of 10.
func IsLowReview(score, scale float64) bool {
	if scale <= 5 {
		return score < 4.0
	}
	return score < 8.0
}

// Service couples the store with the low-rating exception.
type Service struct {
	Store Store
	Raise RaiseFunc
}

// UpsertReview stores the review and raises pms_low_review for a low score.
// The exception dedupe key is tied to the review row, so a repeat call refreshes one exception.
func (s Service) UpsertReview(ctx context.Context, in ReviewInput, at time.Time) (int64, error) {
	id, err := s.Store.Upsert(ctx, in, at)
	if err != nil {
		return 0, err
	}
	if !IsLowReview(in.OverallScore, in.ScoreScale) {
		return id, nil
	}
	_, err = s.Raise(ctx, exceptions.RaiseInput{
		OwnerUserID:   in.OwnerUserID,
		ApartmentID:   in.ApartmentID,
		ReservationID: in.ReservationID,
		Code:          exceptions.CodePMSLowReview,
		Severity:      exceptions.SeverityWarning,
		DedupeKey:     fmt.Sprintf("%s:%d", exceptions.CodePMSLowReview, id),
	}, at)
	return id, err
}
