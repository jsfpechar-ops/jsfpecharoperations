package ai

// The listing import entry for the inbox settings Guide tab (Slice C). It runs
// the same checks as the apartment guide page (normalise the link, plan tier,
// requestImports) and then either queues the real Apify import or, on staging
// without an Apify token, seeds the mock drafts. It never calls Apify or the
// model in mock mode.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/guideimport"
)

// ListingImportMode says how the listing import behaves on this server.
type ListingImportMode string

const (
	// ListingImportOff: no Apify token and no staging mock. The panel shows a calm note.
	ListingImportOff ListingImportMode = "off"
	// ListingImportApify: an Apify token is set; the real pipeline runs.
	ListingImportApify ListingImportMode = "apify"
	// ListingImportMock: no Apify token, UBYHOST_CHANNEX_MODE=mock; drafts are seeded locally.
	ListingImportMock ListingImportMode = "mock"
)

var (
	ErrListingImportOff     = errors.New("guide listing import is off")
	ErrListingImportLink    = errors.New("guide listing import link is not an Airbnb or Booking.com listing")
	ErrListingImportBusy    = errors.New("guide listing import is already running for this apartment")
	ErrListingImportPlan    = errors.New("guide listing import needs the Max plan")
	ErrListingImportRefused = errors.New("guide listing import refused: source used or monthly budget spent")
	ErrListingImportApt     = errors.New("guide listing import apartment not found")
)

// GuideListingImport is the inbox entry point to the listing import.
type GuideListingImport struct {
	s           *guideServer
	mockStaging bool
}

// NewGuideListingImport wires the listing import. mockStaging is true when
// UBYHOST_CHANNEX_MODE=mock is active (the caller decides, so this package
// does not read the mock flag itself).
func NewGuideListingImport(pool *pgxpool.Pool, getenv func(string) string, lookupEnv func(string) (string, bool), now func() time.Time, mockStaging bool) GuideListingImport {
	return GuideListingImport{
		s:           &guideServer{pool: pool, getenv: getenv, lookupEnv: lookupEnv, now: now},
		mockStaging: mockStaging,
	}
}

// Mode reports the import mode. A configured Apify token always wins over the mock.
func (g GuideListingImport) Mode() ListingImportMode {
	if g.s.lookupEnv != nil && g.s.importEnabled() {
		return ListingImportApify
	}
	if g.mockStaging {
		return ListingImportMock
	}
	return ListingImportOff
}

// Request checks the pasted link and the plan, then starts the import for
// apartment apt of owner. It returns the mode it ran in.
func (g GuideListingImport) Request(ctx context.Context, owner, apt int64, raw string, at time.Time) (ListingImportMode, error) {
	mode := g.Mode()
	if mode == ListingImportOff {
		return mode, ErrListingImportOff
	}
	link, err := guideNormaliseURL(guideTruncate(raw, guideMaxURLLength))
	if err != nil {
		return mode, ErrListingImportLink
	}
	if owner <= 0 || apt <= 0 {
		return mode, ErrListingImportApt
	}
	if err := g.checkApartment(ctx, owner, apt); err != nil {
		return mode, err
	}
	_, _, allowed, err := guideAIPlanTierForProperty(ctx, g.s.pool, g.s.getenv, owner, apt)
	if err != nil {
		return mode, err
	}
	if !allowed {
		return mode, ErrListingImportPlan
	}
	if mode == ListingImportMock {
		if _, err := guideimport.SeedMockDrafts(ctx, g.s.pool, apt, link.Source, at); err != nil {
			return mode, err
		}
		return mode, nil
	}
	if err := g.s.requestImports(ctx, apt, []guideLink{link}, at); err != nil {
		return mode, listingImportError(err)
	}
	triggerGuideImportKick()
	return mode, nil
}

func (g GuideListingImport) checkApartment(ctx context.Context, owner, apt int64) error {
	var n int
	err := g.s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM apartment WHERE id = $1 AND owner_user_id IS NOT DISTINCT FROM $2 AND COALESCE(archived_at, '') = ''`, apt, owner).Scan(&n)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrListingImportApt
	}
	return nil
}

// listingImportError maps the guide flash keys of requestImports onto the
// package errors the inbox page turns into notices.
func listingImportError(err error) error {
	switch key := guideErrKey(err); key {
	case "":
		return fmt.Errorf("guide listing import: %w", err)
	case "flash.error.guide_import_off":
		return ErrListingImportOff
	case "flash.error.guide_import_busy":
		return ErrListingImportBusy
	case guideLinkErr, "flash.error.guide_import_booking_path", "flash.error.guide_import_airbnb_path":
		return ErrListingImportLink
	default:
		return ErrListingImportRefused
	}
}

// GuideKindTitle is the page-language title of a built-in guide card kind.
func GuideKindTitle(kind, lang string) string {
	return guideCatalog.T(copyLang(lang), "guest_guide.kind."+kind+".title", nil)
}
