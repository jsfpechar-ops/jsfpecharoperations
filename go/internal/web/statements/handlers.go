// Package statements serves /statements: the owner's monthly performance statement and its CSV export.
package statements

import (
	"context"
	"embed"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	stmt "github.com/jsfpechar-ops/jsfpecharoperations/go/internal/statements"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/team"
)

//go:embed i18n.json
var statementsI18nJSON []byte

var statementsCatalog = hostweb.Load(statementsI18nJSON)

//go:embed templates/*.tmpl
var statementsTemplateFS embed.FS

var statementsTemplates = layout.MustParse(statementsCatalog, statementsTemplateFS, "templates/*.tmpl")

var monthRe = regexp.MustCompile(`^\d{4}-(0[1-9]|1[0-2])$`)

// LoginFunc resolves the signed-in host. It returns (nil, nil) after writing a redirect.
type LoginFunc func(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, error)

// RenderFunc renders the statements page. Tests replace it to inspect the data.
type RenderFunc func(w http.ResponseWriter, r *http.Request, h *session.Host, data pageData) error

// StatementsDeps wires the statements routes. Nil optional fields fall back to production code.
type StatementsDeps struct {
	Pool   *pgxpool.Pool
	Getenv func(string) string
	Now    func() time.Time
	Login  LoginFunc
	Render RenderFunc
}

type aptOption struct {
	ID       int64
	Name     string
	Selected bool
}

type pageData struct {
	YearMonth  string
	Apartments []aptOption
	Stmt       stmt.MonthlyStatement
	CSVPath    string
	Empty      bool
}

func (d StatementsDeps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d StatementsDeps) getenv(key string) string {
	if d.Getenv != nil {
		return d.Getenv(key)
	}
	return os.Getenv(key)
}

// scope runs the login and capability checks. Anyone without HasPMS gets a plain 404.
func (d StatementsDeps) scope(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, bool) {
	var h *session.Host
	var err error
	if d.Login != nil {
		h, err = d.Login(w, r, at)
	} else {
		h, err = hostweb.Login(w, r, d.Pool, d.getenv, at)
	}
	if err != nil {
		log.Printf("statements login: %v", err)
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
	if !billing.ResolveCapabilitiesAt(plan, status, trialEndsAt, h.Workspace.Username, at, d.getenv).HasPMS {
		http.NotFound(w, r)
		return nil, false
	}
	if !team.Can(h.RoleOrOwner(), team.PermStatementsRead) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return nil, false
	}
	return h, true
}

func loadApartments(ctx context.Context, pool *pgxpool.Pool, owner int64) ([]aptOption, error) {
	rows, err := pool.Query(ctx, `SELECT id, COALESCE(internal_name, '') FROM apartment
		WHERE owner_user_id = $1 AND active = 1 ORDER BY id`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []aptOption{}
	for rows.Next() {
		var a aptOption
		if err := rows.Scan(&a.ID, &a.Name); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// selection reads ?month= (default: this month) and ?apartment_id=. An apartment the owner does not have is a 404.
func (d StatementsDeps) selection(w http.ResponseWriter, r *http.Request, at time.Time, h *session.Host) (string, *int64, []aptOption, bool) {
	month := strings.TrimSpace(r.URL.Query().Get("month"))
	if month == "" {
		month = at.UTC().Format("2006-01")
	}
	if !monthRe.MatchString(month) {
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return "", nil, nil, false
	}
	apts, err := loadApartments(r.Context(), d.Pool, h.Workspace.ID)
	if err != nil {
		log.Printf("statements apartments: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return "", nil, nil, false
	}
	if len(h.AllowedApartmentIDs) > 0 {
		filtered := make([]aptOption, 0, len(apts))
		for _, a := range apts {
			if h.CanAccessApartment(a.ID) {
				filtered = append(filtered, a)
			}
		}
		apts = filtered
	}
	raw := strings.TrimSpace(r.URL.Query().Get("apartment_id"))
	if raw == "" {
		return month, nil, apts, true
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return "", nil, nil, false
	}
	for i := range apts {
		if apts[i].ID == id {
			apts[i].Selected = true
			return month, &id, apts, true
		}
	}
	http.NotFound(w, r)
	return "", nil, nil, false
}

func (d StatementsDeps) respond(w http.ResponseWriter, r *http.Request, h *session.Host, data pageData, at time.Time) {
	var err error
	if d.Render != nil {
		err = d.Render(w, r, h, data)
	} else {
		page := layout.Page{
			Title:    statementsCatalog.T(hostweb.Lang(r), "statements.title", nil),
			Nav:      "stay_fees",
			Section:  "statements",
			BodyKind: "list",
			V2:       true,
		}
		err = layout.Render(w, r, layout.Env{Pool: d.Pool, Getenv: d.getenv, Now: at}, h, page, statementsTemplates, "statements", data)
	}
	if err != nil {
		log.Printf("statements render: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}
}

// StatementsPageHandler serves GET /statements.
func (d StatementsDeps) StatementsPageHandler(w http.ResponseWriter, r *http.Request) {
	at := d.now()
	h, ok := d.scope(w, r, at)
	if !ok {
		return
	}
	month, aptID, apts, ok := d.selection(w, r, at, h)
	if !ok {
		return
	}
	var st stmt.MonthlyStatement
	var err error
	if aptID != nil {
		st, err = stmt.GenerateMonthlyStatement(r.Context(), d.Pool, h.Workspace.ID, month, aptID)
	} else if len(h.AllowedApartmentIDs) > 0 {
		st, err = stmt.GenerateMonthlyStatementForApartments(r.Context(), d.Pool, h.Workspace.ID, month, h.AllowedApartmentIDs)
	} else {
		st, err = stmt.GenerateMonthlyStatement(r.Context(), d.Pool, h.Workspace.ID, month, nil)
	}
	if err != nil {
		log.Printf("statements generate: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	q := url.Values{"month": {month}}
	if aptID != nil {
		q.Set("apartment_id", strconv.FormatInt(*aptID, 10))
	}
	w.Header().Set("Cache-Control", "no-store")
	d.respond(w, r, h, pageData{
		YearMonth:  month,
		Apartments: apts,
		Stmt:       st,
		CSVPath:    "/statements/export.csv?" + q.Encode(),
		Empty:      len(apts) == 0,
	}, at)
}

// StatementsCSVHandler serves GET /statements/export.csv.
func (d StatementsDeps) StatementsCSVHandler(w http.ResponseWriter, r *http.Request) {
	at := d.now()
	h, ok := d.scope(w, r, at)
	if !ok {
		return
	}
	month, aptID, _, ok := d.selection(w, r, at, h)
	if !ok {
		return
	}
	var st stmt.MonthlyStatement
	var err error
	if aptID != nil {
		st, err = stmt.GenerateMonthlyStatement(r.Context(), d.Pool, h.Workspace.ID, month, aptID)
	} else if len(h.AllowedApartmentIDs) > 0 {
		st, err = stmt.GenerateMonthlyStatementForApartments(r.Context(), d.Pool, h.Workspace.ID, month, h.AllowedApartmentIDs)
	} else {
		st, err = stmt.GenerateMonthlyStatement(r.Context(), d.Pool, h.Workspace.ID, month, nil)
	}
	if err != nil {
		log.Printf("statements csv generate: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	body, err := stmt.FormatCSV(st)
	if err != nil {
		log.Printf("statements csv format: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="ubyhost-statement-%s.csv"`, month))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if _, err := w.Write(body); err != nil {
		log.Printf("statements csv write: %v", err)
	}
}
