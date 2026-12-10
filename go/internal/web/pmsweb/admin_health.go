package pmsweb

// Admin-only PMS health view (GET /admin/pms). It shows counts and ages per
// workspace, never names, e-mails, guest data or provider IDs.

import (
	"context"
	"embed"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session/admingate"
)

//go:embed admin_pms_i18n.json
var adminI18nJSON []byte

var adminCatalog = hostweb.Load(adminI18nJSON)

//go:embed templates/admin_pms.tmpl
var adminTemplateFS embed.FS

var adminTemplates = layout.MustParse(adminCatalog, adminTemplateFS, "templates/admin_pms.tmpl")

const (
	adminPMSProvider   = "channex"
	adminStaleHours    = 24
	adminDetailPageNav = "admin"
)

// AdminHealthRow holds counts and ages only. Every field is a number, or OldestUnacked,
// which is a formatted age. TestAdminHealthRowsCarryNoPII enforces this.
type AdminHealthRow struct {
	OwnerUserID        int64
	MappedProperties   int
	UnmappedApartments int
	PendingOutbox      int
	FailedOutbox       int
	LeonAutoSent7d     int
	LeonEscalated7d    int
	LeonCorrected7d    int
	OTAOAuthErrors     int
	AgentExceptions7d  int
	OldestUnacked      string
	Healthy            bool
}

// AdminUnmappedRow groups open unmapped revisions by provider property. It holds
// no booking, guest or message field.
type AdminUnmappedRow struct {
	ExternalPropertyID string
	Count              int
	OldestAge          string
}

// AdminUnknownSendRow identifies an outbound send whose outcome is unknown. It holds
// IDs and an age only: never the message body, recipient or guest name.
type AdminUnknownSendRow struct {
	MessageID   int64
	ThreadID    int64
	OwnerUserID int64
	Age         string
}

type AdminHealthData struct {
	Rows           []AdminHealthRow
	Notice         string
	UnmappedGroups []AdminUnmappedRow
	UnknownSends   []AdminUnknownSendRow
}

var adminNoticeKeys = map[string]string{
	"replayed": "admin.pms.notice.replayed",
	"resolved": "admin.pms.notice.resolved",
}

// AdminHealthSource reads one row per connected workspace. The Pool implementation is the default.
type AdminHealthSource interface {
	Rows(ctx context.Context, at time.Time) ([]AdminHealthRow, error)
}

// RenderAdminFunc renders the health page. Tests replace it to inspect the data.
type RenderAdminFunc func(w http.ResponseWriter, r *http.Request, h *session.Host, data AdminHealthData) error

// AdminHealthDeps wires GET /admin/pms. Nil optional fields fall back to production code.
type AdminHealthDeps struct {
	Pool   *pgxpool.Pool
	Getenv func(string) string
	Now    func() time.Time
	Login  LoginFunc
	Source AdminHealthSource
	Render RenderAdminFunc
}

// AdminHealthHandler serves the page after the login check and a strict role check.
func AdminHealthHandler(deps AdminHealthDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		h, err := deps.login(w, r, at)
		if err != nil {
			log.Printf("admin pms login: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		if h == nil {
			return
		}
		if h.Account.Role != "admin" {
			text, ok := admingate.AdminsOnlyTexts[hostweb.Lang(r)]
			if !ok {
				text = admingate.AdminsOnlyTexts["en"]
			}
			http.Error(w, text, http.StatusForbidden)
			return
		}
		rows, err := deps.source().Rows(r.Context(), at)
		if err != nil {
			log.Printf("admin pms health: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		data := AdminHealthData{Rows: rows, Notice: adminNotice(r)}
		if deps.Pool != nil {
			if data.UnmappedGroups, err = loadUnmappedGroups(r.Context(), deps.Pool, at); err != nil {
				log.Printf("admin pms unmapped: %v", err)
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
				return
			}
			if data.UnknownSends, err = loadUnknownSends(r.Context(), deps.Pool, at); err != nil {
				log.Printf("admin pms unknown sends: %v", err)
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
				return
			}
		}
		if deps.Render != nil {
			err = deps.Render(w, r, h, data)
		} else {
			page := layout.Page{
				Title:    adminCatalog.T(hostweb.Lang(r), "admin.pms.title", nil),
				Nav:      adminDetailPageNav,
				BodyKind: "detail",
				V2:       true,
			}
			err = layout.Render(w, r, layout.Env{Pool: deps.Pool, Getenv: deps.getenv, Now: at}, h, page, adminTemplates, "admin_pms", data)
		}
		if err != nil {
			log.Printf("admin pms render: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		}
	}
}

func (d AdminHealthDeps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d AdminHealthDeps) getenv(key string) string {
	if d.Getenv != nil {
		return d.Getenv(key)
	}
	return os.Getenv(key)
}

func (d AdminHealthDeps) login(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, error) {
	if d.Login != nil {
		return d.Login(w, r, at)
	}
	return hostweb.Login(w, r, d.Pool, d.getenv, at)
}

func (d AdminHealthDeps) source() AdminHealthSource {
	if d.Source != nil {
		return d.Source
	}
	return pgAdminHealthSource{Pool: d.Pool}
}

type pgAdminHealthSource struct{ Pool *pgxpool.Pool }

const adminHealthSQL = `SELECT w.owner_user_id,
	(SELECT count(*) FROM pms_property_map m WHERE m.owner_user_id = w.owner_user_id AND m.status = 'active'),
	(SELECT count(*) FROM public.apartment a WHERE a.owner_user_id = w.owner_user_id),
	(SELECT count(*) FROM pms_ari_outbox o WHERE o.owner_user_id = w.owner_user_id AND o.state = 'pending'),
	(SELECT count(*) FROM pms_ari_outbox o WHERE o.owner_user_id = w.owner_user_id AND o.state = 'failed'),
	(SELECT min(r.received_at) FROM pms_revision_log r WHERE r.owner_user_id = w.owner_user_id AND r.acked_at IS NULL),
	(SELECT count(*) FROM inbox_message im WHERE im.owner_user_id = w.owner_user_id AND im.sender = 'leon' AND im.state = 'sent' AND im.send_actor = 'leon_auto' AND im.sent_at::timestamptz >= $2::timestamptz),
	(SELECT count(*) FROM inbox_message im WHERE im.owner_user_id = w.owner_user_id AND im.sender = 'leon' AND im.leon_kind IN ('ask_host', 'emergency', 'refuse', 'about_me', 'unclear') AND im.created_at::timestamptz >= $2::timestamptz),
	(SELECT count(*) FROM public.leon_correction_log c WHERE c.owner_user_id = w.owner_user_id AND c.created_at::timestamptz >= $2::timestamptz),
	(SELECT count(*) FROM pms_property_map m WHERE m.owner_user_id = w.owner_user_id AND m.status = 'error'),
	(SELECT count(*) FROM public.agent_exception e WHERE e.owner_user_id = w.owner_user_id AND e.created_at::timestamptz >= $2::timestamptz)
	FROM pms_workspace w WHERE w.provider = $1 ORDER BY w.owner_user_id`

func (p pgAdminHealthSource) Rows(ctx context.Context, at time.Time) ([]AdminHealthRow, error) {
	cutoff := at.UTC().AddDate(0, 0, -7).Format(time.RFC3339)
	rows, err := p.Pool.Query(ctx, adminHealthSQL, adminPMSProvider, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminHealthRow{}
	for rows.Next() {
		var row AdminHealthRow
		var apartments, mapped, pending, failed, autoSent, escalated, corrected, otaErrors, agentExc int64
		var oldest *string
		if err := rows.Scan(&row.OwnerUserID, &mapped, &apartments, &pending, &failed, &oldest, &autoSent, &escalated, &corrected, &otaErrors, &agentExc); err != nil {
			return nil, err
		}
		row.MappedProperties = int(mapped)
		row.UnmappedApartments = max(0, int(apartments-mapped))
		row.PendingOutbox = int(pending)
		row.FailedOutbox = int(failed)
		row.LeonAutoSent7d = int(autoSent)
		row.LeonEscalated7d = int(escalated)
		row.LeonCorrected7d = int(corrected)
		row.OTAOAuthErrors = int(otaErrors)
		row.AgentExceptions7d = int(agentExc)
		row.OldestUnacked, row.Healthy = oldestRevisionAge(oldest, at, row.FailedOutbox)
		out = append(out, row)
	}
	return out, rows.Err()
}

// oldestRevisionAge formats the age of the oldest unacknowledged revision in whole hours.
// A workspace is healthy with no failed rows and no unacked revision older than a day.
func oldestRevisionAge(received *string, at time.Time, failed int) (string, bool) {
	if received == nil {
		return "-", failed == 0
	}
	t, err := time.Parse(time.RFC3339Nano, *received)
	if err != nil {
		return "-", false
	}
	hours := max(0, int(at.Sub(t).Hours()))
	return strconv.Itoa(hours) + " h", failed == 0 && hours < adminStaleHours
}

func adminAgeLabel(ts string, at time.Time) string {
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return "-"
	}
	return strconv.Itoa(max(0, int(at.Sub(t).Hours()))) + " h"
}

func adminNotice(r *http.Request) string {
	key, ok := adminNoticeKeys[r.URL.Query().Get("notice")]
	if !ok {
		return ""
	}
	return adminCatalog.T(hostweb.Lang(r), key, nil)
}

const adminUnmappedSQL = `SELECT external_property_id, count(*), min(received_at)
	FROM pms_unmapped_revision WHERE resolved_at IS NULL
	GROUP BY external_property_id ORDER BY external_property_id`

func loadUnmappedGroups(ctx context.Context, pool *pgxpool.Pool, at time.Time) ([]AdminUnmappedRow, error) {
	rows, err := pool.Query(ctx, adminUnmappedSQL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminUnmappedRow{}
	for rows.Next() {
		var row AdminUnmappedRow
		var count int64
		var oldest string
		if err := rows.Scan(&row.ExternalPropertyID, &count, &oldest); err != nil {
			return nil, err
		}
		row.Count = int(count)
		row.OldestAge = adminAgeLabel(oldest, at)
		out = append(out, row)
	}
	return out, rows.Err()
}

const staleSendingThreshold = 2 * time.Minute

const adminUnknownSendsSQL = `SELECT id, thread_id, owner_user_id, created_at FROM inbox_message
	WHERE state = 'unknown_outcome'
	   OR (state = 'sending' AND created_at::timestamptz <= $1::timestamptz)
	ORDER BY created_at ASC LIMIT 50`

func loadUnknownSends(ctx context.Context, pool *pgxpool.Pool, at time.Time) ([]AdminUnknownSendRow, error) {
	cutoff := at.UTC().Add(-staleSendingThreshold).Format(time.RFC3339)
	rows, err := pool.Query(ctx, adminUnknownSendsSQL, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminUnknownSendRow{}
	for rows.Next() {
		var row AdminUnknownSendRow
		var created string
		if err := rows.Scan(&row.MessageID, &row.ThreadID, &row.OwnerUserID, &created); err != nil {
			return nil, err
		}
		row.Age = adminAgeLabel(created, at)
		out = append(out, row)
	}
	return out, rows.Err()
}
