package inbox

// The listing import card on /inbox/settings?tab=guide (Slice C): an Airbnb or
// Booking.com link for one apartment starts the Leon import, the host-only
// checklist shows what the listing does not say, and each imported draft can be
// promoted to the workspace defaults. Drafts are per-apartment guide cards; the
// promote button copies one into the workspace defaults with no schema change.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

// GuideListingImporter starts the listing import for one apartment. The ai
// package's GuideListingImport implements it.
type GuideListingImporter interface {
	Mode() ai.ListingImportMode
	Request(ctx context.Context, owner, apt int64, raw string, at time.Time) (ai.ListingImportMode, error)
}

// guideMustHaveKinds are the host-only card kinds that a public listing rarely
// carries, in checklist order.
var guideMustHaveKinds = []string{"wifi", "keys", "parking", "checkin", "kitchen_appliances", "house_rules"}

// guideImportPanel is the data of the import card, the checklist and the drafts
// for the apartment picked on the page.
type guideImportPanel struct {
	Mode        string
	Apartments  []GuideApartmentOption
	ApartmentID int64
	MustHave    []guideMustHaveRow
	Drafts      []guideDraftRow
}

// guideMustHaveRow is one checklist line. State is done, review or missing.
type guideMustHaveRow struct {
	LabelKey string
	State    string
	Href     string
}

// guideDraftRow is one imported draft waiting for the host's review.
type guideDraftRow struct {
	ID         int64
	Title      string
	TopicLabel string
	Promoted   bool
}

func guideImportModeName(imp GuideListingImporter) string {
	if imp == nil {
		return string(ai.ListingImportOff)
	}
	return string(imp.Mode())
}

// buildGuideImportPanel reads the apartment picker, the checklist and the drafts.
// A store without GuideImportStore gives an empty picker, so the card shows its
// no-apartment note instead of failing the page.
func buildGuideImportPanel(ctx context.Context, store InboxStore, h *session.Host, owner int64, mode string, requested int64, workspace []WorkspaceGuideCard, lang string) (guideImportPanel, error) {
	out := guideImportPanel{Mode: mode}
	gs, ok := store.(GuideImportStore)
	if !ok {
		return out, nil
	}
	apts, err := gs.ListGuideApartments(ctx, owner)
	if err != nil {
		return out, err
	}
	for _, a := range apts {
		if h.CanAccessApartment(a.ID) {
			out.Apartments = append(out.Apartments, a)
		}
	}
	if len(out.Apartments) == 0 {
		return out, nil
	}
	out.ApartmentID = out.Apartments[0].ID
	for _, a := range out.Apartments {
		if a.ID == requested {
			out.ApartmentID = a.ID
		}
	}
	items, err := gs.ListApartmentGuideItems(ctx, owner, out.ApartmentID)
	if err != nil {
		return out, err
	}
	byKind := map[string]ApartmentGuideItem{}
	for _, it := range items {
		if it.Kind != "custom" {
			byKind[it.Kind] = it
		}
	}
	for _, kind := range guideMustHaveKinds {
		row := guideMustHaveRow{
			LabelKey: "inbox.settings.guide.must_have." + kind,
			State:    "missing",
			Href:     fmt.Sprintf("/apartments/%d/guide", out.ApartmentID),
		}
		if it, found := byKind[kind]; found {
			row.Href = fmt.Sprintf("/apartments/%d/guide/%d", out.ApartmentID, it.ID)
			switch it.State {
			case "done":
				row.State = "done"
			case "check":
				row.State = "review"
			}
		}
		out.MustHave = append(out.MustHave, row)
	}
	taken := map[string]bool{}
	for _, c := range workspace {
		taken[normaliseGuideTitle(c.Title)] = true
	}
	for _, it := range items {
		if it.State != "check" || (it.Source != "booking" && it.Source != "airbnb") {
			continue
		}
		title := it.Title
		if it.Kind != "custom" {
			title = ai.GuideKindTitle(it.Kind, lang)
		}
		out.Drafts = append(out.Drafts, guideDraftRow{
			ID:         it.ID,
			Title:      title,
			TopicLabel: ai.GuideTopicTitle(it.Topic, lang),
			Promoted:   taken[normaliseGuideTitle(title)],
		})
	}
	return out, nil
}

func normaliseGuideTitle(title string) string {
	return strings.ToLower(strings.TrimSpace(title))
}

// redirectGuideNotice returns to the Guide tab on the apartment the host used.
func redirectGuideNotice(w http.ResponseWriter, r *http.Request, apt int64, notice string) {
	dest := "/inbox/settings?tab=guide&notice=" + notice
	if apt > 0 {
		dest += "&apt_id=" + strconv.FormatInt(apt, 10)
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}

// InboxGuideImportPostHandler handles POST /inbox/settings/guide/import: one
// Airbnb or Booking.com link for one apartment, through the listing import.
func InboxGuideImportPostHandler(deps InboxDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		h, ok := deps.settingsScope(w, r, at)
		if !ok || !requireWorkspaceWideSettings(w, h) || !deps.csrfOK(w, r, at) {
			return
		}
		apt, err := strconv.ParseInt(strings.TrimSpace(r.PostFormValue("apartment_id")), 10, 64)
		if err != nil || apt <= 0 || !h.CanAccessApartment(apt) {
			redirectGuideNotice(w, r, 0, "invalid")
			return
		}
		if deps.GuideImport == nil {
			redirectGuideNotice(w, r, apt, "guide_import_off")
			return
		}
		mode, err := deps.GuideImport.Request(r.Context(), h.Workspace.ID, apt, r.PostFormValue("url"), at)
		var notice string
		switch {
		case err == nil && mode == ai.ListingImportMock:
			notice = "guide_import_mock"
		case err == nil:
			notice = "guide_import_queued"
		case errors.Is(err, ai.ErrListingImportOff):
			notice = "guide_import_off"
		case errors.Is(err, ai.ErrListingImportLink):
			notice = "guide_import_link"
		case errors.Is(err, ai.ErrListingImportBusy):
			notice = "guide_import_busy"
		case errors.Is(err, ai.ErrListingImportPlan):
			notice = "guide_import_plan"
		case errors.Is(err, ai.ErrListingImportRefused):
			notice = "guide_import_refused"
		case errors.Is(err, ai.ErrListingImportApt):
			redirectGuideNotice(w, r, 0, "invalid")
			return
		default:
			serverError(w, "guide listing import", err)
			return
		}
		redirectGuideNotice(w, r, apt, notice)
	}
}

// guideCardFits applies the same limits as the manual Guide form.
func guideCardFits(c WorkspaceGuideCard) bool {
	return ai.GuideTopicIndex(c.Topic) < len(ai.GuideTopics()) &&
		c.Title != "" && utf8.RuneCountInString(c.Title) <= 120 &&
		c.Steps != "" && utf8.RuneCountInString(c.Steps) <= 4000 &&
		utf8.RuneCountInString(c.Location) <= 500 &&
		utf8.RuneCountInString(c.WatchOut) <= 1000
}

// InboxGuidePromoteHandler handles POST /inbox/settings/guide/{id}/promote: it
// copies one apartment draft into the workspace defaults ("Použít pro všechny byty").
func InboxGuidePromoteHandler(deps InboxDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		h, ok := deps.settingsScope(w, r, at)
		if !ok || !requireWorkspaceWideSettings(w, h) || !deps.csrfOK(w, r, at) {
			return
		}
		ss, ok := deps.store().(SettingsStore)
		if !ok {
			http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
			return
		}
		gs, ok := deps.store().(GuideImportStore)
		if !ok {
			http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
			return
		}
		itemID, ok := threadID(r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		owner := h.Workspace.ID
		item, found, err := gs.GetApartmentGuideItem(r.Context(), owner, itemID)
		if err != nil {
			serverError(w, "guide promote load", err)
			return
		}
		if !found || !h.CanAccessApartment(item.ApartmentID) {
			http.NotFound(w, r)
			return
		}
		title := item.Title
		if item.Kind != "custom" {
			title = ai.GuideKindTitle(item.Kind, hostweb.Lang(r))
		}
		card := WorkspaceGuideCard{
			Topic:      item.Topic,
			Title:      strings.TrimSpace(title),
			Location:   item.Location,
			Steps:      item.Steps,
			WatchOut:   item.WatchOut,
			Visibility: "booked",
		}
		if !guideCardFits(card) {
			redirectGuideNotice(w, r, item.ApartmentID, "invalid")
			return
		}
		existing, err := ss.ListWorkspaceGuideCards(r.Context(), owner)
		if err != nil {
			serverError(w, "guide promote list", err)
			return
		}
		for _, c := range existing {
			if normaliseGuideTitle(c.Title) == normaliseGuideTitle(card.Title) {
				redirectGuideNotice(w, r, item.ApartmentID, "guide_promote_exists")
				return
			}
		}
		if _, err := ss.UpsertWorkspaceGuideCard(r.Context(), owner, card, stamp(at)); err != nil {
			serverError(w, "guide promote save", err)
			return
		}
		redirectGuideNotice(w, r, item.ApartmentID, "guide_promoted")
	}
}
