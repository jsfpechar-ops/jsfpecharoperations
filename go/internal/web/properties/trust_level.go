package properties

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/trustladder"
)

func TrustLevelPostHandler(pool *pgxpool.Pool, getenv func(string) string, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := now()
		if !hostweb.CSRF(w, r, getenv, at) {
			return
		}
		host, err := hostweb.Login(w, r, pool, getenv, at)
		if err != nil {
			fail(w, err)
			return
		}
		if host == nil {
			return
		}
		id, valid := parseID(r.PathValue("id"))
		if !valid || id <= 0 {
			hostweb.NotFoundPage(w, r)
			return
		}
		if !parsePostForm(w, r) {
			return
		}
		level, ok := trustladder.ParseLevel(r.PostFormValue("trust_level"))
		if !ok {
			http.Error(w, "Invalid trust level", http.StatusBadRequest)
			return
		}
		if err := trustladder.SavePropertyLevel(r.Context(), pool, host.Workspace.ID, id, level, host.Account.Username, at); err != nil {
			if errors.Is(err, trustladder.ErrApartmentNotFound) {
				hostweb.NotFoundPage(w, r)
				return
			}
			fail(w, err)
			return
		}

		target := fmt.Sprintf("/apartments/%d?view=settings&section=autopilot&trust_saved=1", id)
		if ret := r.PostFormValue("return_to"); safeTrustReturn(ret) {
			target = ret
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
	}
}

func safeTrustReturn(ret string) bool {
	return strings.HasPrefix(ret, "/apartments/") && !strings.ContainsAny(ret, "\\\r\n")
}
