package inbox

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/team"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

// InboxCorrectHandler handles POST /inbox/{id}/correct: the one-tap Correct & teach.
// action=guide saves the host's correction as a Guide card (this flat, or all
// flats when the thread has no flat). action=suggest moves the matching topic to
// Suggest for this flat, or for the workspace when there is no flat.
func InboxCorrectHandler(deps InboxDeps) http.HandlerFunc {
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
		t, ok := deps.loadThreadForHost(w, r, h, id)
		if !ok {
			return
		}
		guideTopic := strings.TrimSpace(r.PostFormValue("guide_topic"))
		text := strings.TrimSpace(r.PostFormValue("correction"))
		action := strings.TrimSpace(r.PostFormValue("action"))
		topic, mapped := ai.LeonTopicForGuide(guideTopic)
		if !mapped || utf8.RuneCountInString(text) > 4000 || (action == "guide" && text == "") {
			redirectNotice(w, r, t.ID, "invalid")
			return
		}
		var aptID *int64
		scope := "all_flats"
		if t.ApartmentID != nil {
			aptID = t.ApartmentID
			scope = "this_flat"
		} else if !requireWorkspaceWideSettings(w, h) {
			return
		}
		txStore, ok := deps.store().(LeonPolicyTxStore)
		if !ok {
			http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
			return
		}
		switch action {
		case "guide":
			raw, err := json.Marshal(ai.DistillGuideProposal{
				Scope: scope,
				Topic: guideTopic,
				Title: correctionTitle(text),
				Steps: text,
			})
			if err != nil {
				serverError(w, "correct marshal", err)
				return
			}
			card, err := ai.ParseDistillGuideCard(raw)
			if err != nil {
				redirectNotice(w, r, t.ID, "invalid")
				return
			}
			err = txStore.WithLeonPolicyTx(r.Context(), owner, func(db leonPolicyDB) error {
				if _, err := saveGuideCardRow(r.Context(), db, owner, aptID, card, stamp(at)); err != nil {
					return err
				}
				return logLeonCorrection(r.Context(), db, owner, aptID, topic, "guide_saved", stamp(at))
			})
			if errors.Is(err, ErrThreadNotFound) {
				http.NotFound(w, r)
				return
			}
			if err != nil {
				serverError(w, "correct guide", err)
				return
			}
		case "suggest":
			if !team.Can(h.RoleOrOwner(), team.PermPricingWrite) {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			err := txStore.WithLeonPolicyTx(r.Context(), owner, func(db leonPolicyDB) error {
				if err := upsertLeonTopicOverride(r.Context(), db, owner, aptID, topic, ai.LeonSuggest, stamp(at)); err != nil {
					return err
				}
				return logLeonCorrection(r.Context(), db, owner, aptID, topic, "topic_suggest", stamp(at))
			})
			if err != nil {
				serverError(w, "correct suggest", err)
				return
			}
		default:
			redirectNotice(w, r, t.ID, "invalid")
			return
		}
		redirectNotice(w, r, t.ID, "corrected")
	}
}

func correctionTitle(text string) string {
	runes := []rune(text)
	if len(runes) > 80 {
		runes = runes[:80]
	}
	return string(runes)
}
