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

// FeedPager is optionally implemented by providers that expose explicit page
// traversal and total/limit metadata (such as Channex v1).
type FeedPager interface {
	ListBookingRevisionsFeedPage(ctx context.Context, propertyID string, page, limit int) (revs []BookingRevision, total, effLimit int, err error)
}

// UnmappedRecorder durably persists revisions for unmapped external properties
// and supports replaying them once the property is mapped.
type UnmappedRecorder interface {
	RecordUnmappedRevision(ctx context.Context, provider string, rev BookingRevision, at time.Time) error
}

// UnmappedResolver is optionally implemented by stores that track unresolved
// unmapped revisions so they can be replayed by exact revision_id once mapped.
type UnmappedResolver interface {
	ListUnmappedRevisions(ctx context.Context, provider, externalPropertyID string) ([]string, error)
	MarkUnmappedResolved(ctx context.Context, revisionID string, at time.Time) error
}

// RevisionFetcher is optionally implemented by providers supporting exact
// revision fetch by ID (GET /api/v1/booking_revisions/:id).
type RevisionFetcher interface {
	GetBookingRevision(ctx context.Context, id string) (BookingRevision, error)
}

type PropertyRef struct {
	OwnerUserID        int64
	ApartmentID        int64
	ExternalRoomTypeID string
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
	Provider          BookingProvider
	Resolver          PropertyResolver
	Writer            BookingWriter
	Exceptions        ExceptionSink
	Unmapped          UnmappedRecorder
	ProviderName      string
	AllowSkipUnmapped bool // Explicit opt-in for stray test properties only; default false preserves unmapped bookings.
	Now               func() time.Time
}

func (b *BookingIngestor) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

// ProcessRevision acknowledges a revision ONLY after its data is durably written.
// Unmapped properties are NEVER silently ACKed by default: they are persisted to
// pms_unmapped_revision for operator recovery and left un-acked unless
// AllowSkipUnmapped is explicitly enabled.
func (b *BookingIngestor) ProcessRevision(ctx context.Context, rev BookingRevision) error {
	ref, mapped, err := b.Resolver.ResolveProperty(ctx, b.ProviderName, rev.PropertyID)
	if err != nil {
		return err
	}
	if !mapped {
		if b.Unmapped != nil {
			if rerr := b.Unmapped.RecordUnmappedRevision(ctx, b.ProviderName, rev, b.now()); rerr != nil {
				return rerr
			}
		} else if rec, ok := b.Writer.(UnmappedRecorder); ok {
			if rerr := rec.RecordUnmappedRevision(ctx, b.ProviderName, rev, b.now()); rerr != nil {
				return rerr
			}
		}
		if b.AllowSkipUnmapped {
			return b.Provider.AckBookingRevision(ctx, rev.ID)
		}
		return fmt.Errorf("%w: property_id=%s revision_id=%s", ErrUnmappedProperty, rev.PropertyID, rev.ID)
	}
	acked, err := b.Writer.IsAcked(ctx, ref.OwnerUserID, rev.ID)
	if err != nil {
		return err
	}
	if acked {
		return nil
	}
	if reason := unsupportedRoomTopologyReason(ref, rev); reason != "" {
		if b.Unmapped != nil {
			if rerr := b.Unmapped.RecordUnmappedRevision(ctx, b.ProviderName, rev, b.now()); rerr != nil {
				return rerr
			}
		} else if rec, ok := b.Writer.(UnmappedRecorder); ok {
			if rerr := rec.RecordUnmappedRevision(ctx, b.ProviderName, rev, b.now()); rerr != nil {
				return rerr
			}
		}
		if b.Exceptions != nil {
			_ = b.Exceptions.RaiseException(ctx, ref.OwnerUserID, "pms_unsupported_room_topology", "critical", reason)
		}
		return fmt.Errorf("%w: %s (revision_id=%s)", ErrUnsupportedRoomTopology, reason, rev.ID)
	}
	if err := b.persist(ctx, ref, rev); err != nil {
		return err
	}
	if err := b.Provider.AckBookingRevision(ctx, rev.ID); err != nil {
		return err
	}
	return b.Writer.MarkAcked(ctx, ref.OwnerUserID, rev.ID, b.now())
}

// unsupportedRoomTopologyReason validates that a provider revision fits the
// supported single-room / mapped room-type pilot topology before any local
// booking write or provider ACK.
func unsupportedRoomTopologyReason(ref PropertyRef, rev BookingRevision) string {
	if len(rev.Rooms) > 1 {
		return fmt.Sprintf("booking %s contains %d rooms; multi-room revisions require operator resolution", rev.BookingID, len(rev.Rooms))
	}
	for _, rm := range rev.Rooms {
		if ref.ExternalRoomTypeID != "" && rm.RoomTypeID != "" && rm.RoomTypeID != ref.ExternalRoomTypeID {
			return fmt.Sprintf("booking %s room_type_id=%s does not match mapped room_type_id=%s", rev.BookingID, rm.RoomTypeID, ref.ExternalRoomTypeID)
		}
		if rm.CheckIn != "" && rev.ArrivalDate != "" && rm.CheckIn != rev.ArrivalDate {
			return fmt.Sprintf("booking %s room checkin %s differs from booking arrival %s", rev.BookingID, rm.CheckIn, rev.ArrivalDate)
		}
		if rm.CheckOut != "" && rev.DepartureDate != "" && rm.CheckOut != rev.DepartureDate {
			return fmt.Sprintf("booking %s room checkout %s differs from booking departure %s", rev.BookingID, rm.CheckOut, rev.DepartureDate)
		}
	}
	return ""
}

// persist writes the booking and its exceptions. Masked contact is flagged with
// pms_contact_masked without inventing nationality from OTA country.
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
	if rev.Customer.HasMaskedContact() && b.Exceptions != nil {
		return b.Exceptions.RaiseException(ctx, ref.OwnerUserID, "pms_contact_masked", "warning",
			"guest contact masked by provider")
	}
	return nil
}

// PollUnackedFeed avoids offset skipping on a mutating feed:
//   - When the provider supports FeedPager, it first snapshots all pending
//     pages read-only (BEFORE issuing any ACKs so ACKs cannot shift page offsets),
//     deduping by revision ID, and then processes + ACKs the snapshot oldest-first.
//   - For non-paged providers, it drains page 1 repeatedly until empty or no progress.
func (b *BookingIngestor) PollUnackedFeed(ctx context.Context) (acked, failed int, err error) {
	if pager, hasPager := b.Provider.(FeedPager); hasPager {
		seen := map[string]bool{}
		var snapshot []BookingRevision
		for page := 1; page <= feedMaxPages; page++ {
			if err := ctx.Err(); err != nil {
				return 0, 0, err
			}
			revs, total, effLimit, err := pager.ListBookingRevisionsFeedPage(ctx, "", page, feedPageLimit)
			if err != nil {
				return 0, 0, err
			}
			if len(revs) == 0 {
				break
			}
			for _, rev := range revs {
				if seen[rev.ID] {
					continue
				}
				seen[rev.ID] = true
				snapshot = append(snapshot, rev)
			}
			if total > 0 {
				if page*effLimit >= total {
					break
				}
			} else if len(revs) < effLimit {
				break
			}
		}
		for _, rev := range snapshot {
			if err := ctx.Err(); err != nil {
				return acked, failed, err
			}
			if perr := b.ProcessRevision(ctx, rev); perr != nil {
				failed++
				slog.Error("channex booking revision failed", "revision_id", rev.ID, "property_id", rev.PropertyID, "error", perr)
				continue
			}
			acked++
		}
		return acked, failed, nil
	}

	// Non-paged fallback: always pull from the head of the feed until empty.
	seen := map[string]bool{}
	for iter := 0; iter < feedMaxPages; iter++ {
		revs, err := b.Provider.ListBookingRevisionsFeed(ctx, "")
		if err != nil {
			return acked, failed, err
		}
		if len(revs) == 0 {
			return acked, failed, nil
		}
		pageOK, fresh := 0, 0
		for _, rev := range revs {
			if err := ctx.Err(); err != nil {
				return acked, failed, err
			}
			if seen[rev.ID] {
				continue
			}
			seen[rev.ID] = true
			fresh++
			if perr := b.ProcessRevision(ctx, rev); perr != nil {
				failed++
				slog.Error("channex booking revision failed", "revision_id", rev.ID, "property_id", rev.PropertyID, "error", perr)
				continue
			}
			pageOK++
		}
		acked += pageOK
		if fresh == 0 || pageOK == 0 || len(revs) < feedPageLimit {
			return acked, failed, nil
		}
	}
	return acked, failed, nil
}

// ResolveUnmappedForProperty replays staged pms_unmapped_revision IDs once a
// property mapping exists, fetching each exact revision by ID and marking it
// resolved only after ProcessRevision succeeds.
func (b *BookingIngestor) ResolveUnmappedForProperty(ctx context.Context, externalPropertyID string) (resolved, failed int, err error) {
	resolver, ok := b.Writer.(UnmappedResolver)
	if !ok {
		return 0, 0, nil
	}
	fetcher, ok := b.Provider.(RevisionFetcher)
	if !ok {
		return 0, 0, nil
	}
	revIDs, err := resolver.ListUnmappedRevisions(ctx, b.ProviderName, externalPropertyID)
	if err != nil {
		return 0, 0, err
	}
	for _, id := range revIDs {
		rev, ferr := fetcher.GetBookingRevision(ctx, id)
		if ferr != nil {
			failed++
			continue
		}
		if perr := b.ProcessRevision(ctx, rev); perr != nil {
			failed++
			continue
		}
		if merr := resolver.MarkUnmappedResolved(ctx, id, b.now()); merr != nil {
			failed++
			continue
		}
		resolved++
	}
	return resolved, failed, nil
}

// RecoverBookingsSince persists bookings changed since an RFC3339 time, for manual
// recovery after a Channex outage. It never acknowledges: the feed poller still
// owns ACK. It must never run as a cron.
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
			if rec, ok := b.Writer.(UnmappedRecorder); ok {
				_ = rec.RecordUnmappedRevision(ctx, b.ProviderName, bk, b.now())
			}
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
