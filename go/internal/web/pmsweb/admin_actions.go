package pmsweb

// Admin-only operator actions on /admin/pms. Each POST checks login, the admin
// role and the CSRF token, writes one audit row and redirects back to the page.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session/admingate"
)

const adminMaxPropertyIDLen = 128

const adminResolveSendSQL = `UPDATE inbox_message
	SET state = $2, sent_at = CASE WHEN $2 = 'sent' THEN $3 ELSE sent_at END
	WHERE id = $1
	  AND (state = 'unknown_outcome' OR (state = 'sending' AND created_at::timestamptz <= $4::timestamptz))
	RETURNING owner_user_id`

const adminResolveJourneySQL = `UPDATE pms_journey_message
	SET state = $2, sent_at = CASE WHEN $2 = 'sent' THEN $3 ELSE sent_at END
	WHERE id = $1
	  AND (state = 'unknown_outcome' OR (state = 'sending' AND created_at::timestamptz <= $4::timestamptz))
	RETURNING owner_user_id`

// AdminActionDeps wires the POST actions. Nil CSRF uses the production token check.
type AdminActionDeps struct {
	Pool   *pgxpool.Pool
	Getenv func(string) string
	Now    func() time.Time
	Login  LoginFunc
	CSRF   func(w http.ResponseWriter, r *http.Request, at time.Time) bool
	Replay func(ctx context.Context, externalPropertyID string) (resolved, failed int, err error)
}

// AdminReplayUnmappedHandler re-runs the unmapped-revision resolver for one provider property.
func AdminReplayUnmappedHandler(deps AdminActionDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		h, ok := deps.adminRequest(w, r, at)
		if !ok {
			return
		}
		if !billing.PMSEnabled(deps.getenv) && strings.TrimSpace(r.PostFormValue("override_disabled")) != "1" {
			http.Error(w, "PMS is disabled; set override_disabled=1 to force operator replay", http.StatusConflict)
			return
		}
		extPropID := strings.TrimSpace(r.PostFormValue("external_property_id"))
		if extPropID == "" || len(extPropID) > adminMaxPropertyIDLen {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		if deps.Replay == nil {
			log.Printf("admin pms replay unmapped: no replay wired")
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		resolved, failed, err := deps.Replay(r.Context(), extPropID)
		if err != nil {
			log.Printf("admin pms replay unmapped: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		detail := fmt.Sprintf("external_property_id=%s resolved=%d failed=%d", extPropID, resolved, failed)
		if _, err := deps.Pool.Exec(r.Context(), `INSERT INTO audit (at, actor, action, detail, actor_user_id)
			VALUES ($1, $2, 'pms_unmapped_replayed', $3, $4)`,
			at.UTC().Format(time.RFC3339), h.Account.Username, detail, h.Account.ID); err != nil {
			log.Printf("admin pms replay audit: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/admin/pms?notice=replayed", http.StatusSeeOther)
	}
}

// AdminResolveSendHandler records the outcome of a send stuck in unknown_outcome.
func AdminResolveSendHandler(deps AdminActionDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		h, ok := deps.adminRequest(w, r, at)
		if !ok {
			return
		}
		messageID, err := strconv.ParseInt(r.PostFormValue("message_id"), 10, 64)
		resolution := r.PostFormValue("resolution")
		kind := strings.TrimSpace(r.PostFormValue("kind"))
		if err != nil || messageID <= 0 || (resolution != "sent" && resolution != "failed") || (kind != "" && kind != "inbox" && kind != "journey") {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		err = resolveUnknownSendByKind(r.Context(), deps.Pool, h, kind, messageID, resolution, at)
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "Conflict", http.StatusConflict)
			return
		}
		if err != nil {
			log.Printf("admin pms resolve send: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/admin/pms?notice=resolved", http.StatusSeeOther)
	}
}

// resolveUnknownSend updates the send and writes its audit row in one transaction.
// It returns pgx.ErrNoRows when the message is not in unknown_outcome.
func resolveUnknownSend(ctx context.Context, pool *pgxpool.Pool, h *session.Host, messageID int64, resolution string, at time.Time) error {
	return resolveUnknownSendByKind(ctx, pool, h, "inbox", messageID, resolution, at)
}

func resolveUnknownSendByKind(ctx context.Context, pool *pgxpool.Pool, h *session.Host, kind string, messageID int64, resolution string, at time.Time) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	nowStr := at.UTC().Format(time.RFC3339)
	staleCutoff := at.UTC().Add(-2 * time.Minute).Format(time.RFC3339)
	query := adminResolveSendSQL
	auditAction := "pms_unknown_send_resolved"
	if kind == "journey" {
		query = adminResolveJourneySQL
		auditAction = "pms_unknown_journey_resolved"
	}
	var ownerID int64
	if err := tx.QueryRow(ctx, query, messageID, resolution, nowStr, staleCutoff).Scan(&ownerID); err != nil {
		return err
	}
	var actorID any
	if h.Account.ID > 0 {
		actorID = h.Account.ID
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit (at, actor, action, detail, owner_user_id, actor_user_id)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		nowStr, h.Account.Username, auditAction,
		fmt.Sprintf("message=%d resolution=%s", messageID, resolution),
		ownerID, actorID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (d AdminActionDeps) adminRequest(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, bool) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return nil, false
	}
	h, err := d.login(w, r, at)
	if err != nil {
		log.Printf("admin pms action login: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return nil, false
	}
	if h == nil {
		return nil, false
	}
	if h.Account.Role != "admin" {
		text, ok := admingate.AdminsOnlyTexts[hostweb.Lang(r)]
		if !ok {
			text = admingate.AdminsOnlyTexts["en"]
		}
		http.Error(w, text, http.StatusForbidden)
		return nil, false
	}
	if !d.csrfOK(w, r, at) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return nil, false
	}
	return h, true
}

func (d AdminActionDeps) csrfOK(w http.ResponseWriter, r *http.Request, at time.Time) bool {
	if d.CSRF != nil {
		return d.CSRF(w, r, at)
	}
	ok, _ := hostweb.PostCSRF(w, r, d.getenv, at)
	return ok
}

func (d AdminActionDeps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d AdminActionDeps) getenv(key string) string {
	if d.Getenv != nil {
		return d.Getenv(key)
	}
	return ""
}

func (d AdminActionDeps) login(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, error) {
	if d.Login != nil {
		return d.Login(w, r, at)
	}
	return hostweb.Login(w, r, d.Pool, d.getenv, at)
}
