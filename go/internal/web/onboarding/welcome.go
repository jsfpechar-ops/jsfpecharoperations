package onboarding

import (
	"bytes"
	"context"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

//go:embed welcometemplates/*.tmpl
var welcomeFiles embed.FS

//go:embed welcometemplates/i18n.json
var welcomeTextJSON []byte

var welcomeText = hostweb.Load(welcomeTextJSON)

var (
	welcomePageTpl = layout.MustParseFuncs(welcomeText, wizardFuncs, welcomeFiles, "welcometemplates/welcome.tmpl")
	welcomePropTpl = layout.MustParseFuncs(welcomeText, wizardFuncs, welcomeFiles, "welcometemplates/welcome_property.tmpl")
)

// RegisterWelcome mounts /welcome, /welcome/property, /welcome/ares, and
// /apartments/{id}/qr-card.pdf (B5 & M1).
func RegisterWelcome(mux *http.ServeMux, wrap WizardWrap, pool *pgxpool.Pool, getenv func(string) string, now func() time.Time) {
	s := &welcomeServer{pool: pool, getenv: getenv, now: now}
	mux.Handle("GET /welcome", wrap("/welcome", s.handleWelcome()))
	mux.Handle("GET /welcome/property", wrap("/welcome/property", s.handlePropertyGet()))
	mux.Handle("POST /welcome/property", wrap("/welcome/property", s.handlePropertyPost()))
	mux.Handle("POST /welcome/ares", wrap("/welcome/ares", s.handleARES()))
	mux.Handle("GET /apartments/{id}/qr-card.pdf", wrap("/apartments/{id}/qr-card.pdf", QRCardPDFHandler(pool, getenv, now)))
}

type welcomeServer struct {
	pool   *pgxpool.Pool
	getenv func(string) string
	now    func() time.Time
}

type welcomeView struct {
	TrialEndCZ string
}

type welcomeEntity struct {
	ID           int64
	Name         string
	ICO          string
	Seat         string
	ContactEmail string
}

type welcomePropertyForm struct {
	OperatorICO   string
	OperatorName  string
	OperatorSeat  string
	OperatorEmail string
	InternalName  string
	AddrSearch    string
	AddrStreet    string
	AddrHouseNo   string
	AddrOrientNo  string
	AddrObec      string
	AddrObecCast  string
	AddrOkres     string
	AddrZip       string
	CheckinHour   int
	CheckoutHour  int
}

type welcomePropertyView struct {
	Entities         []welcomeEntity
	SelectedEntityID int64
	Form             welcomePropertyForm
	Errors           map[string]string
	SummaryError     string
	ARESNotice       string
	ARESError        string
	OperatorSummary  string
	AddressSummary   string
	OperatorOpen     bool
	AddressOpen      bool
}

// ---- ARES lookup (reusing the same Czech business register contract) ----

var welcomeARESURL = "https://ares.gov.cz/ekonomicke-subjekty-v-be/rest/ekonomicke-subjekty/%s"

const (
	welcomeARESTimeout  = 4 * time.Second
	welcomeARESCacheTTL = 24 * time.Hour
	welcomeARESMaxBody  = 1 << 20
	welcomeARESScope    = "ares"
	welcomeARESRateMax  = 20
	welcomeARESRateWin  = 60 * 60
)

type welcomeARESResult struct {
	ICO  string `json:"ico"`
	Name string `json:"name"`
	Seat string `json:"seat"`
}

type welcomeARESCacheEntry struct {
	at   time.Time
	data *welcomeARESResult
}

var (
	welcomeARESMu    sync.Mutex
	welcomeARESCache = map[string]welcomeARESCacheEntry{}
)

func welcomeLookupARES(ctx context.Context, ico string, at time.Time) *welcomeARESResult {
	clean := stripSpaces(ico)
	if !billing.ICOOK(clean) {
		return nil
	}
	welcomeARESMu.Lock()
	if c, ok := welcomeARESCache[clean]; ok && at.Sub(c.at) < welcomeARESCacheTTL {
		welcomeARESMu.Unlock()
		return c.data
	}
	welcomeARESMu.Unlock()

	store := func(d *welcomeARESResult) {
		welcomeARESMu.Lock()
		defer welcomeARESMu.Unlock()
		if len(welcomeARESCache) > 1000 {
			welcomeARESCache = map[string]welcomeARESCacheEntry{}
		}
		welcomeARESCache[clean] = welcomeARESCacheEntry{at: at, data: d}
	}

	reqCtx, cancel := context.WithTimeout(ctx, welcomeARESTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, fmt.Sprintf(welcomeARESURL, clean), nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "UbyHost")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		store(nil)
		return nil
	}
	if resp.StatusCode >= 400 {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, welcomeARESMaxBody))
	if err != nil {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var payload map[string]any
	if err := dec.Decode(&payload); err != nil {
		return nil
	}
	name := strings.TrimSpace(jsonScalarString(payload["obchodniJmeno"]))
	if name == "" {
		return nil
	}
	var seat string
	if sidlo, ok := payload["sidlo"].(map[string]any); ok {
		seat = strings.TrimSpace(jsonScalarString(sidlo["textovaAdresa"]))
	}
	res := &welcomeARESResult{ICO: clean, Name: name, Seat: seat}
	store(res)
	return res
}

func jsonScalarString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	}
	return ""
}

func stripSpaces(s string) string {
	var b strings.Builder
	for _, r := range s {
		if !unicode.IsSpace(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (s *welcomeServer) rateLimitedARES(ctx context.Context, owner int64, at time.Time) (bool, error) {
	key := strconv.FormatInt(owner, 10)
	cutoff := float64(at.UnixNano())/1e9 - float64(welcomeARESRateWin)
	if _, err := s.pool.Exec(ctx, `DELETE FROM rate_limit_event WHERE scope = $1 AND key = $2 AND at < $3`, welcomeARESScope, key, cutoff); err != nil {
		return false, err
	}
	var n int64
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM rate_limit_event WHERE scope = $1 AND key = $2`, welcomeARESScope, key).Scan(&n); err != nil {
		return false, err
	}
	return n >= welcomeARESRateMax, nil
}

func (s *welcomeServer) recordARES(ctx context.Context, owner int64, at time.Time) error {
	key := strconv.FormatInt(owner, 10)
	_, err := s.pool.Exec(ctx, `INSERT INTO rate_limit_event (scope, key, at) VALUES ($1, $2, $3)`, welcomeARESScope, key, float64(at.UnixNano())/1e9)
	return err
}

func (s *welcomeServer) doARES(ctx context.Context, owner int64, lang, ico string, at time.Time) (*welcomeARESResult, string, int, error) {
	limited, err := s.rateLimitedARES(ctx, owner, at)
	if err != nil {
		return nil, "", http.StatusInternalServerError, err
	}
	if limited {
		return nil, welcomeText.T(lang, "welcome.prop.operator.ares_rate_limited", nil), http.StatusTooManyRequests, nil
	}
	clean := stripSpaces(ico)
	if !billing.ICOOK(clean) {
		return nil, welcomeText.T(lang, "welcome.prop.operator.ares_error", nil), http.StatusBadRequest, nil
	}
	if err := s.recordARES(ctx, owner, at); err != nil {
		return nil, "", http.StatusInternalServerError, err
	}
	res := welcomeLookupARES(ctx, clean, at)
	if res == nil {
		return nil, welcomeText.T(lang, "welcome.prop.operator.ares_error", nil), http.StatusNotFound, nil
	}
	return res, "", http.StatusOK, nil
}

// ---- Handlers ----

func (s *welcomeServer) handleWelcome() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := s.now()
		h, err := hostweb.Login(w, r, s.pool, s.getenv, at)
		if err != nil {
			serverError(w, err)
			return
		}
		if h == nil {
			return
		}
		ctx := r.Context()
		var aptCount int64
		if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM apartment WHERE owner_user_id IS NOT DISTINCT FROM $1 AND archived_at IS NULL`, h.Workspace.ID).Scan(&aptCount); err != nil {
			serverError(w, err)
			return
		}
		if aptCount >= 1 && r.URL.Query().Get("tour") != "1" {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}

		var v welcomeView
		var status, trialEnds string
		err = s.pool.QueryRow(ctx, `SELECT COALESCE(status, ''), COALESCE(trial_ends_at, '') FROM billing_account WHERE owner_user_id = $1`, h.Workspace.ID).Scan(&status, &trialEnds)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			serverError(w, err)
			return
		}
		if status == "trialing" && trialEnds != "" {
			v.TrialEndCZ = formatWelcomeTrialDate(trialEnds)
		}

		lang := hostweb.Lang(r)
		env := layout.Env{Pool: s.pool, Getenv: s.getenv, Now: at}
		p := layout.Page{
			Title:    welcomeText.T(lang, "welcome.title", nil),
			Nav:      "dashboard",
			BodyKind: "form",
			V2:       true,
		}
		if err := layout.Render(w, r, env, h, p, welcomePageTpl, "welcome", v); err != nil {
			log.Printf("onboarding welcome: render: %v", err)
			serverError(w, err)
		}
	}
}

func formatWelcomeTrialDate(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 10 {
		if d, err := time.Parse("2006-01-02", s[:10]); err == nil {
			return d.Format("02.01.2006")
		}
	}
	return s
}

func (s *welcomeServer) handleARES() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := s.now()
		if !hostweb.CSRF(w, r, s.getenv, at) {
			return
		}
		h, err := hostweb.Login(w, r, s.pool, s.getenv, at)
		if err != nil {
			serverError(w, err)
			return
		}
		if h == nil {
			return
		}
		lang := hostweb.Lang(r)
		ico := strings.TrimSpace(r.FormValue("ico"))
		res, msg, status, err := s.doARES(r.Context(), h.Workspace.ID, lang, ico, at)
		if err != nil {
			serverError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if res == nil {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": msg})
			return
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":   true,
			"ico":  res.ICO,
			"name": res.Name,
			"seat": res.Seat,
		})
	}
}

func (s *welcomeServer) loadEntities(ctx context.Context, owner int64) ([]welcomeEntity, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, COALESCE(ico, ''), COALESCE(seat, ''), COALESCE(contact_email, '')
		FROM legal_entity WHERE owner_user_id IS NOT DISTINCT FROM $1 AND archived_at IS NULL ORDER BY id`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []welcomeEntity
	for rows.Next() {
		var e welcomeEntity
		if err := rows.Scan(&e.ID, &e.Name, &e.ICO, &e.Seat, &e.ContactEmail); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *welcomeServer) loadHostEmail(ctx context.Context, h *session.Host) string {
	var email string
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(email, '') FROM user_account WHERE id = $1`, h.Workspace.ID).Scan(&email); err == nil && strings.TrimSpace(email) != "" {
		return strings.TrimSpace(email)
	}
	if h.Account.ID != h.Workspace.ID {
		if err := s.pool.QueryRow(ctx, `SELECT COALESCE(email, '') FROM user_account WHERE id = $1`, h.Account.ID).Scan(&email); err == nil {
			return strings.TrimSpace(email)
		}
	}
	return ""
}

func (s *welcomeServer) handlePropertyGet() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := s.now()
		h, err := hostweb.Login(w, r, s.pool, s.getenv, at)
		if err != nil {
			serverError(w, err)
			return
		}
		if h == nil {
			return
		}
		ctx := r.Context()
		entities, err := s.loadEntities(ctx, h.Workspace.ID)
		if err != nil {
			serverError(w, err)
			return
		}
		v := welcomePropertyView{
			Entities: entities,
			Form: welcomePropertyForm{
				OperatorEmail: s.loadHostEmail(ctx, h),
				CheckinHour:   15,
				CheckoutHour:  10,
			},
			Errors: map[string]string{},
		}
		if len(entities) > 0 {
			v.SelectedEntityID = entities[0].ID
		}
		s.renderProperty(w, r, h, at, http.StatusOK, v)
	}
}

func (s *welcomeServer) handlePropertyPost() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := s.now()
		if !hostweb.CSRF(w, r, s.getenv, at) {
			return
		}
		h, err := hostweb.Login(w, r, s.pool, s.getenv, at)
		if err != nil {
			serverError(w, err)
			return
		}
		if h == nil {
			return
		}
		ctx := r.Context()
		lang := hostweb.Lang(r)
		entities, err := s.loadEntities(ctx, h.Workspace.ID)
		if err != nil {
			serverError(w, err)
			return
		}

		f := welcomePropertyForm{
			OperatorICO:   stripSpaces(r.FormValue("operator_ico")),
			OperatorName:  strings.TrimSpace(r.FormValue("operator_name")),
			OperatorSeat:  strings.TrimSpace(r.FormValue("operator_seat")),
			OperatorEmail: strings.TrimSpace(r.FormValue("operator_contact_email")),
			InternalName:  strings.TrimSpace(r.FormValue("internal_name")),
			AddrSearch:    strings.TrimSpace(r.FormValue("addr_search")),
			AddrStreet:    strings.TrimSpace(r.FormValue("addr_street")),
			AddrHouseNo:   strings.TrimSpace(r.FormValue("addr_house_no")),
			AddrOrientNo:  strings.TrimSpace(r.FormValue("addr_orient_no")),
			AddrObec:      strings.TrimSpace(r.FormValue("addr_obec")),
			AddrObecCast:  strings.TrimSpace(r.FormValue("addr_obec_cast")),
			AddrOkres:     strings.TrimSpace(r.FormValue("addr_okres")),
			AddrZip:       stripSpaces(r.FormValue("addr_zip")),
			CheckinHour:   parseHourDefault(r.FormValue("checkin_hour"), 15),
			CheckoutHour:  parseHourDefault(r.FormValue("checkout_hour"), 10),
		}
		if f.OperatorEmail == "" {
			f.OperatorEmail = s.loadHostEmail(ctx, h)
		}

		var selectedEntityID int64
		if raw := strings.TrimSpace(r.FormValue("existing_entity_id")); raw != "" && raw != "new" {
			if id, parseErr := strconv.ParseInt(raw, 10, 64); parseErr == nil {
				for _, e := range entities {
					if e.ID == id {
						selectedEntityID = id
						break
					}
				}
			}
		}

		v := welcomePropertyView{
			Entities:         entities,
			SelectedEntityID: selectedEntityID,
			Form:             f,
			Errors:           map[string]string{},
			AddressSummary:   formatWelcomeAddress(f),
		}

		// No-JS ARES lookup button.
		if r.FormValue("fill_from_register") == "1" {
			res, msg, _, err := s.doARES(ctx, h.Workspace.ID, lang, f.OperatorICO, at)
			if err != nil {
				serverError(w, err)
				return
			}
			if res != nil {
				v.Form.OperatorICO = res.ICO
				if v.Form.OperatorName == "" {
					v.Form.OperatorName = res.Name
				}
				if v.Form.OperatorSeat == "" {
					v.Form.OperatorSeat = res.Seat
				}
				v.SelectedEntityID = 0
				v.ARESNotice = welcomeText.T(lang, "welcome.prop.operator.ares_filled", nil)
				v.OperatorSummary = formatWelcomeOperator(v.Form)
			} else {
				v.ARESError = msg
				v.OperatorOpen = true
			}
			s.renderProperty(w, r, h, at, http.StatusOK, v)
			return
		}

		// Validate operator (MANDATORY for GDPR data controller).
		if selectedEntityID == 0 {
			if f.OperatorName == "" {
				v.Errors["operator_name"] = welcomeText.T(lang, "welcome.prop.err.operator_name", nil)
			}
			if !billing.ICOOK(f.OperatorICO) {
				v.Errors["operator_ico"] = welcomeText.T(lang, "welcome.prop.err.operator_ico", nil)
			}
			if f.OperatorSeat == "" {
				v.Errors["operator_seat"] = welcomeText.T(lang, "welcome.prop.err.operator_seat", nil)
			}
			if !validWelcomeEmail(f.OperatorEmail) {
				v.Errors["operator_contact_email"] = welcomeText.T(lang, "welcome.prop.err.operator_email", nil)
			}
			if len(v.Errors) > 0 {
				v.OperatorOpen = true
			}
		}

		// Validate property & address.
		if f.InternalName == "" {
			v.Errors["internal_name"] = welcomeText.T(lang, "welcome.prop.err.internal_name", nil)
		}
		addrErr := false
		if f.AddrObec == "" {
			v.Errors["addr_obec"] = welcomeText.T(lang, "welcome.prop.err.addr_obec", nil)
			addrErr = true
		}
		if f.AddrHouseNo == "" {
			v.Errors["addr_house_no"] = welcomeText.T(lang, "welcome.prop.err.addr_house_no", nil)
			addrErr = true
		}
		if !validWelcomeZip(f.AddrZip) {
			v.Errors["addr_zip"] = welcomeText.T(lang, "welcome.prop.err.addr_zip", nil)
			addrErr = true
		}
		if addrErr {
			v.AddressOpen = true
		}

		if len(v.Errors) > 0 {
			v.SummaryError = welcomeText.T(lang, "welcome.prop.err.summary", nil)
			v.OperatorSummary = formatWelcomeOperator(v.Form)
			s.renderProperty(w, r, h, at, http.StatusBadRequest, v)
			return
		}

		// Atomically create operator (if new) + apartment.
		token, err := welcomeNewToken()
		if err != nil {
			serverError(w, err)
			return
		}
		pin, err := wizardNewPIN()
		if err != nil {
			serverError(w, err)
			return
		}

		tx, err := s.pool.Begin(ctx)
		if err != nil {
			serverError(w, err)
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()

		nowStamp := stamp(at)
		entityID := selectedEntityID
		createdEntity := false
		if entityID == 0 {
			err = tx.QueryRow(ctx, `INSERT INTO legal_entity (owner_user_id, name, ico, seat, contact_email, vat_status, created_at)
				VALUES ($1, $2, $3, $4, $5, 'non_payer', $6) RETURNING id`,
				h.Workspace.ID, f.OperatorName, f.OperatorICO, f.OperatorSeat, f.OperatorEmail, nowStamp).Scan(&entityID)
			if err != nil {
				serverError(w, err)
				return
			}
			createdEntity = true
		}

		var aptID int64
		err = tx.QueryRow(ctx, `INSERT INTO apartment (
				owner_user_id, legal_entity_id, internal_name, default_purpose,
				addr_okres, addr_obec, addr_obec_cast, addr_street, addr_house_no, addr_orient_no, addr_zip,
				automation_mode, submit_after_hours, checkin_hour, checkout_hour,
				permalink_token, permalink_pin, active, created_at
			) VALUES (
				$1, $2, $3, '10',
				$4, $5, $6, $7, $8, $9, $10,
				'scheduled', 24, $11, $12,
				$13, $14, 1, $15
			) RETURNING id`,
			h.Workspace.ID, entityID, f.InternalName,
			f.AddrOkres, f.AddrObec, f.AddrObecCast, f.AddrStreet, f.AddrHouseNo, f.AddrOrientNo, f.AddrZip,
			f.CheckinHour, f.CheckoutHour,
			token, pin, nowStamp).Scan(&aptID)
		if err != nil {
			serverError(w, err)
			return
		}
		if err := tx.Commit(ctx); err != nil {
			serverError(w, err)
			return
		}

		// Ensure permanent guest slug and mark property step complete.
		ws := &wizardServer{pool: s.pool, getenv: s.getenv, now: s.now}
		aptStub := &wizardApt{ID: aptID, InternalName: f.InternalName, PermalinkToken: token}
		if _, err := ws.wizardEnsureSlug(ctx, aptStub, at); err != nil {
			log.Printf("onboarding welcome: ensure slug for apt %d: %v", aptID, err)
		}
		settings := PoolSettings(s.pool)
		if err := Start(ctx, settings, aptID); err != nil {
			serverError(w, err)
			return
		}
		if err := Mark(ctx, settings, aptID, "property", "done"); err != nil {
			serverError(w, err)
			return
		}
		if createdEntity {
			_ = ws.wizardAudit(ctx, h, at, "entity_created", fmt.Sprintf("id=%d", entityID))
		}
		_ = ws.wizardAudit(ctx, h, at, "apartment_created", fmt.Sprintf("id=%d", aptID))

		http.Redirect(w, r, WizardURL(aptID, "guest_link"), http.StatusSeeOther)
	}
}

func (s *welcomeServer) renderProperty(w http.ResponseWriter, r *http.Request, h *session.Host, at time.Time, status int, v welcomePropertyView) {
	lang := hostweb.Lang(r)
	env := layout.Env{Pool: s.pool, Getenv: s.getenv, Now: at}
	p := layout.Page{
		Title:    welcomeText.T(lang, "welcome.prop.title", nil),
		Nav:      "apartments",
		BodyKind: "form",
		V2:       true,
		Status:   status,
	}
	if err := layout.Render(w, r, env, h, p, welcomePropTpl, "welcome_property", v); err != nil {
		log.Printf("onboarding welcome property: render: %v", err)
		serverError(w, err)
	}
}

func parseHourDefault(raw string, def int) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 0 || n > 23 {
		return def
	}
	return n
}

func validWelcomeEmail(s string) bool {
	s = strings.TrimSpace(s)
	at := strings.IndexByte(s, '@')
	if at <= 0 || at >= len(s)-1 {
		return false
	}
	domain := s[at+1:]
	return strings.Contains(domain, ".") && !strings.ContainsAny(s, " \t\r\n")
}

func validWelcomeZip(s string) bool {
	if len(s) != 5 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func formatWelcomeOperator(f welcomePropertyForm) string {
	if f.OperatorName == "" {
		return ""
	}
	parts := []string{f.OperatorName}
	if f.OperatorSeat != "" {
		parts = append(parts, f.OperatorSeat)
	}
	if f.OperatorICO != "" {
		parts = append(parts, "IČO "+f.OperatorICO)
	}
	return strings.Join(parts, " · ")
}

func formatWelcomeAddress(f welcomePropertyForm) string {
	if f.AddrObec == "" && f.AddrHouseNo == "" && f.AddrZip == "" {
		return ""
	}
	num := f.AddrHouseNo
	if num != "" && f.AddrOrientNo != "" {
		num += "/" + f.AddrOrientNo
	} else if num == "" {
		num = f.AddrOrientNo
	}
	var line1, line2 []string
	if f.AddrStreet != "" {
		line1 = append(line1, f.AddrStreet)
	}
	if num != "" {
		line1 = append(line1, num)
	}
	if f.AddrZip != "" {
		line2 = append(line2, f.AddrZip)
	}
	if f.AddrObec != "" {
		line2 = append(line2, f.AddrObec)
	}
	var parts []string
	if len(line1) > 0 {
		parts = append(parts, strings.Join(line1, " "))
	}
	if len(line2) > 0 {
		parts = append(parts, strings.Join(line2, " "))
	}
	return strings.Join(parts, ", ")
}

func welcomeNewToken() (string, error) {
	var b [18]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}
