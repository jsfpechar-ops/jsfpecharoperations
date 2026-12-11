// Package pmscal serves the Ultra multi-channel calendar and the canonical ARI editor.
package pmscal

import (
	"embed"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

//go:embed i18n.json
var calendarI18nJSON []byte

var calendarCatalog = hostweb.Load(calendarI18nJSON)

//go:embed templates/*.tmpl
var calendarTemplateFS embed.FS

var calendarTemplates = layout.MustParse(calendarCatalog, calendarTemplateFS, "templates/*.tmpl")

// LoginFunc resolves the signed-in host. It returns (nil, nil) after writing a redirect.
type LoginFunc func(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, error)

// CSRFCheck validates the _csrf form field. It writes the rejection itself and returns false.
type CSRFCheck func(w http.ResponseWriter, r *http.Request, at time.Time) bool

// RenderFunc renders the calendar page. Tests replace it to inspect the data and status.
type RenderFunc func(w http.ResponseWriter, r *http.Request, h *session.Host, data calendarPageData, status int) error

// CalendarDeps wires the calendar routes. Nil optional fields fall back to production code.
type CalendarDeps struct {
	Pool     *pgxpool.Pool
	Getenv   func(string) string
	Now      func() time.Time
	Login    LoginFunc
	CSRF     CSRFCheck
	Store    CalendarStore
	Provider pms.Provider
	Render   RenderFunc
}

type aptOption struct {
	ID       int64
	Name     string
	Selected bool
}

type dayCell struct {
	Date       string
	Label      string
	PriceMajor int64
	MinStay    int
	Blocked    bool
}

type ariForm struct {
	ApartmentID int64
	From        string
	To          string
	Mode        string // "unchanged" | "open" | "blocked"
	PriceMajor  string
	MinStay     string
	CTA         string // "unchanged" | "1" | "0"
	CTD         string
	StopSell    string
	Days        string // "all" | "weekdays" | "weekend"
}

// calendarPageData matches the fields read by templates/calendar.tmpl.
type calendarPageData struct {
	Apartments   []aptOption
	ApartmentID  int64
	Days         []dayCell
	Form         ariForm
	Synced       bool
	NotConnected bool
	Notice       string
	ErrorKey     string

	View             string
	GanttDays        int
	MonthParam       string
	MonthPrev        string
	MonthNext        string
	MonthToday       string
	MonthTitleKey    string
	MonthYear        int
	MonthCells       []monthCell
	MonthWeekdayKeys []string
	CalWeeks         [][]monthCell
	WeekStart        string
	WeekPrev         string
	WeekNext         string
	WeekToday        string
	Year             int
	YearPrev         int
	YearNext         int
	YearToday        int
	YearMonths       []yearMonth

	SelectedName       string
	Timeline           []TimelineRow
	Groups             []TimelineGroup
	TimelineCategories []timelineCategory
	TimelineDays       []timelineDay
	TimelineStart      string
	PrevStart          string
	NextStart          string
	TodayStart         string
	RangeStart         string
	RangeEnd           string
}

func (d CalendarDeps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d CalendarDeps) getenv(key string) string {
	if d.Getenv != nil {
		return d.Getenv(key)
	}
	return os.Getenv(key)
}

func (d CalendarDeps) store() CalendarStore {
	if d.Store != nil {
		return d.Store
	}
	return &PGStore{Pool: d.Pool}
}

func (d CalendarDeps) loginHost(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, error) {
	if d.Login != nil {
		return d.Login(w, r, at)
	}
	return hostweb.Login(w, r, d.Pool, d.getenv, at)
}

func (d CalendarDeps) csrfOK(w http.ResponseWriter, r *http.Request, at time.Time) bool {
	if d.CSRF != nil {
		return d.CSRF(w, r, at)
	}
	return hostweb.CSRF(w, r, d.getenv, at)
}

func (d CalendarDeps) respond(w http.ResponseWriter, r *http.Request, h *session.Host, data calendarPageData, status int, at time.Time) {
	var err error
	if d.Render != nil {
		err = d.Render(w, r, h, data, status)
	} else {
		page := layout.Page{
			Title:    calendarCatalog.T(hostweb.Lang(r), "pmscal.title", nil),
			Nav:      "calendar",
			BodyKind: "detail",
			V2:       true,
			Status:   status,
		}
		err = layout.Render(w, r, layout.Env{Pool: d.Pool, Getenv: d.getenv, Now: at}, h, page, calendarTemplates, "calendar", data)
	}
	if err != nil {
		log.Printf("calendar render: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}
}
