package hostweb

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/exceptions"
	hw "github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
)

const exceptionSnoozeHours = 24

// SnoozeExceptionHandler handles POST /dashboard/exceptions/{id}/snooze.
func SnoozeExceptionHandler(pool *pgxpool.Pool, getenv func(string) string, now func() time.Time) http.HandlerFunc {
	return exceptionActionHandler(pool, getenv, now, func(at time.Time) (string, string) {
		return exceptions.StateSnoozed, at.UTC().Add(exceptionSnoozeHours * time.Hour).Format("2006-01-02T15:04:05+00:00")
	})
}

// ResolveExceptionHandler handles POST /dashboard/exceptions/{id}/resolve.
func ResolveExceptionHandler(pool *pgxpool.Pool, getenv func(string) string, now func() time.Time) http.HandlerFunc {
	return exceptionActionHandler(pool, getenv, now, func(time.Time) (string, string) {
		return exceptions.StateResolved, ""
	})
}

func exceptionActionHandler(pool *pgxpool.Pool, getenv func(string) string, now func() time.Time, next func(time.Time) (string, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		exID, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
		if err != nil || exID <= 0 {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		at := now()
		if !hw.CSRF(w, r, getenv, at) {
			return
		}
		host, err := hw.Login(w, r, pool, getenv, at)
		if err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		if host == nil {
			return
		}
		toState, snoozedUntil := next(at)
		err = exceptions.Transition(r.Context(), pool, host.Workspace.ID, exID, toState, "host", snoozedUntil, at)
		switch {
		case err == nil:
		case errors.Is(err, exceptions.ErrNotFound), errors.Is(err, exceptions.ErrTableNotReady):
			http.NotFound(w, r)
			return
		case errors.Is(err, exceptions.ErrTransitionNotAllowed):
			http.Error(w, "Conflict", http.StatusConflict)
			return
		default:
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		if strings.Contains(r.Header.Get("Accept"), "application/json") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		http.Redirect(w, r, "/", http.StatusSeeOther)
	}
}
