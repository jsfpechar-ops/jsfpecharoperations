package pms

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

const (
	feedPageLimit = 100
	feedMaxPages  = 50
)

type BookingProvider interface {
	ListBookingRevisionsFeed(ctx context.Context, propertyID string) ([]BookingRevision, error)
	ListBookingsSince(ctx context.Context, since string) ([]BookingRevision, error)
	AckBookingRevision(ctx context.Context, id string) error
}

type PropertyRef struct {
	OwnerUserID int64
	ApartmentID int64
}

type PropertyResolver interface {
	ResolveProperty(ctx context.Context, provider, externalPropertyID string) (PropertyRef, bool, error)
}

type ExistingBooking struct {
	Found            bool
	AlreadyFiledSent bool
}

// ExceptionDraft carries IDs and codes only. Detail must never contain guest data.
type ExceptionDraft struct {
	Code     string
	Severity string
	Detail   string
}

type BookingInput struct {
	OwnerUserID   int64
	ApartmentID   int64
	Provider      string
	Revision      BookingRevision
	ForeignGuest  bool
	FiledConflict bool
	Exceptions    []ExceptionDraft
}

// BookingWriter persists one revision. UpsertFromRevision must commit before it
// returns nil, because the ingestor acknowledges to Channex only after that. With
// FiledConflict set it records the revision and exceptions but never mutates the
// reservation or its filed records.
type BookingWriter interface {
	IsAcked(ctx context.Context, ownerUserID int64, revisionID string) (bool, error)
	FindBooking(ctx context.Context, ownerUserID int64, provider, externalBookingID string) (ExistingBooking, error)
	UpsertFromRevision(ctx context.Context, in BookingInput) error
	MarkAcked(ctx context.Context, ownerUserID int64, revisionID string, at time.Time) error
}

type BookingIngestor struct {
	Provider     BookingProvider
	Resolver     PropertyResolver
	Writer       BookingWriter
	Exceptions   ExceptionSink
	ProviderName string
	Now          func() time.Time
}

// ProcessRevision acknowledges a revision only after its data is durably written.
// Unmapped properties are acknowledged without persistence so they cannot wedge the feed.
func (b *BookingIngestor) ProcessRevision(ctx context.Context, rev BookingRevision) error {
	ref, mapped, err := b.Resolver.ResolveProperty(ctx, b.ProviderName, rev.PropertyID)
	if err != nil {
		return err
	}
	if !mapped {
		return b.Provider.AckBookingRevision(ctx, rev.ID)
	}
	acked, err := b.Writer.IsAcked(ctx, ref.OwnerUserID, rev.ID)
	if err != nil {
		return err
	}
	if acked {
		return nil
	}
	if err := b.persist(ctx, ref, rev); err != nil {
		return err
	}
	if err := b.Provider.AckBookingRevision(ctx, rev.ID); err != nil {
		return err
	}
	return b.Writer.MarkAcked(ctx, ref.OwnerUserID, rev.ID, b.Now())
}

// persist writes the booking and its exceptions. Masked contact is saved as it
// arrives and flagged with pms_contact_masked, so the revision can still be acked.
func (b *BookingIngestor) persist(ctx context.Context, ref PropertyRef, rev BookingRevision) error {
	in := BookingInput{
		OwnerUserID:  ref.OwnerUserID,
		ApartmentID:  ref.ApartmentID,
		Provider:     b.ProviderName,
		Revision:     rev,
		ForeignGuest: isForeignGuest(rev.Customer.Country),
	}
	existing, err := b.Writer.FindBooking(ctx, ref.OwnerUserID, b.ProviderName, rev.BookingID)
	if err != nil {
		return err
	}
	status := strings.ToLower(rev.Status)
	if existing.Found && existing.AlreadyFiledSent && (status == "modified" || status == "cancelled") {
		in.FiledConflict = true
		in.Exceptions = append(in.Exceptions, ExceptionDraft{Code: "pms_filed_stay_changed",
			Severity: "critical", Detail: "filed stay changed upstream, reservation left untouched"})
	}
	if err := b.Writer.UpsertFromRevision(ctx, in); err != nil {
		return err
	}
	if rev.Customer.HasMaskedContact() {
		return b.Exceptions.RaiseException(ctx, ref.OwnerUserID, "pms_contact_masked", "warning",
			"guest contact masked by provider")
	}
	return nil
}

// PollUnackedFeed drains the unacked feed page by page. A bad revision is logged
// and skipped, and the rest of its page is still processed. The loop stops after
// feedMaxPages, or when a page yields no successful revision.
func (b *BookingIngestor) PollUnackedFeed(ctx context.Context) (acked, failed int, err error) {
	for page := 0; page < feedMaxPages; page++ {
		revs, err := b.Provider.ListBookingRevisionsFeed(ctx, "")
		if err != nil {
			return acked, failed, err
		}
		if len(revs) == 0 {
			return acked, failed, nil
		}
		pageOK := 0
		for _, rev := range revs {
			if err := ctx.Err(); err != nil {
				return acked, failed, err
			}
			if err := b.ProcessRevision(ctx, rev); err != nil {
				failed++
				slog.Error("channex booking revision failed", "revision_id", rev.ID, "property_id", rev.PropertyID)
				continue
			}
			pageOK++
		}
		acked += pageOK
		if pageOK == 0 || len(revs) < feedPageLimit {
			return acked, failed, nil
		}
	}
	return acked, failed, nil
}

// RecoverBookingsSince persists bookings changed since an RFC3339 time, for manual
// recovery after a Channex outage. It never acknowledges: the feed poller still
// owns ACK. Re-running it is safe because existing reservations are updated and
// exceptions are deduplicated. It must never run as a cron.
func (b *BookingIngestor) RecoverBookingsSince(ctx context.Context, since string) error {
	bookings, err := b.Provider.ListBookingsSince(ctx, since)
	if err != nil {
		return err
	}
	failed := 0
	for _, bk := range bookings {
		if err := ctx.Err(); err != nil {
			return err
		}
		ref, mapped, err := b.Resolver.ResolveProperty(ctx, b.ProviderName, bk.PropertyID)
		if err != nil {
			return err
		}
		if !mapped {
			continue
		}
		if err := b.persist(ctx, ref, bk); err != nil {
			failed++
			slog.Error("channex booking recovery failed", "booking_id", bk.BookingID, "property_id", bk.PropertyID)
		}
	}
	if failed > 0 {
		return fmt.Errorf("pms: %d of %d bookings not recovered", failed, len(bookings))
	}
	return nil
}

// isForeignGuest treats a masked country as unknown, so it is never flagged.
func isForeignGuest(countryISO string) bool {
	if strings.Contains(countryISO, "***") {
		return false
	}
	return countryISO != "" && !strings.EqualFold(countryISO, "CZ")
}
