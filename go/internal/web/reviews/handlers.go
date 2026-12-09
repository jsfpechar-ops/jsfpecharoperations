package reviews

import (
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/team"
)

const maxReplyBytes = 4000

var noticeKeys = map[string]string{
	"draft_saved":       "reviews.notice.draft_saved",
	"draft_unavailable": "reviews.notice.draft_unavailable",
	"posted":            "reviews.notice.posted",
}

// allowed runs the login and the HasReviews capability check. Non-Ultra accounts get a 404.
func (d Deps) allowed(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, bool) {
	h, err := d.loginHost(w, r, at)
	if err != nil {
		log.Printf("reviews login: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return nil, false
	}
	if h == nil {
		return nil, false
	}
	var plan, status, trialEndsAt string
	if b := h.WorkspaceBilling; b != nil && b.Loaded {
		plan, status, trialEndsAt = b.Plan, b.Status, b.TrialEndsAt
	}
	if !billing.ResolveCapabilitiesAt(plan, status, trialEndsAt, h.Workspace.Username, at, d.getenv).HasReviews {
		http.NotFound(w, r)
		return nil, false
	}
	if !team.Can(h.RoleOrOwner(), team.PermInboxWrite) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return nil, false
	}
	return h, true
}

// owned loads the review from the path id, scoped to the owner and the signed-in
// member's AllowedApartmentIDs when delegated.
func (d Deps) owned(w http.ResponseWriter, r *http.Request, h *session.Host) (Review, bool) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return Review{}, false
	}
	rv, err := d.store().Get(r.Context(), h.Workspace.ID, id)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return Review{}, false
	}
	if err != nil {
		log.Printf("reviews lookup: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return Review{}, false
	}
	if len(h.AllowedApartmentIDs) > 0 && (rv.ApartmentID == 0 || !h.CanAccessApartment(rv.ApartmentID)) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return Review{}, false
	}
	return rv, true
}

// PageHandler handles GET /reviews?tab=needs_reply|published.
func PageHandler(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := d.now()
		h, ok := d.allowed(w, r, at)
		if !ok {
			return
		}
		tab := "needs_reply"
		if r.URL.Query().Get("tab") == "published" {
			tab = "published"
		}
		revs, err := d.store().List(r.Context(), h.Workspace.ID, tab == "published")
		if err != nil {
			log.Printf("reviews list: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		data := pageData{
			Tab:           tab,
			Notice:        noticeKeys[r.URL.Query().Get("notice")],
			NeedsPath:     "/reviews?tab=needs_reply",
			PublishedPath: "/reviews?tab=published",
		}
		for _, rv := range revs {
			if len(h.AllowedApartmentIDs) > 0 && (rv.ApartmentID == 0 || !h.CanAccessApartment(rv.ApartmentID)) {
				continue
			}
			data.Items = append(data.Items, toView(rv))
		}
		d.respond(w, r, h, data, at)
	}
}

// DraftHandler handles POST /reviews/{id}/draft. The Leon call runs before any write.
func DraftHandler(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := d.now()
		h, ok := d.allowed(w, r, at)
		if !ok {
			return
		}
		rv, ok := d.owned(w, r, h)
		if !ok || !d.csrfOK(w, r, at) {
			return
		}
		draft, err := d.draft(r.Context(), rv, hostweb.Lang(r))
		if err != nil {
			log.Printf("reviews draft: %v", err)
			http.Redirect(w, r, "/reviews?tab=needs_reply&notice=draft_unavailable", http.StatusSeeOther)
			return
		}
		if err := d.store().SaveDraft(r.Context(), h.Workspace.ID, rv.ID, draft, at); err != nil {
			log.Printf("reviews save draft: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/reviews?tab=needs_reply&notice=draft_saved", http.StatusSeeOther)
	}
}

// ReplyHandler handles POST /reviews/{id}/reply. The provider call runs outside any DB transaction,
// and the row is marked replied only after the provider accepts the reply.
func ReplyHandler(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := d.now()
		h, ok := d.allowed(w, r, at)
		if !ok {
			return
		}
		rv, ok := d.owned(w, r, h)
		if !ok || !d.csrfOK(w, r, at) {
			return
		}
		if rv.IsReplied {
			http.Redirect(w, r, "/reviews?tab=published", http.StatusSeeOther)
			return
		}
		body := strings.TrimSpace(r.PostFormValue("reply"))
		if body == "" {
			body = strings.TrimSpace(rv.DraftReply)
		}
		if body == "" || len(body) > maxReplyBytes {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		if d.Provider == nil {
			http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
			return
		}
		claimer, hasClaim := d.store().(ReplyClaimer)
		if hasClaim {
			won, err := claimer.ClaimReply(r.Context(), h.Workspace.ID, rv.ID, at)
			if err != nil {
				log.Printf("reviews claim reply: %v", err)
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
				return
			}
			if !won {
				http.Error(w, "Conflict", http.StatusConflict)
				return
			}
		}
		if err := d.Provider.ReplyReview(r.Context(), rv.ExternalID, body); err != nil {
			log.Printf("reviews provider reply: %v", err)
			if hasClaim {
				outcome := "unknown_outcome"
				if errors.Is(err, pms.ErrForbidden) || errors.Is(err, pms.ErrNotFound) {
					outcome = "failed"
				}
				_ = claimer.MarkReplyOutcome(r.Context(), h.Workspace.ID, rv.ID, outcome, "provider_error", at)
			}
			http.Error(w, "Bad Gateway", http.StatusBadGateway)
			return
		}
		if err := d.store().MarkReplied(r.Context(), h.Workspace.ID, rv.ID, body, at); err != nil {
			log.Printf("reviews mark replied: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/reviews?tab=published&notice=posted", http.StatusSeeOther)
	}
}
