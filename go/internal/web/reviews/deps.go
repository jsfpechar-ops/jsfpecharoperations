package reviews

import (
	"context"
	"embed"
	"errors"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/exceptions"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

//go:embed i18n.json
var i18nJSON []byte

var catalog = hostweb.Load(i18nJSON)

//go:embed templates/*.tmpl
var templateFS embed.FS

var templates = layout.MustParse(catalog, templateFS, "templates/*.tmpl")

// ErrDraftUnavailable means no Leon drafter is wired; the page then asks the host to write the reply.
var ErrDraftUnavailable = errors.New("reviews: draft unavailable")

// Drafter writes a Leon draft reply in the guest's language.
type Drafter interface {
	DraftReply(ctx context.Context, rev Review, lang string) (string, error)
}

// LoginFunc resolves the signed-in host. It returns (nil, nil) after writing a redirect.
type LoginFunc func(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, error)

// CSRFCheck validates the _csrf form field. It writes the rejection itself and returns false.
type CSRFCheck func(w http.ResponseWriter, r *http.Request, at time.Time) bool

// RenderFunc renders the reviews page. Tests replace it to inspect the data.
type RenderFunc func(w http.ResponseWriter, r *http.Request, h *session.Host, data pageData) error

// Deps wires the reviews routes. Nil optional fields fall back to production code.
type Deps struct {
	Pool     *pgxpool.Pool
	Getenv   func(string) string
	Now      func() time.Time
	Login    LoginFunc
	CSRF     CSRFCheck
	Store    Store
	Provider pms.Provider
	Drafter  Drafter
	Raise    RaiseFunc
	Render   RenderFunc
}

func (d Deps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d Deps) getenv(key string) string {
	if d.Getenv != nil {
		return d.Getenv(key)
	}
	return os.Getenv(key)
}

func (d Deps) store() Store {
	if d.Store != nil {
		return d.Store
	}
	return PGStore{Pool: d.Pool}
}

func (d Deps) service() Service {
	raise := d.Raise
	if raise == nil {
		raise = func(ctx context.Context, in exceptions.RaiseInput, at time.Time) (int64, error) {
			return exceptions.Raise(ctx, d.Pool, in, at)
		}
	}
	return Service{Store: d.store(), Raise: raise}
}

func (d Deps) loginHost(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, error) {
	if d.Login != nil {
		return d.Login(w, r, at)
	}
	return hostweb.Login(w, r, d.Pool, d.getenv, at)
}

func (d Deps) csrfOK(w http.ResponseWriter, r *http.Request, at time.Time) bool {
	if d.CSRF != nil {
		return d.CSRF(w, r, at)
	}
	return hostweb.CSRF(w, r, d.getenv, at)
}

func (d Deps) draft(ctx context.Context, rv Review, lang string) (string, error) {
	if d.Drafter == nil {
		return "", ErrDraftUnavailable
	}
	return d.Drafter.DraftReply(ctx, rv, lang)
}

func (d Deps) respond(w http.ResponseWriter, r *http.Request, h *session.Host, data pageData, at time.Time) {
	var err error
	if d.Render != nil {
		err = d.Render(w, r, h, data)
	} else {
		page := layout.Page{
			Title:    catalog.T(hostweb.Lang(r), "reviews.title", nil),
			Nav:      "inbox",
			Section:  "reviews",
			BodyKind: "detail",
			V2:       true,
		}
		err = layout.Render(w, r, layout.Env{Pool: d.Pool, Getenv: d.getenv, Now: at}, h, page, templates, "reviews", data)
	}
	if err != nil {
		log.Printf("reviews render: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}
}
