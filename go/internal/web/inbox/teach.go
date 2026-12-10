package inbox

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

// InboxTeachHandler handles POST /inbox/{id}/teach: the one-tap Save to Guide.
func InboxTeachHandler(deps InboxDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		h, ok := deps.scope(w, r, at)
		if !ok || !deps.csrfOK(w, r, at) {
			return
		}
		owner := h.Workspace.ID
		id, ok := threadID(r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		t, ok := deps.loadThread(w, r, owner, id)
		if !ok {
			return
		}
		card, err := teachCard(r)
		if err != nil {
			redirectNotice(w, r, t.ID, "invalid")
			return
		}
		var aptID *int64
		if card.Scope == "this_flat" {
			if t.ApartmentID == nil {
				redirectNotice(w, r, t.ID, "no_apartment")
				return
			}
			aptID = t.ApartmentID
		}
		if aptID == nil && !canWriteWorkspaceGuide(h) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if _, err := deps.store().SaveGuideCard(r.Context(), owner, aptID, card, stamp(at)); err != nil {
			if errors.Is(err, ErrThreadNotFound) {
				http.NotFound(w, r)
				return
			}
			serverError(w, "save guide", err)
			return
		}
		redirectNotice(w, r, t.ID, "saved")
	}
}

// teachCard reads the Save to Guide form and validates it with the Leon parser,
// so the topic list and scope rules have one owner.
func teachCard(r *http.Request) (ai.DistillGuideProposal, error) {
	raw, err := json.Marshal(ai.DistillGuideProposal{
		Scope:    r.PostFormValue("scope"),
		Topic:    r.PostFormValue("topic"),
		Title:    r.PostFormValue("title"),
		Location: r.PostFormValue("location"),
		Steps:    r.PostFormValue("steps"),
		WatchOut: r.PostFormValue("watch_out"),
	})
	if err != nil {
		return ai.DistillGuideProposal{}, err
	}
	return ai.ParseDistillGuideCard(raw)
}
