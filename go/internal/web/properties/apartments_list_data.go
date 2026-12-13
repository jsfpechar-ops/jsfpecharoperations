package properties

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/stayfee"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/validation"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/pmsweb"
)

// setupChip is one apartments_list setup chip (admin.py ~1402).
type setupChip struct {
	Key, State, Href string
}

// Tone is the chip colour class (apartments.html: ok→g, bad→r, off→n).
func (c setupChip) Tone() string {
	switch c.State {
	case "ok":
		return "g"
	case "bad":
		return "r"
	default:
		return "n"
	}
}

// apartmentListRow is one enriched apartments_list row.
type apartmentListRow struct {
	Apt           detailApt
	Feeds         int64
	FeedErrors    int64
	ManualStays   int64
	Chips         []setupChip
	LinkKey       string
	LinkURL       string
	Address       string
	PhoneInitials string
	PhoneMissing  string // joined chip labels for apartments.phone.missing
	PhoneReady    bool
	Channels      *pmsweb.ChannelsSnapshot
}

func (r apartmentListRow) Base() string { return "/apartments/" + strconv.FormatInt(r.Apt.ID, 10) }

const (
	apartmentsListSQL = `WITH owned AS (
  SELECT id FROM apartment WHERE archived_at IS NULL AND owner_user_id IS NOT DISTINCT FROM $1
),
feed_counts AS (
  SELECT apartment_id,
    COUNT(*) AS feeds,
    COUNT(*) FILTER (WHERE last_status = 'error') AS feed_errors
  FROM ical_feed
  WHERE active = 1 AND apartment_id IN (SELECT id FROM owned)
  GROUP BY apartment_id
),
manual_counts AS (
  SELECT apartment_id, COUNT(*) AS manual_stays
  FROM reservation
  WHERE status = 'active' AND source = 'manual' AND apartment_id IN (SELECT id FROM owned)
  GROUP BY apartment_id
)
SELECT a.id, a.owner_user_id, COALESCE(a.legal_entity_id, 0), COALESCE(a.data_controller_entity_id, 0),
  a.internal_name, COALESCE(a.city_en, ''), COALESCE(a.addr_okres, ''), COALESCE(a.addr_obec, ''), COALESCE(a.addr_obec_cast, ''),
  COALESCE(a.addr_street, ''), COALESCE(a.addr_house_no, ''), COALESCE(a.addr_orient_no, ''), COALESCE(a.addr_zip, ''),
  COALESCE(a.uby_idub, ''), COALESCE(a.uby_mark, ''), COALESCE(a.uby_name, ''), COALESCE(a.uby_contact, ''), COALESCE(a.uby_ws_user, ''),
  COALESCE(a.uby_ws_password_enc, ''), a.automation_mode, a.submit_after_hours, COALESCE(a.permalink_token, ''), COALESCE(a.permalink_pin, ''),
  a.permalink_window_days, a.permalink_reachback_days, a.default_purpose, COALESCE(a.guest_message, ''), COALESCE(a.notes, ''),
  a.passport_photo_policy, a.ocr_scan, a.stay_fee_rate_czk, a.stay_fee_cadence, COALESCE(a.stay_fee_council_account, ''),
  COALESCE(a.stay_fee_council_iban, ''), COALESCE(a.stay_fee_vs, ''), COALESCE(a.stay_fee_authority_name, ''),
  COALESCE(a.stay_fee_authority_address, ''), COALESCE(a.stay_fee_authority_contact, ''), COALESCE(a.stay_fee_authority_databox, ''),
  COALESCE(a.stay_fee_payee, ''), COALESCE(a.stay_fee_instruction, ''), a.stay_fee_collect, a.stay_fee_guest_rails,
  COALESCE(a.stay_fee_guest_revolut_link, ''), COALESCE(a.stay_fee_guest_cash_note, ''), a.stay_fee_guest_default_rail,
  a.active, a.created_at, COALESCE(a.archived_at, ''), COALESCE(a.lock_provider, ''), COALESCE(a.lock_id, ''), a.checkin_hour, a.checkout_hour,
  a.leon_enabled, COALESCE(a.leon_terms_version, ''),
  COALESCE(fc.feeds, 0),
  COALESCE(fc.feed_errors, 0),
  COALESCE(mc.manual_stays, 0)
FROM apartment a
LEFT JOIN feed_counts fc ON fc.apartment_id = a.id
LEFT JOIN manual_counts mc ON mc.apartment_id = a.id
WHERE a.archived_at IS NULL AND a.owner_user_id IS NOT DISTINCT FROM $1
ORDER BY a.internal_name`
	ubyportAuthFailedSQL = `SELECT apartment_id FROM alert WHERE owner_user_id = $1 AND kind = 'ubyport_auth_failed' AND resolved_at IS NULL AND apartment_id IS NOT NULL`
)

type rawListApt struct {
	apt         detailApt
	feeds       int64
	feedErrors  int64
	manualStays int64
}

func runBounded(ctx context.Context, limit int, fns ...func(context.Context) error) error {
	if len(fns) == 0 {
		return nil
	}
	if limit <= 0 || limit > len(fns) {
		limit = len(fns)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var firstErr error
	for _, fn := range fns {
		fn := fn
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			if ctx.Err() != nil {
				return
			}
			if err := fn(ctx); err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
					cancel()
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return firstErr
}

func (s *Pages) apartmentListRows(ctx context.Context, owner int64, lang string, at time.Time) ([]apartmentListRow, error) {
	var (
		authFailed map[int64]bool
		raws       []rawListApt
	)
	err := runBounded(ctx, 4,
		func(ctx context.Context) error {
			var err error
			authFailed, err = s.ubyportAuthFailed(ctx, owner)
			return err
		},
		func(ctx context.Context) error {
			rows, err := s.pool.Query(ctx, apartmentsListSQL, owner)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				a, feeds, feedErrors, manualStays, err := scanListApt(rows)
				if err != nil {
					return err
				}
				raws = append(raws, rawListApt{
					apt: a, feeds: feeds, feedErrors: feedErrors, manualStays: manualStays,
				})
			}
			return rows.Err()
		},
	)
	if err != nil {
		return nil, err
	}
	if len(raws) == 0 {
		return nil, nil
	}
	ids := make([]int64, len(raws))
	for i := range raws {
		ids[i] = raws[i].apt.ID
	}
	slugs, err := guestSlugsCurrent(ctx, s.pool, ids)
	if err != nil {
		return nil, err
	}
	publicBase := hostweb.PublicBase(s.getenv)
	out := make([]apartmentListRow, 0, len(raws))
	for i := range raws {
		r := &raws[i]
		issues, err := s.detailIssues(&r.apt, at)
		if err != nil {
			return nil, err
		}
		linkKey := slugs[r.apt.ID]
		if linkKey == "" {
			linkKey = r.apt.PermalinkToken
		}
		linkURL := ""
		if linkKey != "" {
			linkURL = publicBase + "/l/" + linkKey
		}
		chips := listSetupChips(&r.apt, validation.ErrorsOnly(issues), authFailed[r.apt.ID], r.feeds, r.feedErrors, r.manualStays)
		missing := missingChipLabels(lang, chips)
		out = append(out, apartmentListRow{
			Apt: r.apt, Feeds: r.feeds, FeedErrors: r.feedErrors, ManualStays: r.manualStays, Chips: chips,
			LinkKey: linkKey, LinkURL: linkURL, Address: listAddress(&r.apt),
			PhoneInitials: listPhoneInitials(r.apt.InternalName), PhoneMissing: missing, PhoneReady: missing == "",
		})
	}
	return out, nil
}

func (s *Pages) ubyportAuthFailed(ctx context.Context, owner int64) (map[int64]bool, error) {
	rows, err := s.pool.Query(ctx, ubyportAuthFailedSQL, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func scanListApt(row pgx.Row) (detailApt, int64, int64, int64, error) {
	var a detailApt
	var feeds, feedErrors, manualStays int64
	err := row.Scan(&a.ID, &a.OwnerUserID, &a.LegalEntityID, &a.DataControllerEntityID,
		&a.InternalName, &a.CityEN, &a.AddrOkres, &a.AddrObec, &a.AddrObecCast, &a.AddrStreet, &a.AddrHouseNo, &a.AddrOrientNo, &a.AddrZip,
		&a.UbyIDUB, &a.UbyMark, &a.UbyName, &a.UbyContact, &a.UbyWSUser, &a.UbyWSPasswordEnc, &a.AutomationMode, &a.SubmitAfterHours,
		&a.PermalinkToken, &a.PermalinkPIN, &a.PermalinkWindowDays, &a.PermalinkReachbackDays, &a.DefaultPurpose, &a.GuestMessage, &a.Notes,
		&a.PassportPhotoPolicy, &a.OcrScan, &a.StayFeeRateCZK, &a.StayFeeCadence, &a.StayFeeCouncilAccount, &a.StayFeeCouncilIBAN,
		&a.StayFeeVS, &a.StayFeeAuthorityName, &a.StayFeeAuthorityAddress, &a.StayFeeAuthorityContact, &a.StayFeeAuthorityDatabox,
		&a.StayFeePayee, &a.StayFeeInstruction, &a.StayFeeCollect, &a.StayFeeGuestRails, &a.StayFeeGuestRevolutLink,
		&a.StayFeeGuestCashNote, &a.StayFeeGuestDefaultRail, &a.Active, &a.CreatedAt, &a.ArchivedAt, &a.LockProvider, &a.LockID,
		&a.CheckinHour, &a.CheckoutHour, &a.LeonEnabled, &a.LeonTermsVersion, &feeds, &feedErrors, &manualStays)
	return a, feeds, feedErrors, manualStays, err
}

func listAddress(a *detailApt) string {
	line := strings.TrimSpace(a.AddrStreet + " " + a.AddrHouseNo)
	var parts []string
	if line != "" {
		parts = append(parts, line)
	}
	if obec := pyStrip(a.AddrObec); obec != "" {
		parts = append(parts, obec)
	}
	return strings.Join(parts, ", ")
}

func listPhoneInitials(name string) string {
	var b strings.Builder
	for i, word := range strings.Fields(name) {
		if i >= 2 {
			break
		}
		for _, r := range word {
			b.WriteRune(unicode.ToUpper(r))
			break
		}
	}
	return b.String()
}

func missingChipLabels(lang string, chips []setupChip) string {
	var names []string
	for _, c := range chips {
		if c.State == "bad" {
			names = append(names, catalog.T(lang, "apartments.chip."+c.Key, nil))
		}
	}
	return strings.Join(names, ", ")
}

func listSetupChips(a *detailApt, issues []validation.Issue, authFailed bool, feeds, feedErrors, manualStays int64) []setupChip {
	base := "/apartments/" + strconv.FormatInt(a.ID, 10)
	policeBad := len(issues) > 0 || authFailed
	lockOK := pyStrip(a.LockID) != ""
	feeOK := stayfee.IsActive(&stayfee.Apartment{StayFeeRateCZK: int(a.StayFeeRateCZK)})
	lockHref := base + "?view=settings&section=lock#door-code"
	if !lockOK {
		lockHref = base + "?view=settings&section=property#basics"
	}
	policeState := "ok"
	if policeBad {
		policeState = "bad"
	}
	lockState := "off"
	if lockOK {
		lockState = "ok"
	}
	feeState := "off"
	if feeOK {
		feeState = "ok"
	}
	return []setupChip{
		{Key: "police", State: policeState, Href: base + "?view=settings&section=reporting#ubyport"},
		{Key: "calendar", State: calendarChipState(feeds, feedErrors, manualStays), Href: base + "?view=bookings#calendars"},
		{Key: "lock", State: lockState, Href: lockHref},
		{Key: "fee", State: feeState, Href: base + "?view=settings&section=reporting#stay-fee-settings"},
	}
}

func calendarChipState(feeds, feedErrors, manualStays int64) string {
	hasFeeds := feeds > 0
	feedError := feedErrors > 0
	hasManual := manualStays > 0
	if hasFeeds && !feedError {
		return "ok"
	}
	if !hasFeeds && hasManual {
		return "off"
	}
	return "bad"
}

// PhoneCoverClass is apartments.html cover c{{ id % 3 }}.
func (r apartmentListRow) PhoneCoverClass() string {
	return fmt.Sprintf("c%d", r.Apt.ID%3)
}
