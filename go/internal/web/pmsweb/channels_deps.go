package pmsweb

import (
	"context"
	"embed"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

//go:embed i18n.json
var channelsI18nJSON []byte

var channelsCatalog = hostweb.Load(channelsI18nJSON)

//go:embed templates/*.tmpl
var channelsTemplateFS embed.FS

var channelsTemplates = layout.MustParse(channelsCatalog, channelsTemplateFS, "templates/*.tmpl")

const (
	channexProviderName    = "channex"
	channelsDefaultBaseURL = "https://staging.channex.io"
	channelsWorkspaceTitle = "UbyHost"
	channelsCurrency       = "CZK"
	channelsTimezone       = "Europe/Prague"
	channelsMaxAdults      = 4
)

// LoginFunc resolves the signed-in host. It returns (nil, nil) after writing a redirect.
type LoginFunc func(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, error)

// CSRFCheck validates the _csrf form field. It writes the rejection itself and returns false.
type CSRFCheck func(w http.ResponseWriter, r *http.Request, at time.Time) bool

// AptLookup returns the apartment name only when it belongs to ownerUserID.
type AptLookup interface {
	ApartmentName(ctx context.Context, apartmentID, ownerUserID int64) (string, bool, error)
}

// FeedSync pulls the unacknowledged booking feed once.
type FeedSync interface {
	PollUnackedFeed(ctx context.Context) (acked, failed int, err error)
}

// RenderFunc renders the channels page. Tests replace it to inspect the data.
type RenderFunc func(w http.ResponseWriter, r *http.Request, h *session.Host, data channelsPageData) error

// ChannelsDeps wires the Channels routes. Nil optional fields fall back to production code.
type ChannelsDeps struct {
	Pool     *pgxpool.Pool
	Getenv   func(string) string
	Now      func() time.Time
	Login    LoginFunc
	CSRF     CSRFCheck
	Apts     AptLookup
	Store    pms.ProvisionStore
	Provider pms.Provider
	Feed     FeedSync
	Render   RenderFunc
	// FrameBase, when set, serves the Channel iFrame from this same-origin path
	// instead of Channex. Only the staging mock sets it.
	FrameBase string
	// OnConnected runs after a connect mints its token. The staging mock seeds demo data here.
	OnConnected func(ctx context.Context, ownerID, apartmentID int64, pm pms.PropertyMapRecord)
}

func (d ChannelsDeps) frameBase() string {
	if d.FrameBase != "" {
		return d.FrameBase
	}
	return d.channexBase()
}

// frameSrc is the CSP frame-src value for the iFrame origin.
func (d ChannelsDeps) frameSrc() string {
	if d.FrameBase != "" {
		return "'self'"
	}
	return channexOrigin(d.channexBase())
}

// channelsPageData matches the fields read by templates/channels.tmpl.
type channelsPageData struct {
	ApartmentName  string
	LastSync       string
	StatusKey      string
	ConnectPath    string
	SyncPath       string
	BackPath       string
	HubPath        string
	FrameURL       string
	Notice         string
	Steps          []channelsStep
	Pills          []channelsPill
	NeedsReconnect bool
	StatusBadge    string
	ConnectFailed  bool
}

// channelsPill is one Live Sync Health pill: a label plus its state badge.
type channelsPill struct {
	LabelKey   string
	StateKey   string
	BadgeClass string
}

type channelsScope struct {
	host  *session.Host
	aptID int64
	name  string
}

type pgAptLookup struct{ Pool *pgxpool.Pool }

func (p pgAptLookup) ApartmentName(ctx context.Context, apartmentID, ownerUserID int64) (string, bool, error) {
	var id int64
	var name string
	err := p.Pool.QueryRow(ctx, `SELECT id, internal_name FROM public.apartment WHERE id = $1 AND owner_user_id = $2`, apartmentID, ownerUserID).Scan(&id, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return name, true, nil
}

func (d ChannelsDeps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d ChannelsDeps) getenv(key string) string {
	if d.Getenv != nil {
		return d.Getenv(key)
	}
	return os.Getenv(key)
}

func (d ChannelsDeps) channexBase() string {
	if v := strings.TrimSpace(d.getenv("CHANNEX_BASE_URL")); v != "" {
		return v
	}
	return channelsDefaultBaseURL
}

// channexOrigin returns only scheme://host, so the CSP never allows a path or wildcard.
func channexOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		u, _ = url.Parse(channelsDefaultBaseURL)
	}
	return u.Scheme + "://" + u.Host
}

func (d ChannelsDeps) loginHost(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, error) {
	if d.Login != nil {
		return d.Login(w, r, at)
	}
	return hostweb.Login(w, r, d.Pool, d.getenv, at)
}

func (d ChannelsDeps) csrfOK(w http.ResponseWriter, r *http.Request, at time.Time) bool {
	if d.CSRF != nil {
		return d.CSRF(w, r, at)
	}
	return hostweb.CSRF(w, r, d.getenv, at)
}

func (d ChannelsDeps) apts() AptLookup {
	if d.Apts != nil {
		return d.Apts
	}
	return pgAptLookup{Pool: d.Pool}
}

func (d ChannelsDeps) store() pms.ProvisionStore {
	if d.Store != nil {
		return d.Store
	}
	return &pms.PGStore{Pool: d.Pool}
}
