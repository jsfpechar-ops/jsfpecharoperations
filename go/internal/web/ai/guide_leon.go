package ai

// The host's Leon (AI) switch pages of App/app/routes/guest_guide.py (brief
// 1446): GET and POST /apartments/{id}/leon (leon_page 125-145, leon_save
// 148-177). The wizard under /apartments/{id}/leon/setup is another file and
// another thread. Switching Leon on stores the terms version the host ticked;
// nothing here calls a model.

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
)

func init() {
	guideAdd("GET", "/apartments/{id}/leon", (*guideServer).leonPage)
	guideAdd("POST", "/apartments/{id}/leon", (*guideServer).leonSave)
}

// guideLeonUTC is _leon_utc: f"{value[:16].replace('T', ' ')} UTC", "" for none.
func guideLeonUTC(value string) string {
	if value == "" {
		return ""
	}
	return strings.ReplaceAll(guideTruncate(value, 16), "T", " ") + " UTC"
}

// guideLeonData is the context of guide_leon.tmpl.
type guideLeonData struct {
	Apartment       *guideApartment
	State           string
	Live            bool
	GuidePublished  bool
	QuestionsOpen   int64
	SetupHref       string
	GuideHref       string
	QuestionsHref   string
	TryHref         string
	ShowTry         bool
	TryBlocked      bool
	NeedGuide       bool
	NeedTerms       bool
	LeonOn          bool
	TermsAccepted   bool
	TermsAcceptedAt string
}

// leonPage is GET /apartments/{id}/leon.
func (s *guideServer) leonPage(w http.ResponseWriter, r *http.Request) {
	q, ok := s.enter(w, r)
	if !ok {
		return
	}
	a, ok := s.home(w, q)
	if !ok {
		return
	}
	ctx := r.Context()
	offered, err := s.leonOffered(ctx, a.ID)
	if err != nil {
		guideFail(w, err)
		return
	}
	if !offered {
		guideNotFound(w)
		return
	}
	data, err := s.leonPageData(ctx, q, a)
	if err != nil {
		guideFail(w, err)
		return
	}
	t := func(key string) string { return guideCatalog.T(q.lang, key, nil) }
	page := layout.Page{Title: t("leon_page.title") + " · " + a.InternalName + " · UbyHost", BodyKind: "settings", V2: true}
	s.render(w, q, "guide_leon", page, http.StatusOK, data)
}

func (s *guideServer) leonStore() LeonStore {
	return LeonStore{HavelStore: HavelStore{Pool: s.pool, Env: s.lookupEnv}}
}

func (s *guideServer) leonPageData(ctx context.Context, q *guideReq, a *guideApartment) (guideLeonData, error) {
	progress, err := s.progress(ctx, a.ID)
	if err != nil {
		return guideLeonData{}, err
	}
	pub, err := s.guidePublished(ctx, a.ID)
	if err != nil {
		return guideLeonData{}, err
	}
	state := guideLeonState(a, progress.Live)
	idText := strconv.FormatInt(a.ID, 10)
	base := "/apartments/" + idText
	open, err := s.openQuestions(ctx, a.ID)
	if err != nil {
		return guideLeonData{}, err
	}
	termsOK := a.LeonTermsVersion == guideLeonTermsVersion
	leonOn := a.LeonEnabled && termsOK
	needTerms := a.LeonTermsVersion != guideLeonTermsVersion
	showTry := leonOn && progress.Live
	var tryBlocked bool
	if showTry {
		left, e := s.leonStore().TryLeft(ctx, a.ID, q.at)
		if e != nil {
			return guideLeonData{}, e
		}
		tryBlocked = left <= 0
	}
	termsAccepted := termsOK && a.LeonTermsAcceptedAt != ""
	return guideLeonData{
		Apartment: a, State: state, Live: progress.Live, GuidePublished: pub,
		QuestionsOpen: open, SetupHref: base + "/leon/setup", GuideHref: base + "/guide",
		QuestionsHref: base + "/guide/questions", TryHref: base + "/leon/setup/try",
		ShowTry: showTry, TryBlocked: tryBlocked, NeedGuide: !progress.Live, NeedTerms: needTerms,
		LeonOn: leonOn, TermsAccepted: termsAccepted, TermsAcceptedAt: guideLeonUTC(a.LeonTermsAcceptedAt),
	}, nil
}

// leonSave is POST /apartments/{id}/leon: accept terms, switch on, or off.
func (s *guideServer) leonSave(w http.ResponseWriter, r *http.Request) {
	q, ok := s.enter(w, r)
	if !ok {
		return
	}
	a, ok := s.home(w, q)
	if !ok {
		return
	}
	ctx := r.Context()
	idText := strconv.FormatInt(a.ID, 10)
	page := "/apartments/" + idText + "/leon"
	setup := "/apartments/" + idText + "/leon/setup"
	action, _ := guideFormValue(r, "action")
	if action == "off" {
		if err := s.setLeon(ctx, q, false, ""); err != nil {
			guideFail(w, err)
			return
		}
		q.back(w, page, q.flash("flash.guest_guide.leon_off", nil), hostweb.Flash{})
		return
	}
	offered, err := s.leonOffered(ctx, a.ID)
	if err != nil {
		guideFail(w, err)
		return
	}
	if !offered {
		guideNotFound(w)
		return
	}
	switch action {
	case "accept":
		if terms, _ := guideFormValue(r, "terms"); terms != "1" {
			q.back(w, setup+"/terms", hostweb.Flash{}, q.flash("flash.error.leon_terms", nil))
			return
		}
		if err := s.acceptLeonTerms(ctx, q); err != nil {
			guideFail(w, err)
			return
		}
		q.back(w, setup+"/switch_on", hostweb.Flash{}, hostweb.Flash{})
	case "on":
		terms, _ := guideFormValue(r, "terms")
		if terms == "1" {
			if err := s.setLeon(ctx, q, true, guideStamp(q.at)); err != nil {
				guideFail(w, err)
				return
			}
		} else if a.LeonTermsVersion == guideLeonTermsVersion {
			if err := s.enableLeon(ctx, q); err != nil {
				guideFail(w, err)
				return
			}
		} else {
			q.back(w, setup+"/terms", hostweb.Flash{}, q.flash("flash.error.leon_terms", nil))
			return
		}
		q.back(w, page, q.flash("flash.guest_guide.leon_on", nil), hostweb.Flash{})
	default:
		q.back(w, page, hostweb.Flash{}, hostweb.Flash{})
	}
}

func (s *guideServer) acceptLeonTerms(ctx context.Context, q *guideReq) error {
	idText := strconv.FormatInt(q.apt, 10)
	at := guideStamp(q.at)
	if _, err := s.pool.Exec(ctx, `UPDATE apartment SET leon_terms_version = $1, leon_terms_accepted_at = $2, leon_terms_accepted_by = $3 WHERE id = $4`,
		guideLeonTermsVersion, at, q.host.Account.ID, q.apt); err != nil {
		return err
	}
	return s.audit(ctx, q, "leon_terms_accepted", "apartment="+idText+" version="+guideLeonTermsVersion)
}

func (s *guideServer) enableLeon(ctx context.Context, q *guideReq) error {
	if _, err := s.pool.Exec(ctx, `UPDATE apartment SET leon_enabled = 1 WHERE id = $1`, q.apt); err != nil {
		return err
	}
	idText := strconv.FormatInt(q.apt, 10)
	return s.audit(ctx, q, "leon_on", "apartment="+idText)
}

// setLeon writes the switch and its audit row.
func (s *guideServer) setLeon(ctx context.Context, q *guideReq, on bool, at string) error {
	idText := strconv.FormatInt(q.apt, 10)
	if !on {
		if _, err := s.pool.Exec(ctx, `UPDATE apartment SET leon_enabled = 0 WHERE id = $1`, q.apt); err != nil {
			return err
		}
		return s.audit(ctx, q, "leon_switched_off", "apartment="+idText)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE apartment SET leon_enabled = 1, leon_terms_version = $1, leon_terms_accepted_at = $2, leon_terms_accepted_by = $3 WHERE id = $4`,
		guideLeonTermsVersion, at, q.host.Account.ID, q.apt); err != nil {
		return err
	}
	return s.audit(ctx, q, "leon_terms_accepted", "apartment="+idText+" version="+guideLeonTermsVersion)
}
