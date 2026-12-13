package inbox

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/team"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

// settingsPageData matches templates/inbox_settings.tmpl.
type settingsPageData struct {
	Notice          string
	BackHref        string
	LeonSavePath    string
	JourneySavePath string
	GuideSavePath   string
	CanManageShared bool
	Tone            string
	CzechAddressing string
	Policy          leonPolicyForm
	Graduation      shadowGraduationCard
	Properties      []PropertyJourneySetting
	GuideCards      []guideCardView
	EditCard        *WorkspaceGuideCard
	TopicOptions    []guideTopicOption
	GuideImport     guideImportPanel
	Tab             string
}

// guideTopicOption is one Guide topic: Value is the stored enum, Label the
// page-language title.
type guideTopicOption struct {
	Value string
	Label string
}

// guideCardView is a workspace Guide card with its topic and visibility shown
// in the page language.
type guideCardView struct {
	WorkspaceGuideCard
	TopicLabel      string
	VisibilityLabel string
}

func guideTopicOptions(lang string) []guideTopicOption {
	topics := ai.GuideTopics()
	out := make([]guideTopicOption, 0, len(topics))
	for _, topic := range topics {
		out = append(out, guideTopicOption{Value: topic, Label: ai.GuideTopicTitle(topic, lang)})
	}
	return out
}

func guideVisibilityLabel(vis, lang string) string {
	key := "inbox.settings.guide.vis_booked"
	switch vis {
	case "everyone":
		key = "inbox.settings.guide.vis_everyone"
	case "host":
		key = "inbox.settings.guide.vis_host"
	}
	return inboxCatalog.T(lang, key, nil)
}

func guideCardViews(cards []WorkspaceGuideCard, lang string) []guideCardView {
	out := make([]guideCardView, 0, len(cards))
	for _, c := range cards {
		out = append(out, guideCardView{
			WorkspaceGuideCard: c,
			TopicLabel:         ai.GuideTopicTitle(c.Topic, lang),
			VisibilityLabel:    guideVisibilityLabel(c.Visibility, lang),
		})
	}
	return out
}

var settingsNoticeTab = map[string]string{
	"settings_saved": "leon",
	"journey_saved":  "journey",
	"card_saved":     "guide",
	"card_deleted":   "guide",
}

// resolveSettingsTab picks the visible settings tab. Shared tabs need
// workspace-wide access; scoped managers always land on the journey tab.
func resolveSettingsTab(raw string, canManageShared bool) string {
	switch raw {
	case "journey":
		return raw
	case "leon", "guide":
		if canManageShared {
			return raw
		}
	}
	if canManageShared {
		return "leon"
	}
	return "journey"
}

func filterJourneyPropsForHost(props []PropertyJourneySetting, h *session.Host) []PropertyJourneySetting {
	if len(h.AllowedApartmentIDs) == 0 {
		return props
	}
	out := make([]PropertyJourneySetting, 0, len(props))
	for _, p := range props {
		if h.CanAccessApartment(p.ApartmentID) {
			out = append(out, p)
		}
	}
	return out
}

// canWriteWorkspaceGuide reports whether this session may write workspace-default
// Guide content: no apartment restriction and the pricing-write permission the
// central router enforces for /inbox/settings.
func canWriteWorkspaceGuide(h *session.Host) bool {
	if len(h.AllowedApartmentIDs) > 0 {
		return false
	}
	return team.Can(h.RoleOrOwner(), team.PermPricingWrite)
}

func requireWorkspaceWideSettings(w http.ResponseWriter, h *session.Host) bool {
	if !canWriteWorkspaceGuide(h) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return false
	}
	return true
}

func redirectSettingsNotice(w http.ResponseWriter, r *http.Request, notice string) {
	dest := "/inbox/settings?notice=" + notice
	if tab := settingsNoticeTab[notice]; tab != "" {
		dest += "&tab=" + tab
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}

// InboxSettingsPageHandler handles GET /inbox/settings: Leon Inbox preferences,
// per-property automated OTA check-in journey toggles, and workspace-default
// Guide cards (apartment_id IS NULL).
func (d InboxDeps) settingsScope(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, bool) {
	h, ok := d.scope(w, r, at)
	if !ok {
		return nil, false
	}
	if !team.Can(h.RoleOrOwner(), team.PermPricingWrite) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return nil, false
	}
	return h, true
}

func InboxSettingsPageHandler(deps InboxDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		h, ok := deps.settingsScope(w, r, at)
		if !ok {
			return
		}
		ss, ok := deps.store().(SettingsStore)
		if !ok {
			http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
			return
		}
		owner := h.Workspace.ID
		canManageShared := len(h.AllowedApartmentIDs) == 0
		lps, isPolicy := deps.store().(LeonPolicyStore)
		if !isPolicy {
			http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
			return
		}
		var policy ai.LeonAutonomyPolicy
		var tone ai.WorkspaceLeonTone
		var cards []WorkspaceGuideCard
		var err error
		if canManageShared {
			if tone, err = ss.GetLeonSettings(r.Context(), owner); err != nil {
				serverError(w, "settings load leon", err)
				return
			}
			if policy, err = lps.GetLeonPolicy(r.Context(), owner, nil); err != nil {
				serverError(w, "settings load leon policy", err)
				return
			}
			if cards, err = ss.ListWorkspaceGuideCards(r.Context(), owner); err != nil {
				serverError(w, "settings load guide", err)
				return
			}
		}
		props, err := ss.ListPropertyJourneySettings(r.Context(), owner)
		if err != nil {
			serverError(w, "settings load journey", err)
			return
		}
		props = filterJourneyPropsForHost(props, h)
		var editCard *WorkspaceGuideCard
		if canManageShared {
			if rawEdit := strings.TrimSpace(r.URL.Query().Get("edit_card")); rawEdit != "" {
				if cid, perr := strconv.ParseInt(rawEdit, 10, 64); perr == nil && cid > 0 {
					for i := range cards {
						if cards[i].ID == cid {
							c := cards[i]
							editCard = &c
							break
						}
					}
				}
			}
		}
		graduation := shadowGraduationCard{
			Tone:            tone.Tone,
			CzechAddressing: tone.CzechAddressing,
			Policy:          newLeonPolicyForm(policy),
		}
		if lac, ok := deps.store().(LeonApprovalCounter); ok && canManageShared {
			if n, err := lac.CountLeonApprovedDrafts(r.Context(), owner); err == nil {
				graduation.Approvals = n
				graduation.Show = shadowGraduationEligible(policy.Autopilot, n)
			}
		}
		lang := hostweb.Lang(r)
		tab := resolveSettingsTab(r.URL.Query().Get("tab"), canManageShared)
		var guideImport guideImportPanel
		if canManageShared && tab == "guide" {
			requested, _ := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("apt_id")), 10, 64)
			guideImport, err = buildGuideImportPanel(r.Context(), deps.store(), h, owner, guideImportModeName(deps.GuideImport), requested, cards, lang)
			if err != nil {
				serverError(w, "settings load guide import", err)
				return
			}
		}
		data := settingsPageData{
			Notice:          noticeKey(r.URL.Query().Get("notice")),
			BackHref:        "/inbox",
			LeonSavePath:    "/inbox/settings/leon",
			JourneySavePath: "/inbox/settings/journey",
			GuideSavePath:   "/inbox/settings/guide",
			CanManageShared: canManageShared,
			Tone:            tone.Tone,
			CzechAddressing: tone.CzechAddressing,
			Policy:          newLeonPolicyForm(policy),
			Graduation:      graduation,
			Properties:      props,
			GuideCards:      guideCardViews(cards, lang),
			EditCard:        editCard,
			TopicOptions:    guideTopicOptions(lang),
			GuideImport:     guideImport,
			Tab:             tab,
		}
		deps.respondSettings(w, r, h, data, at)
	}
}

// InboxLeonSettingsPostHandler handles POST /inbox/settings/leon.
func InboxLeonSettingsPostHandler(deps InboxDeps) http.HandlerFunc {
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
		tone := strings.TrimSpace(r.PostFormValue("tone"))
		if tone != "friendly" && tone != "formal" {
			redirectSettingsNotice(w, r, "invalid")
			return
		}
		addr := strings.TrimSpace(r.PostFormValue("czech_addressing"))
		if addr != "vykani" && addr != "tykani" {
			redirectSettingsNotice(w, r, "invalid")
			return
		}
		policy, ok := parseLeonPolicyForm(r)
		if !ok {
			redirectSettingsNotice(w, r, "invalid")
			return
		}
		lps, isPolicy := deps.store().(LeonPolicyStore)
		if !isPolicy {
			http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
			return
		}
		level := 1
		if policy.Autopilot {
			level = 2
		}
		cfg := ai.WorkspaceLeonTone{
			Tone:            tone,
			CzechAddressing: addr,
			AutoReplyLevel:  level,
		}
		if txStore, ok := deps.store().(LeonPolicyTxStore); ok {
			err := txStore.WithLeonPolicyTx(r.Context(), h.Workspace.ID, func(db leonPolicyDB) error {
				if err := saveLeonSettingsRow(r.Context(), db, h.Workspace.ID, cfg, stamp(at)); err != nil {
					return err
				}
				return saveLeonPolicyRow(r.Context(), db, h.Workspace.ID, nil, policy, stamp(at))
			})
			if err != nil {
				serverError(w, "settings save leon", err)
				return
			}
		} else {
			if err := ss.SaveLeonSettings(r.Context(), h.Workspace.ID, cfg, stamp(at)); err != nil {
				serverError(w, "settings save leon", err)
				return
			}
			if err := lps.SaveLeonPolicy(r.Context(), h.Workspace.ID, nil, policy, stamp(at)); err != nil {
				serverError(w, "settings save leon policy", err)
				return
			}
		}
		redirectSettingsNotice(w, r, "settings_saved")
	}
}

// InboxJourneySettingsPostHandler handles POST /inbox/settings/journey.
func InboxJourneySettingsPostHandler(deps InboxDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		h, ok := deps.settingsScope(w, r, at)
		if !ok || !deps.csrfOK(w, r, at) {
			return
		}
		ss, ok := deps.store().(SettingsStore)
		if !ok {
			http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
			return
		}
		owner := h.Workspace.ID
		props, err := ss.ListPropertyJourneySettings(r.Context(), owner)
		if err != nil {
			serverError(w, "settings load journey", err)
			return
		}
		props = filterJourneyPropsForHost(props, h)
		updates := make([]PropertyJourneySetting, 0, len(props))
		for _, p := range props {
			idStr := strconv.FormatInt(p.ApartmentID, 10)
			updates = append(updates, PropertyJourneySetting{
				ApartmentID:         p.ApartmentID,
				AutoWelcomeEnabled:  r.PostFormValue("welcome_"+idStr) == "1",
				AutoReminderEnabled: r.PostFormValue("reminder_"+idStr) == "1",
			})
		}
		if err := ss.SavePropertyJourneySettings(r.Context(), owner, updates, stamp(at)); err != nil {
			serverError(w, "settings save journey", err)
			return
		}
		redirectSettingsNotice(w, r, "journey_saved")
	}
}

// InboxWorkspaceGuidePostHandler handles POST /inbox/settings/guide to create
// or update a workspace-default Guide card (apartment_id IS NULL).
func InboxWorkspaceGuidePostHandler(deps InboxDeps) http.HandlerFunc {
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
		var cardID int64
		if rawID := strings.TrimSpace(r.PostFormValue("card_id")); rawID != "" {
			parsed, err := strconv.ParseInt(rawID, 10, 64)
			if err != nil || parsed <= 0 {
				redirectSettingsNotice(w, r, "invalid")
				return
			}
			cardID = parsed
		}
		topic := strings.TrimSpace(r.PostFormValue("topic"))
		title := strings.TrimSpace(r.PostFormValue("title"))
		location := strings.TrimSpace(r.PostFormValue("location"))
		steps := strings.TrimSpace(r.PostFormValue("steps"))
		watchOut := strings.TrimSpace(r.PostFormValue("watch_out"))
		vis := strings.TrimSpace(r.PostFormValue("visibility"))
		if vis != "everyone" && vis != "booked" {
			vis = "booked"
		}
		if ai.GuideTopicIndex(topic) >= len(ai.GuideTopics()) ||
			title == "" || utf8.RuneCountInString(title) > 120 ||
			steps == "" || utf8.RuneCountInString(steps) > 4000 ||
			utf8.RuneCountInString(location) > 500 ||
			utf8.RuneCountInString(watchOut) > 1000 {
			redirectSettingsNotice(w, r, "invalid")
			return
		}
		card := WorkspaceGuideCard{
			ID:         cardID,
			Topic:      topic,
			Title:      title,
			Location:   location,
			Steps:      steps,
			WatchOut:   watchOut,
			Visibility: vis,
		}
		if _, err := ss.UpsertWorkspaceGuideCard(r.Context(), h.Workspace.ID, card, stamp(at)); err != nil {
			if errors.Is(err, ErrThreadNotFound) {
				http.NotFound(w, r)
				return
			}
			serverError(w, "settings save guide card", err)
			return
		}
		redirectSettingsNotice(w, r, "card_saved")
	}
}

// InboxWorkspaceGuideDeleteHandler handles POST /inbox/settings/guide/{id}/delete.
func InboxWorkspaceGuideDeleteHandler(deps InboxDeps) http.HandlerFunc {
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
		cardID, ok := threadID(r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		deleted, err := ss.DeleteWorkspaceGuideCard(r.Context(), h.Workspace.ID, cardID)
		if err != nil {
			serverError(w, "settings delete guide card", err)
			return
		}
		if !deleted {
			http.NotFound(w, r)
			return
		}
		redirectSettingsNotice(w, r, "card_deleted")
	}
}
